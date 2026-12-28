package api

import "context"

// Reset 清除指定计数桶（用于登录/改密成功后清零失败计数）。
func (b *memoryBackend) Reset(_ context.Context, scope, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.entries, scope+"\x00"+key)
	return nil
}

func (b *pgBackend) Reset(ctx context.Context, scope, key string) error {
	if b == nil || b.pool == nil {
		return errBackendUnavailable
	}
	_, err := b.pool.Exec(ctx, `DELETE FROM ppts_rate_limit WHERE scope=$1 AND bucket_key=$2`, scope, key)
	return err
}

func (b *failoverBackend) Reset(ctx context.Context, scope, key string) error {
	pctx, cancel := context.WithTimeout(ctx, primaryTimeout)
	if r, ok := b.primary.(interface {
		Reset(context.Context, string, string) error
	}); ok {
		_ = r.Reset(pctx, scope, key)
	}
	cancel()
	if r, ok := b.fallback.(interface {
		Reset(context.Context, string, string) error
	}); ok {
		return r.Reset(ctx, scope, key)
	}
	return nil
}

// resetSharedLimiter 通过可选接口清零计数（测试替身未实现时安全跳过）。
func resetSharedLimiter(ctx context.Context, l *sharedLimiter, key string) {
	if l == nil || l.backend == nil {
		return
	}
	if r, ok := l.backend.(interface {
		Reset(context.Context, string, string) error
	}); ok {
		_ = r.Reset(ctx, l.scope, key)
	}
}
