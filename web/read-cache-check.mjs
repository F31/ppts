import test from 'node:test';
import assert from 'node:assert/strict';
import { sharedRead, identityScopeKey, invalidateSharedRead } from './src/api/readCache.ts';

test('concurrent callers share one in-flight loader and cache resolved value', async () => {
  let calls = 0;
  const loader = async () => {
    calls += 1;
    await new Promise((r) => setTimeout(r, 20));
    return { n: 42 };
  };
  const [a, b] = await Promise.all([
    sharedRead('test:k1', 1000, loader),
    sharedRead('test:k1', 1000, loader)
  ]);
  const c = await sharedRead('test:k1', 1000, loader);
  assert.equal(calls, 1);
  assert.equal(a.n, 42);
  assert.equal(a, b);
  assert.equal(a, c);
});

test('rejected reads are evicted so retry actually calls loader', async () => {
  let calls = 0;
  const loader = async () => {
    calls += 1;
    if (calls === 1) throw new Error('network down');
    return 'ok';
  };
  await assert.rejects(() => sharedRead('test:retry', 1000, loader), /network down/);
  assert.equal(await sharedRead('test:retry', 1000, loader), 'ok');
  assert.equal(calls, 2);
});

test('expired entries refetch and distinct keys stay independent', async () => {
  let aCalls = 0;
  const keyA = `test:ttl:${Date.now()}:${Math.random()}`;
  const keyB = `${keyA}:other`;
  await sharedRead(keyA, 10, async () => ++aCalls);
  await sharedRead(keyB, 1000, async () => 99);
  await new Promise((r) => setTimeout(r, 25));
  await sharedRead(keyA, 10, async () => ++aCalls);
  assert.equal(aCalls, 2);
});

test('invalidateSharedRead clears matching keys, blocks stale in-flight writeback, keeps others', async () => {
  let v = 'old';
  await sharedRead('inv:a', 10000, async () => v);
  await sharedRead('keep:b', 10000, async () => 'keep');
  // 先发起一个在途旧请求，随后在请求完成前 invalidate
  let resolveInflight;
  const inflight = new Promise((r) => { resolveInflight = r; });
  const p = sharedRead('inv:inflight', 10000, () => inflight);
  v = 'new';
  invalidateSharedRead('inv:');
  resolveInflight('stale-value');
  assert.equal(await p, 'stale-value'); // 原调用方拿到它自己那次的结果
  assert.equal(await sharedRead('inv:a', 10000, async () => v), 'new');
  assert.equal(await sharedRead('inv:inflight', 10000, async () => 'fresh'), 'fresh');
  assert.equal(await sharedRead('keep:b', 10000, async () => 'refetched'), 'keep');
});

test('identityScopeKey separates credentials and sessions', () => {
  const base = { tenantId: 't', userId: 'u' };
  assert.notEqual(identityScopeKey({ ...base, accessToken: 'a' }), identityScopeKey({ ...base, accessToken: 'b' }));
  assert.notEqual(identityScopeKey({ ...base, cookieSession: true }), identityScopeKey(base));
});

test('session SWR snapshots roundtrip, respect maxAge, survive bad JSON and clear only swr keys', async () => {
  const store = new Map();
  globalThis.sessionStorage = {
    get length() { return store.size; },
    key(i) { return [...store.keys()][i] ?? null; },
    getItem(k) { return store.has(k) ? store.get(k) : null; },
    setItem(k, v) { store.set(String(k), String(v)); },
    removeItem(k) { store.delete(k); }
  };
  const mod = await import('./src/api/readCache.ts');
  try {
    sessionStorage.setItem('ppts.unrelated', 'keep');
    mod.writeSessionSnapshot('s1', [{ id: 'p1' }]);
    assert.deepEqual(mod.readSessionSnapshot('s1', 1000).data, [{ id: 'p1' }]);

    sessionStorage.setItem('ppts:read-swr:bad', '{broken');
    assert.equal(mod.readSessionSnapshot('bad', 1000), null);

    sessionStorage.setItem('ppts:read-swr:expired', JSON.stringify({ at: Date.now() - 5000, data: [1] }));
    assert.equal(mod.readSessionSnapshot('expired', 1000), null);

    mod.clearSessionSnapshots();
    assert.equal(store.get('ppts.unrelated'), 'keep');
    assert.equal(mod.readSessionSnapshot('s1', 10000), null);
  } finally {
    delete globalThis.sessionStorage;
  }
});
