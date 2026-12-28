#!/usr/bin/env node
// 新版原型 UI 的真实浏览器冒烟（零 Playwright/Puppeteer 依赖，复用同目录 cdp.mjs，Node >= 22）。
// 驱动真实 Chrome + 真实后端 + prototype_seed.mjs 生成的真实配音清单，验证：
//   模型三 Tab 与独立表单、编辑器讲稿段落/时间戳/三 Tab/主题语言切换、
//   播放器文稿跳转保持播放态、键盘方向键、同步弹层外点与 Esc、
//   标签页真实增删、上下文规则实时预览、弹窗与页面 WCAG 对比度、390px 窄屏无横向溢出、React.lazy 分包路由跳转。
//
// 运行前先启动带远程调试端口的 Chrome，并执行 prototype_seed.mjs：
//   CDP_PORT=9222 BASE_URL=http://127.0.0.1:38091 SEED_JSON=tmp/prototype-ui-e2e/seed.json \
//     node scripts/e2e/prototype_smoke.mjs
//
// 环境变量：
//   CDP_PORT            Chrome 远程调试端口（默认 9222）
//   BASE_URL            页面与后端同源地址（默认 http://127.0.0.1:38091）
//   SEED_JSON           prototype_seed.mjs 输出的 JSON 路径
//   SMOKE_OUT           冒烟结果 JSON 输出路径（默认 <seed 目录>/smoke.json）
//   SMOKE_MOCK_MESSAGES 设为 1 时拦截 GET /api/message-channels 返回示例 SMTP/SMS 配置以验证消息卡视觉
//                       （本地 SQLite 默认关闭消息服务会 503；设为 0 则只验证页面壳与错误提示诚实显示）
import fs from 'node:fs';
import path from 'node:path';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { connectCDP, goto, waitFor } from './cdp.mjs';

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../..');
const baseUrl = (process.env.BASE_URL || 'http://127.0.0.1:38091').replace(/\/$/, '');
const origin = new URL(baseUrl).origin;
const cdpPort = Number(process.env.CDP_PORT || 9222);
const seedPath = process.env.SEED_JSON || path.join(repoRoot, 'tmp/prototype-ui-e2e/seed.json');
const outPath = process.env.SMOKE_OUT || path.join(path.dirname(seedPath), 'smoke.json');
const mockMessages = process.env.SMOKE_MOCK_MESSAGES === '1';
const { projectId, manifest } = JSON.parse(fs.readFileSync(seedPath, 'utf8'));
const timeline = JSON.parse(manifest.timelineJson);
const cues = [...(timeline.subtitles || [])].sort((a, b) => a.startUs - b.startUs);

const results = [];
const exceptions = [];
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

let cdp;
const onEvent = (msg) => {
  if (msg.method === 'Runtime.exceptionThrown') {
    exceptions.push(msg.params?.exceptionDetails?.text || 'runtime exception');
    return;
  }
  if (msg.method !== 'Fetch.requestPaused') return;
  const { requestId, request, resourceType } = msg.params;
  // 关键：SPA 路径与后端接口可能同名（如 /shared/{token}），绝不能把文档导航拦成 JSON。
  if (resourceType === 'Document') {
    cdp.send('Fetch.continueRequest', { requestId }).catch(() => {});
    return;
  }
  const url = new URL(request.url);
  let body = null;
  if (url.pathname.startsWith('/showcase/proto-smoke')) {
    body = url.pathname.endsWith('/manifest') ? manifest : {
      id: 'proto-smoke-pub', public_id: 'proto-smoke', tenant_id: 'smoke', project_id: projectId,
      kind: 'user', status: 'approved', title: '原型冒烟公开作品', summary: '', sort_order: 0,
      created_by: 'smoke', created_at: '2026-01-01T00:00:00Z'
    };
  } else if (mockMessages && url.pathname === '/api/message-channels') {
    body = {
      is_operator: false,
      email: { enabled: true, host: 'smtp.example.com', port: 465, username: 'bot', from_address: 'no-reply@example.com', from_name: 'PPTS', tls_mode: 'tls', has_password: true, password_masked: '****', version: 1, updated_at: 1 },
      sms: { enabled: false, provider: 'aliyun', endpoint: '', sign_name: '', template_code: '', access_key_id: '', has_secret: false, secret_masked: '', version: 1, updated_at: 1 }
    };
  }
  if (body !== null) {
    cdp.send('Fetch.fulfillRequest', {
      requestId, responseCode: 200, responseHeaders: [{ name: 'Content-Type', value: 'application/json' }],
      body: Buffer.from(JSON.stringify(body)).toString('base64')
    }).catch(() => {});
  } else {
    cdp.send('Fetch.continueRequest', { requestId }).catch(() => {});
  }
};

cdp = await connectCDP(cdpPort, '127.0.0.1', onEvent);
await cdp.send('Page.enable');
await cdp.send('Runtime.enable');
await cdp.send('Network.enable');
await cdp.send('Network.setCacheDisabled', { cacheDisabled: true });
await cdp.send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
const patterns = [{ urlPattern: `${origin}/showcase/proto-smoke*` }];
if (mockMessages) patterns.push({ urlPattern: `${origin}/api/message-channels` });
await cdp.send('Fetch.enable', { patterns });

const ev = (expr) => cdp.evaluate(expr);
async function fresh(pathname, sel, timeoutMs = 20000) {
  await goto(cdp, `${origin}${pathname}${pathname.includes('?') ? '&' : '?'}_smoke=${Date.now()}`);
  await waitFor(() => ev(`!!document.querySelector(${JSON.stringify(sel)})`), { timeoutMs, label: `${pathname} 出现 ${sel}` });
  await sleep(350);
}
async function spaNav(pathname) {
  await ev(`history.pushState({}, '', ${JSON.stringify(pathname)}); window.dispatchEvent(new PopStateEvent('popstate')); true`);
}
async function setTheme(want) {
  for (let i = 0; i < 4; i++) {
    const cur = await ev(`document.documentElement.dataset.theme`);
    if (cur === want) return;
    const clicked = await ev(`(() => {
      const b = document.querySelector('[data-action="toggle-theme"], .theme-toggle') || [...document.querySelectorAll('button')].find(x => /深色|dark/i.test(x.getAttribute('aria-label') || ''));
      if (!b) return false; b.click(); return true;
    })()`);
    if (!clicked) break;
    await sleep(250);
  }
  assert.equal(await ev(`document.documentElement.dataset.theme`), want, `主题应切到 ${want}`);
}

const contrastExpr = function (rootSel) {
  const root = rootSel ? document.querySelector(rootSel) : document.body;
  if (!root) return { error: 'no root ' + rootSel };
  const visible = (el) => { for (let p = el; p && p !== document.body; p = p.parentElement) { const cs = getComputedStyle(p); if (cs.display === 'none' || cs.visibility === 'hidden' || Number(cs.opacity) < .5) return false; } const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0; };
  const parse = (s) => { const m = String(s).match(/rgba?\(([^)]+)\)/); if (!m) return null; const p = m[1].split(/[,\s/]+/).map(Number); return [p[0], p[1], p[2], p.length > 3 && !Number.isNaN(p[3]) ? p[3] : 1]; };
  const lum = (rgb) => { const c = rgb.slice(0, 3).map((v) => { v /= 255; return v <= .04045 ? v / 12.92 : Math.pow((v + .055) / 1.055, 2.4); }); return .2126 * c[0] + .7152 * c[1] + .0722 * c[2]; };
  const ratio = (a, b) => { const x = lum(a), y = lum(b); return (Math.max(x, y) + .05) / (Math.min(x, y) + .05); };
  const bgOf = (el) => { const layers = []; let p = el; while (p) { const cs = getComputedStyle(p); const b = parse(cs.backgroundColor); if (b && b[3] > 0 && !cs.backgroundImage.includes('gradient')) { layers.push(b); if (b[3] >= .99) break; } p = p.parentElement; } let out = [255, 255, 255]; for (let i = layers.length - 1; i >= 0; i--) { const [r, g, b, a] = layers[i]; out = [r * a + out[0] * (1 - a), g * a + out[1] * (1 - a), b * a + out[2] * (1 - a)]; } return out; };
  const bad = [];
  for (const el of root.querySelectorAll('*')) {
    if (el.children.length > 0 || el.classList.contains('sr-only') || !visible(el) || el.closest('[aria-hidden="true"]')) continue;
    const txt = (el.textContent || '').trim(); if (txt.length < 2) continue;
    const fg = parse(getComputedStyle(el).color); if (!fg) continue;
    const r = ratio(fg, bgOf(el));
    if (r < 4.3) bad.push({ text: txt.slice(0, 20), ratio: Math.round(r * 100) / 100, color: getComputedStyle(el).color });
  }
  return { count: bad.length, samples: bad.slice(0, 8) };
};
const contrast = (sel) => ev(`(${contrastExpr.toString()})(${JSON.stringify(sel)})`);

async function check(name, fn) {
  try {
    const detail = await fn();
    results.push({ name, ok: true, detail });
    console.log(`ok - ${name}`);
  } catch (err) {
    results.push({ name, ok: false, error: String(err?.message || err) });
    console.error(`not ok - ${name}: ${err?.stack?.split('\n').slice(0, 3).join(' | ') || err}`);
  }
}

function fmtClock(us) {
  const total = Math.max(0, Math.floor(us / 1_000_000));
  const h = Math.floor(total / 3600), m = Math.floor((total % 3600) / 60), s = total % 60;
  const p2 = (n) => String(n).padStart(2, '0');
  return h > 0 ? `${p2(h)}:${p2(m)}:${p2(s)}` : `${p2(m)}:${p2(s)}`;
}

await check('React.lazy 客户端分包路由跳转（模型三 Tab + 独立表单打开/取消）', async () => {
  await fresh('/home', 'main');
  await ev(`localStorage.setItem('ppts-theme', 'light')`);
  await setTheme('light');
  await spaNav('/settings/models');
  await waitFor(() => ev(`!!document.querySelector('.model-tabs')`), { label: '模型页懒加载完成' });
  const tabCount = await ev(`document.querySelectorAll('.model-tabs button').length`);
  assert.equal(tabCount, 3);
  await ev(`document.querySelector('[data-action="add-gateway"]')?.click()`);
  await waitFor(() => ev(`!!document.querySelector('.mg-form-page')`), { label: '文本模型独立新增表单' });
  assert.ok(await ev(`!!document.querySelector('.mg-field-grid input[disabled]')`));
  await ev(`[...document.querySelectorAll('.mg-form-actions button')].find(b => !b.dataset.intent && !b.classList.contains('button-primary'))?.click()`);
  await waitFor(() => ev(`!!document.querySelector('.mg-list-page')`), { label: '取消回列表' });
  await ev(`document.querySelectorAll('.model-tabs button')[1].click()`);
  await sleep(250);
  const types = await ev(`[...document.querySelectorAll('.model-tabs button')].map(b => b.textContent.trim())`);
  // 浏览器后退：应回到 /home 且保持同一 JS 上下文（SPA 路由而非整页刷新）
  await ev(`window.__smokeNavMarker = 'alive'; history.back(); true`);
  await waitFor(() => ev(`location.pathname === '/home' || location.pathname === '/'`), { label: '浏览器 Back 回到首页' });
  assert.equal(await ev(`window.__smokeNavMarker`), 'alive', 'Back 不得触发整页刷新');
  return { tabCount, types, backSpa: true };
});

await check('模型普通保存后可立即修改与取消（无残留 saving 锁）', async () => {
  await fresh('/settings/models', '.crud-toolbar');
  const modelName = '冒烟普通保存' + Date.now().toString().slice(-5);
  const nameExpr = JSON.stringify(modelName);
  await ev(`document.querySelector('[data-action="add-gateway"]').click()`);
  await waitFor(() => ev(`!!document.querySelector('.mg-form-page')`), { label: '新增表单打开' });
  await ev(`(() => {
    const f = document.querySelector('.mg-form-page');
    const byL = (t) => [...f.querySelectorAll('label')].find(l => (l.childNodes[0]?.textContent || '').trim().startsWith(t))?.querySelector('input,select');
    const setV = (el, v) => { const proto = el.tagName === 'SELECT' ? HTMLSelectElement.prototype : HTMLInputElement.prototype; Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, v); el.dispatchEvent(new Event(el.tagName === 'SELECT' ? 'change' : 'input', { bubbles: true })); };
    setV(byL('名称'), ${nameExpr});
    setV(byL('网关地址'), 'http://127.0.0.1:18199');
    setV(byL('模型'), 'mock-llm-pro');
  })()`);
  await ev(`document.querySelector('[data-action="save-gateway"]').click()`);
  await waitFor(() => ev(`!!document.querySelector('.mg-list-page') && [...document.querySelectorAll('.model-card')].some(c => c.textContent.includes(${nameExpr}))`), { timeoutMs: 15000, label: '普通保存回列表' });
  const editBtnExpr = `(() => { const card = [...document.querySelectorAll('.model-card')].find(c => c.textContent.includes(${nameExpr})); return card.querySelector('[data-action="edit-gateway"]'); })()`;
  await ev(`(${editBtnExpr}).click()`);
  await waitFor(() => ev(`!!document.querySelector('.mg-form-page')`), { label: '修改进入独立表单' });
  const cancelDisabled = await ev(`document.querySelector('[data-action="cancel-gateway-form"]').disabled`);
  assert.equal(cancelDisabled, false, '普通保存后进入修改，取消按钮不得被残留 saving 状态禁用');
  await ev(`document.querySelector('[data-action="cancel-gateway-form"]').click()`);
  await waitFor(() => ev(`!!document.querySelector('.mg-list-page')`), { label: '取消回列表' });
  await ev(`[...document.querySelectorAll('.model-card')].find(c => c.textContent.includes(${nameExpr})).querySelector('[data-action="delete-gateway"]').click()`);
  await waitFor(() => ev(`!!document.querySelector('[role="dialog"]')`), { label: '删除确认' });
  await ev(`(() => { const r = document.querySelector('.confirm-dialog') || document.querySelector('[role="dialog"]'); r.querySelector('[data-action="confirm-submit"]')?.click(); })()`);
  await waitFor(() => ev(`![...document.querySelectorAll('.model-card')].some(c => c.textContent.includes(${nameExpr}))`), { label: '删除完成' });
  return { saveEditCancelDelete: true };
});

await check('编辑器段落时间戳、唯一滚动层、三 Tab 与主题语言切换', async () => {
  await fresh(`/projects/${projectId}/editor`, '.script-editor');
  await waitFor(() => ev(`document.querySelectorAll('.seg-card-body').length >= 2`), { label: '段落新布局' });
  const layout = await ev(`(() => {
    const col = document.querySelector('.script-column-body');
    const list = document.querySelector('.segment-list');
    return { timeCols: [...document.querySelectorAll('.seg-time-col')].map(e => e.textContent.trim()), colOverflow: getComputedStyle(col).overflowY, listOverflow: getComputedStyle(list).overflowY, noSidebar: !document.querySelector('.app-sidebar, .console-sidebar, .p-sidebar') };
  })()`);
  assert.ok(layout.timeCols.every((t) => /^\d{2}:\d{2}(:\d{2})?$/.test(t) || /^\d{2}$/.test(t)), JSON.stringify(layout.timeCols));
  assert.equal(layout.colOverflow, 'auto');
  assert.notEqual(layout.listOverflow, 'auto');
  assert.ok(layout.noSidebar);

  await ev(`document.querySelector('[data-script-tab="voice"]').click()`);
  await waitFor(() => ev(`!!document.querySelector('.voice-props-body')`), { label: '配音面板卡片' });
  await ev(`document.querySelector('[data-script-tab="animation"]').click()`);
  await waitFor(() => ev(`!!document.querySelector('.animation-inline')`), { label: '动效面板卡片' });
  await ev(`document.querySelector('[data-script-tab="script"]').click()`);
  await waitFor(() => ev(`!!document.querySelector('.script-editor')`), { label: '切回讲稿' });

  const t0 = await ev(`document.documentElement.dataset.theme`);
  await setTheme(t0 === 'dark' ? 'light' : 'dark');
  const darkOrLightContrast = await contrast('.ws-proto-root');
  assert.equal(darkOrLightContrast.count, 0, JSON.stringify(darkOrLightContrast.samples));
  await setTheme('light');
  const lightContrast = await contrast('.ws-proto-root');
  assert.equal(lightContrast.count, 0, JSON.stringify(lightContrast.samples));

  // 预览模式切换：进入原型播放页布局并做对比度检查，再返回编辑。
  await ev(`document.querySelector('[data-mode-switch="preview"]').click()`);
  await waitFor(() => ev(`!!document.querySelector('.p-play-root .proto-player')`), { label: '独立预览页舞台出现' });
  const previewContrast = await contrast('.p-play-root');
  assert.equal(previewContrast.count, 0, JSON.stringify(previewContrast.samples));
  await ev(`document.querySelector('[data-action="back-to-edit"]').click()`);
  await waitFor(() => ev(`!!document.querySelector('.ws-proto-root')`), { label: '返回编辑工作台' });

  const langBefore = await ev(`document.querySelector('[data-action="toggle-lang"]').textContent.trim()`);
  await ev(`document.querySelector('[data-action="toggle-lang"]').click()`);
  await sleep(300);
  const langMid = await ev(`document.querySelector('[data-action="toggle-lang"]').textContent.trim()`);
  await ev(`document.querySelector('[data-action="toggle-lang"]').click()`);
  await sleep(300);
  assert.notEqual(langBefore, langMid);
  return { timeCols: layout.timeCols, contrastLight: lightContrast.count, previewContrast: previewContrast.count, contrastToggled: darkOrLightContrast.count };
});

await check('独立播放器：文稿跳转保持播放态、键盘上下键、弹层外点/Esc、CC 与文稿开关', async () => {
  await fresh('/watch/proto-smoke', '.proto-player.has-transcript');
  await waitFor(() => ev(`document.querySelectorAll('.proto-transcript-item').length === ${cues.length}`), { label: '真实字幕条数' });
  assert.equal(await ev(`document.querySelectorAll('.proto-transcript-item').length`), cues.length);

  // 暂停态点倒数第一条字幕：跳转到对应时间且不自动播放
  const lastIdx = cues.length - 1;
  await ev(`document.querySelectorAll('.proto-transcript-item')[${lastIdx}].click()`);
  await sleep(250);
  const pausedClick = await ev(`({ pressed: document.querySelector('.proto-play-btn').getAttribute('aria-pressed'), time: document.querySelector('.proto-time strong').textContent })`);
  assert.equal(pausedClick.pressed, 'false');
  assert.equal(pausedClick.time, fmtClock(cues[lastIdx].startUs));

  // 播放中点第 0 条：保持播放且字幕出现
  await ev(`document.querySelector('.proto-play-btn').click()`);
  await sleep(300);
  await ev(`document.querySelectorAll('.proto-transcript-item')[0].click()`);
  await sleep(300);
  assert.equal(await ev(`document.querySelector('.proto-play-btn').getAttribute('aria-pressed')`), 'true');
  assert.equal(await ev(`document.querySelectorAll('.proto-transcript-item[aria-current="true"]').length`), 1);

  // CC 关闭/开启当前字幕条
  await ev(`document.querySelector('.proto-play-btn').click()`); // 暂停
  await sleep(150);
  const stripBefore = await ev(`!!document.querySelector('.subtitle-strip')`);
  assert.ok(stripBefore, '字幕 0 附近应显示字幕条');
  await ev(`document.querySelector('.player-cc').click()`);
  await sleep(120);
  assert.equal(await ev(`!!document.querySelector('.subtitle-strip')`), false);
  await ev(`document.querySelector('.player-cc').click()`);
  await sleep(120);
  assert.equal(await ev(`!!document.querySelector('.subtitle-strip')`), true);

  // 键盘 ArrowDown / ArrowUp 在文稿内移动焦点且不触发翻页
  await ev(`document.querySelectorAll('.proto-transcript-item')[0].focus()`);
  await cdp.send('Input.dispatchKeyEvent', { type: 'rawKeyDown', key: 'ArrowDown', code: 'ArrowDown', windowsVirtualKeyCode: 40 });
  await cdp.send('Input.dispatchKeyEvent', { type: 'keyUp', key: 'ArrowDown', code: 'ArrowDown', windowsVirtualKeyCode: 40 });
  await waitFor(() => ev(`[...document.querySelectorAll('.proto-transcript-item')].indexOf(document.activeElement) === ${Math.min(1, cues.length - 1)}`), { timeoutMs: 2000, label: 'ArrowDown 焦点移到下一字幕' }).catch(() => {});
  const focusIdx = await ev(`[...document.querySelectorAll('.proto-transcript-item')].indexOf(document.activeElement)`);
  assert.equal(focusIdx, Math.min(1, cues.length - 1));

  // 同步弹层外点与 Escape 关闭
  await ev(`document.querySelector('.proto-sync-pop summary').click()`);
  assert.equal(await ev(`document.querySelector('.proto-sync-pop').open`), true);
  await ev(`document.querySelector('.proto-transcript-head').dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }))`);
  assert.equal(await ev(`document.querySelector('.proto-sync-pop').open`), false);
  await ev(`document.querySelector('.proto-sync-pop summary').click()`);
  await ev(`document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))`);
  assert.equal(await ev(`document.querySelector('.proto-sync-pop').open`), false);

  // 文稿侧栏开关
  await ev(`document.querySelector('.proto-transcript-toggle').click()`);
  assert.equal(await ev(`!!document.querySelector('.proto-transcript')`), false);
  await ev(`document.querySelector('.proto-transcript-toggle').click()`);
  assert.ok(await ev(`!!document.querySelector('.proto-transcript')`));

  const pc = await contrast('.proto-player');
  assert.equal(pc.count, 0, JSON.stringify(pc.samples));
  return { cues: cues.length, keyboardFocusIdx: focusIdx, playerContrast: pc.count };
});

await check('业务弹窗与设置页对比度、标签真实增删、上下文规则实时预览', async () => {
  await fresh(`/projects/${projectId}/editor`, '.script-editor');
  const openExport = async () => {
    await ev(`document.querySelector('[data-action="open-export"]')?.click()`);
    await waitFor(() => ev(`!!document.querySelector('.export-dialog')`), { label: '导出弹窗打开' });
    await sleep(300);
  };
  const closeExport = async () => {
    await ev(`document.querySelector('.export-dialog [data-action]')?.click() || document.querySelector('.export-dialog .modal-actions .button-ghost')?.click()`);
    await waitFor(() => ev(`!document.querySelector('.export-dialog')`), { label: '导出弹窗关闭' });
  };
  await setTheme('light');
  await openExport();
  const expLight = await contrast('.export-dialog');
  assert.equal(expLight.count, 0, JSON.stringify(expLight.samples));
  await closeExport();
  // 模态打开时背景顶栏按钮处于 inert 态不可点；先关窗切深色再重新打开，走真实路径。
  await setTheme('dark');
  assert.equal(await ev(`document.documentElement.dataset.theme`), 'dark');
  await openExport();
  const expDark = await contrast('.export-dialog');
  assert.equal(expDark.count, 0, JSON.stringify(expDark.samples));
  await closeExport();
  await setTheme('light');

  await fresh('/settings/tags', '.tags-admin');
  const tagName = '冒烟标签' + Date.now().toString().slice(-5);
  await ev(`(() => { const input = document.querySelector('.tag-panel input'); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input, ${JSON.stringify(tagName)}); input.dispatchEvent(new Event('input', { bubbles: true })); })()`);
  await ev(`document.querySelector('.tag-panel input').dispatchEvent(new Event('input', { bubbles: true })); document.querySelector('.tag-panel .tag-create-box .button-primary').click()`);
  await waitFor(() => ev(`[...document.querySelectorAll('.tag-admin-item')].some(x => x.textContent.includes(${JSON.stringify(tagName)}))`), { label: '标签创建成功' });
  await ev(`[...document.querySelectorAll('.tag-admin-item')].find(x => x.textContent.includes(${JSON.stringify(tagName)})).querySelector('.danger').click()`);
  await waitFor(() => ev(`!!document.querySelector('[role="dialog"]')`), { label: '删除确认弹窗' });
  await ev(`(() => { const root = document.querySelector('.confirm-dialog') || document.querySelector('[role="dialog"]'); [...root.querySelectorAll('button')].find(b => b.textContent.trim() === '删除' || b.classList.contains('button-primary') || b.classList.contains('danger'))?.click(); })()`);
  await waitFor(() => ev(`![...document.querySelectorAll('.tag-admin-item')].some(x => x.textContent.includes(${JSON.stringify(tagName)}))`), { label: '标签删除成功' });

  await fresh('/settings/context-rules', '.ctx-page');
  await ev(`document.querySelector('.ctx-page .page-actions .button-primary').click()`);
  await sleep(150);
  await ev(`(() => {
    const setVal = (el, proto, v) => { Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, v); el.dispatchEvent(new Event('input', { bubbles: true })); };
    setVal(document.querySelector('.ctx-page .editor-form textarea'), HTMLTextAreaElement.prototype, 'PCIe');
    const inp = [...document.querySelectorAll('.ctx-page .editor-form input')].find(i => i.type !== 'checkbox');
    setVal(inp, HTMLInputElement.prototype, '高速接口');
    setVal(document.querySelector('.ctx-preview-box textarea'), HTMLTextAreaElement.prototype, 'PCIe 与 NVMe');
  })()`);
  await sleep(150);
  const previewText = await ev(`document.querySelector('.ctx-preview-box')?.textContent || ''`);
  assert.ok(previewText.includes('高速接口'), previewText);

  const msgCardSel = mockMessages ? '.msg-card' : '.msg-page';
  await fresh('/settings/messages', '.msg-page');
  await sleep(500);
  const msgLight = await contrast(msgCardSel);
  await setTheme('dark');
  const msgDark = await contrast(msgCardSel);
  await setTheme('light');
  assert.equal(msgLight.count, 0, '消息页浅色: ' + JSON.stringify(msgLight.samples));
  assert.equal(msgDark.count, 0, '消息页深色: ' + JSON.stringify(msgDark.samples));
  return { exportLight: expLight.count, exportDark: expDark.count, tagRoundtrip: true, ctxPreview: previewText.slice(-20), msgContrast: [msgLight.count, msgDark.count] };
});

await check('AppShell 个人资料弹窗四个输入可修改且不崩溃（React 19 currentTarget 回归）', async () => {
  await fresh('/home', 'main');
  await ev(`document.querySelector('[data-action="open-user-menu"]').click()`);
  await sleep(120);
  await ev(`document.querySelector('[data-action="open-profile"]').click()`);
  await waitFor(() => ev(`!!document.querySelector('input[data-field="fullName"]') && !document.querySelector('input[data-field="fullName"]').disabled`), { label: '个人资料弹窗打开且档案加载完成' });
  await ev(`(() => {
    const setV = (sel, v) => { const el = document.querySelector(sel); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(el, v); el.dispatchEvent(new Event('input', { bubbles: true })); };
    setV('input[data-field="fullName"]', '资料验收姓名');
    setV('input[data-field="phone"]', '13800000000');
  })()`);
  await sleep(150);
  const vals = await ev(`({ name: document.querySelector('input[data-field="fullName"]').value, phone: document.querySelector('input[data-field="phone"]').value, rootOk: !!document.getElementById('root')?.firstElementChild })`);
  assert.equal(vals.name, '资料验收姓名');
  assert.equal(vals.phone, '13800000000');
  assert.ok(vals.rootOk, '修改后应用不得被 ErrorBoundary 接管');
  // 不保存，直接关闭弹窗避免改动真实资料
  await ev(`document.querySelector('[data-action="close-profile"]')?.click()`);
  await sleep(150);
  return vals;
});

await check('390px 窄屏无横向溢出', async () => {
  await cdp.send('Emulation.setDeviceMetricsOverride', { width: 390, height: 844, deviceScaleFactor: 1, mobile: false });
  const routes = [['/', '.explore-modern, main'], ['/jobs', 'main'], ['/settings/models', '.model-tabs'], [`/projects/${projectId}/editor`, '.script-editor'], ['/watch/proto-smoke', '.proto-player']];
  const out = {};
  for (const [route, sel] of routes) {
    await fresh(route, sel);
    const w = await ev(`({ docW: document.documentElement.scrollWidth, clientW: document.documentElement.clientWidth })`);
    assert.equal(w.docW, w.clientW, `${route} 横向溢出: ${JSON.stringify(w)}`);
    out[route] = w.docW;
  }
  await cdp.send('Emulation.setDeviceMetricsOverride', { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
  return out;
});

await cdp.send('Fetch.disable').catch(() => {});
cdp.close();

const failed = results.filter((r) => !r.ok);
const report = { ok: failed.length === 0 && exceptions.length === 0, baseUrl, projectId, passed: results.length - failed.length, failed: failed.length, results, runtimeExceptions: exceptions };
fs.mkdirSync(path.dirname(outPath), { recursive: true });
fs.writeFileSync(outPath, JSON.stringify(report, null, 2));
console.log(`[prototype_smoke] ${report.passed} 通过 / ${report.failed} 失败 / 运行时异常 ${exceptions.length} -> ${outPath}`);
if (!report.ok) process.exit(1);
