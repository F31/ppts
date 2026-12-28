package api

import (
	"context"
	"sync"
	"time"

	"github.com/F31/ppts/internal/membership"
)

type roleCacheKey struct{}

type roleLookupResult struct {
	role membership.Role
	err  error
}

type requestRoleCache struct {
	mu sync.Mutex
	m  map[string]roleLookupResult
}

func withRoleCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, roleCacheKey{}, &requestRoleCache{m: make(map[string]roleLookupResult)})
}

// getRoleCached 在单次请求内对同一 (tenant,user) 的角色查询去重，避免 requireRole、
// isTenantAdmin、resolveProject 各自开一次 tenant.Run 事务查同一行。
func getRoleCached(ctx context.Context, reader membership.Reader, tenantID, userID string) (membership.Role, error) {
	if reader == nil {
		return "", membership.ErrNotFound
	}
	c, _ := ctx.Value(roleCacheKey{}).(*requestRoleCache)
	if c == nil {
		return reader.GetRole(ctx, tenantID, userID)
	}
	key := tenantID + "\x00" + userID
	c.mu.Lock()
	if res, ok := c.m[key]; ok {
		c.mu.Unlock()
		return res.role, res.err
	}
	c.mu.Unlock()
	role, err := reader.GetRole(ctx, tenantID, userID)
	c.mu.Lock()
	c.m[key] = roleLookupResult{role: role, err: err}
	c.mu.Unlock()
	return role, err
}

// CachedMemberStore 在 PG/SQLite 成员存储外叠加短 TTL 角色读缓存，并在本进程写操作时立即失效。
// 多副本下其他副本最长在 TTL 内收敛；只缓存角色查询，其余方法经内嵌 Store 原样转发。
type CachedMemberStore struct {
	membership.Store
	ttl  time.Duration
	mu   sync.Mutex
	role map[string]roleCacheItem
}

type roleCacheItem struct {
	role    membership.Role
	err     error
	expires time.Time
}

func NewCachedMemberStore(store membership.Store, ttl time.Duration) membership.Store {
	if store == nil || ttl <= 0 {
		return store
	}
	return &CachedMemberStore{Store: store, ttl: ttl, role: make(map[string]roleCacheItem)}
}

func (s *CachedMemberStore) GetRole(ctx context.Context, tenantID, userID string) (membership.Role, error) {
	key := tenantID + "\x00" + userID
	now := time.Now()
	s.mu.Lock()
	if it, ok := s.role[key]; ok && now.Before(it.expires) {
		s.mu.Unlock()
		return it.role, it.err
	}
	s.mu.Unlock()
	role, err := s.Store.GetRole(ctx, tenantID, userID)
	s.mu.Lock()
	s.role[key] = roleCacheItem{role: role, err: err, expires: now.Add(s.ttl)}
	s.mu.Unlock()
	return role, err
}

func (s *CachedMemberStore) SetRole(ctx context.Context, tenantID, userID string, role membership.Role) error {
	err := s.Store.SetRole(ctx, tenantID, userID, role)
	if err == nil {
		s.mu.Lock()
		delete(s.role, tenantID+"\x00"+userID)
		s.mu.Unlock()
	}
	return err
}

func (s *CachedMemberStore) Remove(ctx context.Context, tenantID, userID string) error {
	err := s.Store.Remove(ctx, tenantID, userID)
	s.mu.Lock()
	delete(s.role, tenantID+"\x00"+userID)
	s.mu.Unlock()
	return err
}

// CachedTenantStatusChecker 缓存 TenantActive 结果（默认 3s），减少每个请求一次额外 SELECT。
type CachedTenantStatusChecker struct {
	inner TenantStatusChecker
	ttl   time.Duration
	mu    sync.Mutex
	m     map[string]tenantStatusCacheItem
}

type tenantStatusCacheItem struct {
	active  bool
	expires time.Time
}

func NewCachedTenantStatusChecker(inner TenantStatusChecker, ttl time.Duration) TenantStatusChecker {
	if inner == nil || ttl <= 0 {
		return inner
	}
	return &CachedTenantStatusChecker{inner: inner, ttl: ttl, m: make(map[string]tenantStatusCacheItem)}
}

func (c *CachedTenantStatusChecker) TenantActive(ctx context.Context, tenantID string) (bool, error) {
	now := time.Now()
	c.mu.Lock()
	if it, ok := c.m[tenantID]; ok && now.Before(it.expires) {
		c.mu.Unlock()
		return it.active, nil
	}
	c.mu.Unlock()
	active, err := c.inner.TenantActive(ctx, tenantID)
	if err != nil {
		return false, err
	}
	c.mu.Lock()
	if len(c.m) > 10000 {
		for k, v := range c.m {
			if now.After(v.expires) {
				delete(c.m, k)
			}
		}
	}
	c.m[tenantID] = tenantStatusCacheItem{active: active, expires: now.Add(c.ttl)}
	c.mu.Unlock()
	return active, nil
}
