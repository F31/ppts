package objectstore

import (
	"context"
	"errors"
	"mime"
	"os"
	"path/filepath"
)

// Statter 是可选的对象元数据查询能力（S3 HEAD / 本地 os.Stat），用于避免为了取大小而拉取对象流。
type Statter interface {
	Stat(ctx context.Context, key ObjectKey) (ObjectMeta, error)
}

// StatObject 优先走 Statter；后端未实现时退回 Get 并立即关闭（兼容第三方实现与测试替身）。
func StatObject(ctx context.Context, store ObjectStore, key ObjectKey) (ObjectMeta, error) {
	if store == nil {
		return ObjectMeta{}, ErrObjectNotFound
	}
	if s, ok := store.(Statter); ok {
		return s.Stat(ctx, key)
	}
	rc, meta, err := store.Get(ctx, key)
	if err != nil {
		return ObjectMeta{}, err
	}
	_ = rc.Close()
	return meta, nil
}

// Stat 查询本地文件元数据（不打开文件句柄）。
func (l *LocalFS) Stat(_ context.Context, key ObjectKey) (ObjectMeta, error) {
	full, err := l.pathFor(key)
	if err != nil {
		return ObjectMeta{}, err
	}
	st, err := os.Stat(full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ObjectMeta{}, ErrObjectNotFound
		}
		return ObjectMeta{}, err
	}
	return ObjectMeta{
		Size:        st.Size(),
		ContentType: localContentType(full),
	}, nil
}

func (s *inventoryStore) Stat(ctx context.Context, key ObjectKey) (ObjectMeta, error) {
	return StatObject(ctx, s.store, key)
}

// Stat 在启用信封加密的租户上立即返回 ErrOperationNotSupported：
// 避免为了取大小把整个对象读入内存解密，并在预签名必然不可用时快速失败。
func (s *encryptionStore) Stat(ctx context.Context, key ObjectKey) (ObjectMeta, error) {
	enabled, err := s.enabled(ctx, key.TenantID)
	if err != nil {
		return ObjectMeta{}, err
	}
	if enabled {
		return ObjectMeta{}, ErrOperationNotSupported
	}
	return StatObject(ctx, s.store, key)
}

// Stat 经租户后端路由查询对象元数据（不读取对象正文）。
func (r *Registry) Stat(ctx context.Context, key ObjectKey) (ObjectMeta, error) {
	if err := key.Validate(); err != nil {
		return ObjectMeta{}, err
	}
	store, err := r.storeFor(ctx, key.TenantID)
	if err != nil {
		return ObjectMeta{}, err
	}
	return StatObject(ctx, store, key)
}

func localContentType(full string) string { return mime.TypeByExtension(filepath.Ext(full)) }
