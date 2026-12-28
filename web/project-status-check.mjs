import test from 'node:test';
import assert from 'node:assert/strict';

const m = await import('./src/pages/projects/projectStatus.ts');

const t = (key, vars) => {
  const known = {
    'projects.statusDraft': '草稿',
    'projects.stateWaitingScript': '待生成讲稿',
    'projects.statusGenerating': '生成中',
    'projects.stateJobProgress': `${vars?.kind} ${vars?.pct}%`,
    'projects.statusExported': '已完成',
    'projects.stateExported': '已导出成片',
    'projects.statusPlayable': '可播放',
    'projects.statePlayable': '成片可播放',
    'projects.statusInProgress': '进行中',
    'projects.stateVoiceProgress': `配音 ${vars?.voiced} / ${vars?.total}`,
    'projects.stateScriptProgress': `讲稿 ${vars?.count} 页`,
    'pipeline.import': '导入',
    'pipeline.script': '讲稿',
    'pipeline.voice': '配音',
    'pipeline.animation': '动效',
    'pipeline.export': '导出',
    'pipeline.stepsProgress': `完成 ${vars?.done} / ${vars?.total} 步`
  };
  return known[key] ?? key;
};

const proj = (rev = 1) => ({ id: 'p1', tenantId: 't', owner: 'u', title: 'Demo', currentRevision: rev, archived: false, createdAtUnix: 100 });
const job = (state, progressPercent) => ({ jobId: 'j1', projectId: 'p1', kind: 'narration', state, progressPercent, attempt: 1, inputSnapshot: '', createdAtUnix: 1, updatedAtUnix: 2 });

test('未上传/未解析 PPT 的项目归为草稿且不伪造进度百分比', () => {
  const c = m.describeProjectCard(proj(0), m.EMPTY_SUMMARY, undefined, t);
  assert.equal(c.bucket, 'draft');
  assert.equal(c.progressPct, null, '未知进度不得写成 0% 假进度');
});

test('进行中任务优先使用任务真实百分比', () => {
  const c = m.describeProjectCard(proj(1), m.EMPTY_SUMMARY, job('JOB_STATE_RUNNING', 64), t, '配音生成');
  assert.equal(c.bucket, 'editing');
  assert.equal(c.progressPct, 64);
  assert.ok(c.stateLabel.includes('64%'));
});

test('配音页数进度来自 voice status，不在配音完成前把项目标为可播放', () => {
  const s = { ...m.EMPTY_SUMMARY, voiceKnown: true, voiceStatus: 'partial', slideCount: 20, voicedPages: 10 };
  const c = m.describeProjectCard(proj(1), s, undefined, t);
  assert.equal(c.bucket, 'editing');
  assert.equal(c.progressPct, 50);
  const pipe = m.buildPipeline(proj(1), s, t);
  assert.equal(pipe.steps[2].label, '配音');
  assert.equal(pipe.steps[2].state, 'active');
  assert.equal(pipe.steps[3].state, 'todo', '配音未完成时动效不能标 active 或 done');
});

test('已完成配音/已导出的项目进度 100%，流水线前五步顺序正确', () => {
  const s = { ...m.EMPTY_SUMMARY, voiceKnown: true, voiceStatus: 'complete', slideCount: 10, voicedPages: 10, scriptSlides: 10, hasExport: true, animSpecs: 10 };
  const c = m.describeProjectCard(proj(1), s, undefined, t);
  assert.equal(c.bucket, 'ready');
  assert.equal(c.progressPct, 100);
  const pipe = m.buildPipeline(proj(1), s, t);
  assert.equal(pipe.steps.map((x) => x.label).join(','), '导入,讲稿,配音,动效,导出');
  assert.ok(pipe.steps.every((x) => x.state === 'done'));
});

test('无运行时导入：模块可在 Node strip-types 下独立加载', () => {
  assert.equal(typeof m.buildPipeline, 'function');
  assert.equal(typeof m.EMPTY_SUMMARY.coverUrl, 'object');
});
