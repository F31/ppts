import test from 'node:test';
import assert from 'node:assert/strict';
import { sharedRead, identityScopeKey } from './src/api/readCache.ts';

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

test('identityScopeKey separates credentials and sessions', () => {
  const base = { tenantId: 't', userId: 'u' };
  assert.notEqual(identityScopeKey({ ...base, accessToken: 'a' }), identityScopeKey({ ...base, accessToken: 'b' }));
  assert.notEqual(identityScopeKey({ ...base, cookieSession: true }), identityScopeKey(base));
});
