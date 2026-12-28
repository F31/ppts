import type { ClientIdentity } from './identity';

type CacheEntry = { expiresAt: number; value?: unknown; promise?: Promise<unknown> };

const entries = new Map<string, CacheEntry>();
const MAX_ENTRIES = 200;

export function identityScopeKey(identity: ClientIdentity): string {
  const credential = identity.accessToken ?? (identity.cookieSession ? 'cookie' : 'headers');
  return `${identity.tenantId}:${identity.userId}:${credential}`;
}

// sharedRead 在短 TTL 内缓存已完成的读取，并合并同一 key 的并发在途请求：
// 外壳与首页同时挂载时共享同一次网络调用；失败不缓存，下一次调用自动重试。
export function sharedRead<T>(key: string, ttlMs: number, loader: () => Promise<T>): Promise<T> {
  const now = Date.now();
  const hit = entries.get(key);
  if (hit) {
    if (hit.promise) return hit.promise as Promise<T>;
    if (hit.expiresAt > now) return Promise.resolve(hit.value as T);
    entries.delete(key);
  }

  const promise = loader().then(
    (value) => {
      entries.set(key, { expiresAt: Date.now() + ttlMs, value });
      if (entries.size > MAX_ENTRIES) {
        const oldest = entries.keys().next().value;
        if (oldest !== undefined) entries.delete(oldest);
      }
      return value;
    },
    (err) => {
      if (entries.get(key)?.promise === promise) entries.delete(key);
      throw err;
    }
  );
  entries.set(key, { expiresAt: 0, promise });
  return promise;
}
