#!/usr/bin/env node
import test from 'node:test';
import assert from 'node:assert/strict';

const { slideDurationsFromManifest } = await import('./src/playbackTiming.ts');

test('按页提取实测时长并保留一位小数', () => {
  const manifest = {
    timelineJson: JSON.stringify({
      slides: [
        { slideId: 's1', startUs: 0, endUs: 12_340_000 },
        { slideId: 's2', startUs: 12_340_000, endUs: 12_340_000 },
        { slideId: 's3', startUs: 12_340_000, endUs: 20_000_000 }
      ]
    })
  };
  assert.deepEqual(slideDurationsFromManifest(manifest), { s1: 12.3, s3: 7.7 });
});

test('缺少清单或坏 JSON 返回空对象', () => {
  assert.deepEqual(slideDurationsFromManifest(null), {});
  assert.deepEqual(slideDurationsFromManifest({ timelineJson: '' }), {});
  assert.deepEqual(slideDurationsFromManifest({ timelineJson: '{bad' }), {});
  assert.deepEqual(slideDurationsFromManifest({ timelineJson: '{"slides":[]}' }), {});
});
