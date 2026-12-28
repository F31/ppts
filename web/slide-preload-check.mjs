#!/usr/bin/env node
import test from 'node:test';
import assert from 'node:assert/strict';

const { shouldAutoPreload, selectAdjacentSlideIds } = await import('./src/pages/projectEditor/slidePreload.ts');

const slides = ['s1', 's2', 's3', 's4', 's5', 's6'];

test('中间页优先预取下一页，再上一页，再往后一页', () => {
  assert.deepEqual(selectAdjacentSlideIds(slides, 's3'), ['s4', 's2', 's5']);
});

test('首尾边界不越界、不含当前页、不重复', () => {
  assert.deepEqual(selectAdjacentSlideIds(slides, 's1'), ['s2', 's3']);
  assert.deepEqual(selectAdjacentSlideIds(slides, 's6'), ['s5', 's4']);
  assert.deepEqual(selectAdjacentSlideIds(['only'], 'only'), []);
  assert.deepEqual(selectAdjacentSlideIds(slides, 'missing'), []);
});

test('省流模式与 2G 关闭自动预取，普通网络开启', () => {
  assert.equal(shouldAutoPreload(undefined), true);
  assert.equal(shouldAutoPreload({ effectiveType: '4g' }), true);
  assert.equal(shouldAutoPreload({ saveData: true, effectiveType: '4g' }), false);
  assert.equal(shouldAutoPreload({ effectiveType: '2g' }), false);
  assert.equal(shouldAutoPreload({ effectiveType: 'slow-2g' }), false);
});
