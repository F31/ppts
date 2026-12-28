#!/usr/bin/env node
// 为新版 UI 冒烟测试准备真实项目数据：上传 PPTX → 解析 → 原文成稿 → 改写两段 → 生成 fake TTS 配音 → 取播放清单。
// 仅使用后端公开 HTTP/Connect 契约，不直接改数据库。
//
// 环境变量：
//   BASE_URL        后端地址（默认 http://127.0.0.1:38091）
//   PPTX_PATH       测试 PPTX（默认 testdata/corpus/generated/s101.pptx）
//   SEED_JSON       输出 JSON 路径（默认 tmp/prototype-ui-e2e/seed.json，与 prototype_smoke.mjs 同名）
//   TTS_VOICE       配音音色（默认 fake-voice，配合 PPTS_TTS_PROVIDER=fake 的 worker）
//   PPTS_TENANT_ID / PPTS_USER_ID  非 local 模式下指定身份头（local=true 时自动读 /auth/config）
import fs from 'node:fs';
import path from 'node:path';
import crypto from 'node:crypto';
import { fileURLToPath } from 'node:url';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const base = (process.env.BASE_URL || 'http://127.0.0.1:38091').replace(/\/$/, '');
const pptxPath = process.env.PPTX_PATH || path.join(repoRoot, 'testdata/corpus/generated/s101.pptx');
const outPath = process.env.SEED_JSON || path.join(repoRoot, 'tmp/prototype-ui-e2e/seed.json');
const voiceId = process.env.TTS_VOICE || 'fake-voice';
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

const cfg = await fetch(base + '/auth/config').then((r) => {
  if (!r.ok) throw new Error(`GET /auth/config HTTP ${r.status}（后端未就绪？）`);
  return r.json();
});
const tenantId = process.env.PPTS_TENANT_ID || cfg.tenant_id || '00000000-0000-0000-0000-000000000001';
const userId = process.env.PPTS_USER_ID || cfg.user_id || 'local-user';

const baseHeaders = { 'Content-Type': 'application/json', 'X-PPTS-Tenant-ID': tenantId, 'X-PPTS-User-ID': userId };
let headers = { ...baseHeaders };

async function call(p, body, extra = {}) {
  const r = await fetch(base + p, { method: 'POST', headers: { ...headers, ...extra }, body: JSON.stringify(body ?? {}) });
  const txt = await r.text();
  if (!r.ok) throw new Error(`${p} HTTP ${r.status}: ${txt.slice(0, 400)}`);
  return txt ? JSON.parse(txt) : {};
}

async function waitJob(jobId, label, timeoutMs = 120000) {
  const end = Date.now() + timeoutMs;
  while (Date.now() < end) {
    const j = await call('/ppts.v1.JobService/Get', { jobId });
    if (j.state === 'JOB_STATE_SUCCEEDED') return j;
    if (j.state === 'JOB_STATE_FAILED' || j.state === 'JOB_STATE_CANCELED') {
      throw new Error(`${label} 任务失败: ${JSON.stringify(j).slice(0, 500)}`);
    }
    await sleep(800);
  }
  throw new Error(`${label} 任务超时 (${jobId})`);
}

const project = (await call('/ppts.v1.ProjectService/Create', { title: `新原型 UI 冒烟 ${new Date().toISOString()}` })).project;
const projectId = project.id;
const file = fs.readFileSync(pptxPath);
const sess = await call('/ppts.v1.UploadService/CreateUpload', {
  projectId, filename: path.basename(pptxPath), sizeBytes: file.length,
  contentType: 'application/vnd.openxmlformats-officedocument.presentationml.presentation'
});
for (const u of sess.signedUploadUrls) {
  const r = await fetch(u.startsWith('http') ? u : base + u, { method: 'PUT', headers: { 'Content-Type': 'application/octet-stream' }, body: file });
  if (!r.ok) throw new Error(`分片上传失败 HTTP ${r.status}`);
}
const hash = crypto.createHash('sha256').update(file).digest('hex');
const up = await call('/ppts.v1.UploadService/CompleteUpload', { uploadId: sess.uploadId, expectedHash: hash, sizeBytes: file.length });
await waitJob(up.jobId, '解析');

const gl = await call('/ppts.v1.ProjectService/GetSlides', { projectId });
const slides = gl.slides || [];
const ids = slides.map((s) => s.slideId);
if (!ids.length) throw new Error('解析后页列表为空');
headers = { ...baseHeaders, 'X-PPTS-Source-Revision': String(Number(gl.revisionNo) || 1), 'X-PPTS-Language': 'zh-CN' };

const d = await fetch(`${base}/projects/${projectId}/script-draft`, {
  method: 'POST', headers,
  body: JSON.stringify({ slideIds: ids, mode: 'original', sourceMode: 'page_content', language: 'zh-CN', overwrite: true })
});
if (!d.ok) throw new Error(`script-draft HTTP ${d.status}: ${(await d.text()).slice(0, 300)}`);
const { jobId: draftJobId } = await d.json();
await waitJob(draftJobId, '原文成稿');

for (let i = 0; i < ids.length; i++) {
  const slideId = ids[i];
  const cur = await call('/ppts.v1.ScriptService/Get', { projectId, slideId });
  const texts = [
    `第 ${i + 1} 页第一部分：我们先看整体背景与核心目标，帮助大家快速进入主题。`,
    '接下来关注关键数据与落地路径，明确下一步的行动重点。'
  ];
  const segments = texts.map((text, n) => ({
    segmentId: `${slideId}-seg-${n + 1}`, slideId, displayText: text, spokenText: text, status: 'draft'
  }));
  await call('/ppts.v1.ScriptService/Update', { projectId, slideId, expectedRevision: cur.revision, segments });
}

const gen = await call('/ppts.v1.NarrationService/CreateGeneration', {
  projectId, slideIds: ids, voiceId, ratePercent: 100, lockConfirmedOnly: false
}, { 'Idempotency-Key': `prototype-ui-smoke-${Date.now()}` });
await waitJob(gen.jobId, '配音生成');

const nar = await call('/ppts.v1.PlaybackService/GetNarration', { projectId });
if (!nar.ready || !nar.timelineKey) throw new Error('配音完成但 GetNarration.ready 不为 true');
const manifest = await call('/ppts.v1.PlaybackService/GetManifest', {
  projectId, timelineKey: nar.timelineKey, pagePngKeys: nar.pagePngKeys || [], ttlSeconds: 3600
});
const timeline = JSON.parse(manifest.timelineJson);
if (!(timeline.subtitles || []).length) throw new Error('播放清单时间轴没有字幕，无法验收播放器文稿侧栏');

fs.mkdirSync(path.dirname(outPath), { recursive: true });
fs.writeFileSync(outPath, JSON.stringify({ projectId, manifest }, null, 2));
console.log(`[prototype_seed] OK projectId=${projectId} slides=${ids.length} subtitles=${timeline.subtitles.length} -> ${outPath}`);
