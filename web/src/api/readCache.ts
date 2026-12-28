import type { ClientIdentity } from './identity';

type CacheEntry = { expiresAt: number; value?: unknown; promise?: Promise<unknown> };

const entries = new Map<string, CacheEntry>();
const MAX_ENTRIES = 200;
// epoch 防止「invalidate 之后才完成的旧在途请求」把旧数据重新写回缓存。
let epoch = 0;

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

  const startEpoch = epoch;
  const promise = loader().then(
    (value) => {
      if (epoch === startEpoch) {
        entries.set(key, { expiresAt: Date.now() + ttlMs, value });
        if (entries.size > MAX_ENTRIES) {
          const oldest = entries.keys().next().value;
          if (oldest !== undefined) entries.delete(oldest);
        }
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

// invalidateSharedRead 按 key 前缀清除缓存（同时通过 epoch 作废当前尚未落盘的旧在途写入）。
export function invalidateSharedRead(prefix: string): void {
  epoch += 1;
  for (const key of entries.keys()) {
    if (key.startsWith(prefix)) entries.delete(key);
  }
}

// ---- sessionStorage 级 SWR 快照（仅用于卡片/列表等非敏感元数据，登出时整体清理）----
const SESSION_SWR_PREFIX = 'ppts:read-swr:';

function sessionStore(): Storage | null {
  try {
    return typeof sessionStorage !== 'undefined' ? sessionStorage : null;
  } catch {
    return null;
  }
}

export function readSessionSnapshot<T>(key: string, maxAgeMs: number): { data: T; at: number } | null {
  const store = sessionStore();
  if (!store) return null;
  try {
    const raw = store.getItem(SESSION_SWR_PREFIX + key);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as { at?: unknown; data?: T };
    if (typeof parsed.at !== 'number' || parsed.data === undefined || parsed.data === null) return null;
    const age = Date.now() - parsed.at;
    if (age < 0 || age > maxAgeMs) return null;
    return { data: parsed.data, at: parsed.at };
  } catch {
    return null;
  }
}

export function writeSessionSnapshot(key: string, data: unknown): void {
  const store = sessionStore();
  if (!store) return;
  try {
    store.setItem(SESSION_SWR_PREFIX + key, JSON.stringify({ at: Date.now(), data }));
  } catch {
    // 配额满或隐私模式禁用存储：SWR 只是加速层，写入失败不影响真实请求与界面。
  }
}

export function clearSessionSnapshots(): void {
  const store = sessionStore();
  if (!store) return;
  try {
    for (let i = store.length - 1; i >= 0; i--) {
      const k = store.key(i);
      if (k && k.startsWith(SESSION_SWR_PREFIX)) store.removeItem(k);
    }
  } catch {
    /* 忽略存储不可用异常 */
  }
}
