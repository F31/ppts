import test from 'node:test';
import assert from 'node:assert/strict';
import {
  annotatePronunciation,
  buildEffectivePronunciationRules,
  collectLocalPronunciationRules,
  stripPronunciationMarker,
  stripPronunciationMarkersByReading,
  upsertLocalRule
} from './src/scriptPronunciation.ts';

test('annotatePronunciation 标注目标词且不重复嵌套已有标记', () => {
  const once = annotatePronunciation('PCIe 接口很快，PCIe 兼容旧卡', 'PCIe', 'P C I E');
  assert.equal(once, 'PCIe〔读：P C I E〕 接口很快，PCIe〔读：P C I E〕 兼容旧卡');
  const twice = annotatePronunciation(once, 'PCIe', 'P C I E');
  assert.equal(twice, once, '重复标注不得叠加 〔读：〕');
});

test('stripPronunciationMarker 只移除目标词后的读音标记并保留原词', () => {
  const s = 'PCIe〔读：P C I E〕与NVMe〔读：N V M E〕';
  assert.equal(stripPronunciationMarker(s, 'PCIe'), 'PCIe与NVMe〔读：N V M E〕');
});

test('stripPronunciationMarkersByReading 按读音移除且保留原词', () => {
  const s = 'PCIe〔读：P C I E〕与NVMe〔读：P C I E〕';
  assert.equal(stripPronunciationMarkersByReading(s, 'P C I E'), 'PCIe与NVMe');
});

test('collectLocalPronunciationRules 从〔读：〕标记抽取去重词表，本地词优先于词典且长词优先', () => {
  const local = collectLocalPronunciationRules([{ spokenText: 'PCIe〔读：P C I E〕', displayText: '', segmentId: 's', slideId: 'x', status: 'draft' }]);
  const eff = buildEffectivePronunciationRules([
    { pattern: 'PCIe', replacement: '词典读法', enabled: true },
    { pattern: 'PCI', replacement: 'P C I', enabled: true }
  ], local);
  assert.deepEqual(eff.map((r) => r.pattern), ['PCIe', 'PCI']);
  assert.equal(eff[0].source, 'local');
  assert.equal(eff[0].replacement, 'P C I E');
});

test('upsertLocalRule 覆盖同词并忽略空词/空音', () => {
  assert.deepEqual(upsertLocalRule([{ pattern: 'A', replacement: '1' }], 'A', '2'), [{ pattern: 'A', replacement: '2' }]);
  assert.equal(upsertLocalRule([{ pattern: 'A', replacement: '1' }], ' ', 'x').length, 1);
});
