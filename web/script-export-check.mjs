#!/usr/bin/env node
import test from 'node:test';
import assert from 'node:assert/strict';

const { collectScriptSlides, buildScriptMarkdown, buildScriptJson, scriptExportFilename } = await import(
  './src/scriptExport.ts'
);

const slides = [
  { slideId: 's1', title: '封面' },
  { slideId: 's2', title: '数据' },
  { slideId: 's3', title: '' }
];
const scripts = {
  s2: {
    projectId: 'p',
    slideId: 's2',
    language: 'zh-CN',
    revision: 1,
    status: 'draft',
    segments: [
      { segmentId: 'seg1', slideId: 's2', displayText: ' 第一段 ', spokenText: '' },
      { segmentId: 'seg2', slideId: 's2', displayText: '', spokenText: '第二段' }
    ]
  }
};

test('按页面顺序汇总讲稿并保留缺稿页占位', () => {
  const rows = collectScriptSlides(slides, scripts);
  assert.equal(rows.length, 3);
  assert.deepEqual(rows.map((r) => [r.index, r.slideId, r.title, r.text]), [
    [1, 's1', '封面', ''],
    [2, 's2', '数据', '第一段\n\n第二段'],
    [3, 's3', 's3', '']
  ]);
});

test('Markdown 导出包含标题、页标题与缺稿占位，末尾单换行', () => {
  const md = buildScriptMarkdown('年度复盘', collectScriptSlides(slides, scripts));
  assert.match(md, /^# 年度复盘\n/);
  assert.match(md, /共 3 页。/);
  assert.match(md, /## 1\. 封面\n\n_本页暂无讲稿_\n/);
  assert.match(md, /## 2\. 数据\n\n第一段\n\n第二段\n/);
  assert.ok(md.endsWith('\n') && !md.endsWith('\n\n'));
});

test('JSON 导出结构化且时间可控', () => {
  const json = buildScriptJson('年度复盘', collectScriptSlides(slides, scripts), '2026-12-28T00:00:00.000Z');
  const parsed = JSON.parse(json);
  assert.equal(parsed.projectTitle, '年度复盘');
  assert.equal(parsed.exportedAt, '2026-12-28T00:00:00.000Z');
  assert.equal(parsed.slides[1].text, '第一段\n\n第二段');
});

test('导出文件名过滤非法字符并限制长度', () => {
  assert.equal(scriptExportFilename('产品/复盘: 2026?', 'p1'), '产品-复盘- 2026--script.md');
  assert.equal(scriptExportFilename('   ', 'p1'), 'p1-script.md');
  assert.equal(scriptExportFilename('a'.repeat(80), 'p1').length, 'a'.repeat(60).length + '-script.md'.length);
});
