#!/usr/bin/env node
/**
 * gateway-share-check —— 「平台共享的模型服务」在租户侧是否看得见、且不可误改。
 *
 * 修复前的真实行为：运行时 Resolve/ResolveModel 在租户没有默认行时会回落到平台默认行，
 * 但管理面列表只查本租户，于是平台正在给这个租户供 TTS，界面却显示「本租户尚未接入
 * 可用的语音合成供应商」——用户被明确告知"没配"，实际上是配了的。
 *
 * 这里守两件事：
 *   - 来源判定：source=platform 才是只读；缺字段（旧后端/单条响应）必须按租户处理，
 *     否则升级瞬间所有人的配置都变成"改不了"。
 *   - 状态判定：平台行必须计入服务可用性，不能再报 unconfigured。
 * 另外做源码级接线断言：函数存在但列表没用它，等于没修。
 */
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const m = await import('./src/gatewayState.ts');

const tts = (over = {}) => ({
  tenantId: '00000000-0000-0000-0000-000000000000',
  name: 'plat-tts',
  kind: 'tts',
  provider: 'openai_compatible',
  baseUrl: 'https://platform.example.com',
  model: 'cosyvoice',
  visionModel: '',
  voice: '',
  sampleRate: 0,
  isDefault: true,
  enabled: true,
  version: 1,
  hasKey: true,
  keyMasked: 'sk-****123',
  createdAt: 0,
  updatedAt: 0,
  ...over
});

test('source=platform 才是只读', () => {
  assert.equal(m.isPlatformShared({ source: 'platform' }), true);
  assert.equal(m.isPlatformShared({ source: 'tenant' }), false);
});

test('缺 source 时按本租户处理（旧后端不能被误判成只读）', () => {
  assert.equal(m.isPlatformShared({}), false);
  assert.equal(m.isPlatformShared(tts()), false);
});

test('只有平台共享配置时，不能报「未配置」', () => {
  // 这是修复前最直接的误导：运行时明明在用平台 TTS，横幅却说本租户没接入。
  assert.equal(m.serviceState([tts({ source: 'platform' })], 'tts', {}), 'untested');
});

test('平台行参与可用性汇总：检测通过即 ready', () => {
  const gw = tts({ source: 'platform' });
  assert.equal(m.serviceState([gw], 'tts', { [m.gatewayKey(gw)]: { ok: true, latencyMs: 12 } }), 'ready');
});

test('平台行被禁用或没有密钥时仍然算未配置', () => {
  assert.equal(m.serviceState([tts({ source: 'platform', enabled: false })], 'tts', {}), 'unconfigured');
  assert.equal(m.serviceState([tts({ source: 'platform', hasKey: false })], 'tts', {}), 'unconfigured');
});

test('真的一条都没有时仍是 unconfigured', () => {
  assert.equal(m.serviceState([], 'tts', {}), 'unconfigured');
});

test('列表真的用了来源判定，且平台行不渲染编辑/删除入口，但保留测试连接', () => {
  const src = readFileSync(new URL('./src/components/ModelGatewayManager.tsx', import.meta.url), 'utf8')
    + '\n' + readFileSync(new URL('./src/components/modelGateway/GatewayCard.tsx', import.meta.url), 'utf8')
    + '\n' + readFileSync(new URL('./src/components/modelGateway/CustomHttpFields.tsx', import.meta.url), 'utf8');
  assert.match(src, /isPlatformShared\(gw\)/, '列表项必须判定来源');
  assert.match(src, /shared \? \(/, '平台行必须走只读分支');
  assert.match(src, /t\('gateway\.platformReadOnly'\)/, '平台行必须给出只读原因');
  // 三个写入口都在 false 分支（可编辑行）里，平台行只走 `shared ? (...)` 的只读分支。
  const start = src.indexOf('{shared ? (');
  const elseAt = src.indexOf(') : (', start);
  assert.ok(start > 0 && elseAt > start, '找不到平台行的只读分支');
  const sharedBranch = src.slice(start, elseAt);
  for (const marker of ['startEdit(gw)', 'remove(gw)', 'setDefaultGateway(identity']) {
    assert.ok(!sharedBranch.includes(marker), `只读分支里不应出现写入口：${marker}`);
  }
  // 只读 ≠ 不可验证：平台共享行必须能点「测试连接」，否则租户只能盲信平台配置。
  assert.match(sharedBranch, /runTest\(gw\)/, '平台行必须有测试连接入口');
  assert.match(src, /isPlatformShared\(gw\) \? 'platform' : undefined/, '测试平台行必须带 source=platform');
});

test('密钥不可读不能被误报成未配置密钥', () => {
  const gw = tts({ keyUnreadable: true });
  assert.equal(m.gatewayHealth(gw), 'unreadable');
  assert.equal(m.serviceState([gw], 'tts', {}), 'unreadable');
  assert.equal(m.inheritedOnly([gw], 'tts'), false);
  // 真的没配 key 仍是 unconfigured，两者不能混。
  assert.equal(m.gatewayHealth(tts({ hasKey: false })), 'noKey');
  assert.equal(m.serviceState([tts({ hasKey: false })], 'tts', {}), 'unconfigured');
});

test('全靠平台共享时仍可自行测试连接', () => {
  assert.equal(m.inheritedOnly([tts({ source: 'platform' })], 'tts'), true);
});

test('本租户也有可用配置时不算「全靠共享」', () => {
  assert.equal(m.inheritedOnly([tts({ source: 'platform' }), tts({ source: 'tenant', name: 'own' })], 'tts'), false);
  assert.equal(m.inheritedOnly([tts({ source: 'tenant' })], 'tts'), false);
  assert.equal(m.inheritedOnly([], 'tts'), false);
});

test('横幅真的按「全靠共享」切换文案', () => {
  const src = readFileSync(new URL('./src/components/ModelGatewayManager.tsx', import.meta.url), 'utf8')
    + '\n' + readFileSync(new URL('./src/components/modelGateway/GatewayCard.tsx', import.meta.url), 'utf8')
    + '\n' + readFileSync(new URL('./src/components/modelGateway/CustomHttpFields.tsx', import.meta.url), 'utf8');
  assert.match(src, /inheritedOnly\(gateways, 'tts'\)/, '横幅必须区分「全靠共享」');
  assert.match(src, /t\('gateway\.serviceInherited'\)/, '全靠共享时要用专用文案');
});

// 本地语音模型（Qwen3-TTS）不校验 API Key：管理面不能因为 hasKey=false
// 就把「已可用」的本机服务标成「未配置 key / 服务未接入」。
test('本机回环 HTTP 网关免 key 仍按真实探活判定', () => {
  for (const url of ['http://127.0.0.1:8000', 'http://localhost:18080/v1', 'http://127.0.0.2:8000']) {
    assert.equal(m.isLoopbackBaseURL(url), true, `${url} 应判为本机`);
  }
  for (const url of ['https://127.0.0.1:8000', 'https://api.siliconflow.cn', 'http://192.168.1.5:8000', '', 'not a url']) {
    assert.equal(m.isLoopbackBaseURL(url), false, `${url} 不应判为本机`);
  }
  const local = tts({ hasKey: false, keyMasked: '', baseUrl: 'http://127.0.0.1:8000' });
  assert.equal(m.hasUsableCredential(local), true);
  assert.equal(m.gatewayHealth(local), 'untested');
  assert.equal(m.gatewayHealth(local, { ok: true, latencyMs: 12 }), 'ok');
  assert.equal(m.gatewayHealth(local, { ok: false, latencyMs: 12 }), 'unavailable');
  assert.equal(m.serviceState([local], 'tts', {}), 'untested');
  assert.equal(m.serviceState([local], 'tts', { 'tts:plat-tts': { ok: true, latencyMs: 12 } }), 'ready');
  assert.equal(m.inheritedOnly([tts({ source: 'platform', hasKey: false, keyMasked: '', baseUrl: 'http://127.0.0.1:8000' })], 'tts'), true);
  // 远程无 key 仍是「未配置」，不能被放宽成免鉴权。
  assert.equal(m.gatewayHealth(tts({ hasKey: false })), 'noKey');
  assert.equal(m.serviceState([tts({ hasKey: false })], 'tts', {}), 'unconfigured');
});

test('管理面真的区分「本机免鉴权」与「未配置 key」', () => {
  const src = readFileSync(new URL('./src/components/ModelGatewayManager.tsx', import.meta.url), 'utf8')
    + '\n' + readFileSync(new URL('./src/components/modelGateway/GatewayCard.tsx', import.meta.url), 'utf8')
    + '\n' + readFileSync(new URL('./src/components/modelGateway/CustomHttpFields.tsx', import.meta.url), 'utf8');
  assert.match(src, /isLoopbackBaseURL\(gw\.baseUrl\) \? t\('gateway\.localNoAuth'\)/, '空 key 的本机行要显示免鉴权文案');
  assert.match(src, /hasUsableCredential\(gw\)/, '未检测提示要覆盖免鉴权网关');
});

// 协议归一与能力判定：与后端 EffectiveProtocol 对齐（TTS 非 CosyVoice 统一 custom_http，ASR 统一 custom_http）。
test('TTS 协议归一与声音克隆能力判定', () => {
  assert.equal(m.effectiveGatewayProtocol({ kind: 'tts', provider: '' }), 'custom_http');
  assert.equal(m.effectiveGatewayProtocol({ kind: 'tts', provider: 'openai_compatible' }), 'custom_http');
  assert.equal(m.effectiveGatewayProtocol({ kind: 'tts', provider: 'siliconflow' }), 'custom_http');
  assert.equal(m.effectiveGatewayProtocol({ kind: 'tts', provider: 'cosyvoice', baseUrl: 'http://127.0.0.1:50000' }), 'cosyvoice');
  assert.equal(m.effectiveGatewayProtocol({ kind: 'asr', provider: 'siliconflow' }), 'custom_http');
  assert.equal(m.effectiveGatewayProtocol({ kind: 'llm', provider: 'siliconflow' }), 'openai_compatible');

  assert.equal(m.gatewaySupportsVoiceClone(tts({ kind: 'tts', provider: 'cosyvoice' })), true);
  assert.equal(m.gatewaySupportsVoiceClone(tts({ kind: 'tts', provider: 'custom_http' })), false);
  assert.equal(
    m.gatewaySupportsVoiceClone(tts({ kind: 'tts', provider: 'custom_http', capabilities: ['tts.synthesize', 'voice_clone.remote'] })),
    true
  );
  assert.equal(m.gatewaySupportsVoiceClone(tts({ kind: 'llm', provider: 'cosyvoice' })), false);
});

test('协议能力由后端目录下发，能力标签优先于本地旧规则', () => {
  assert.equal(
    m.gatewaySupportsVoiceClone({ kind: 'tts', provider: 'openai_compatible', capabilities: ['tts.synthesize', 'voice_clone.remote'] }),
    true,
    '后端起声音克隆能力时，即使协议名是 openai_compatible 也应判为支持'
  );
  assert.equal(
    m.gatewaySupportsVoiceClone({ kind: 'tts', provider: 'siliconflow', capabilities: ['tts.synthesize'] }),
    false,
    '后端目录明确没有克隆能力时不能回退旧 provider 规则'
  );
  assert.equal(m.gatewaySupportsVoiceClone({ kind: 'asr', provider: 'siliconflow', capabilities: ['asr.transcribe'] }), false);
  assert.equal(m.effectiveGatewayProtocol({ kind: 'tts', protocol: 'cosyvoice', provider: 'openai_compatible' }), 'cosyvoice');
  assert.equal(m.effectiveGatewayProtocol({ kind: 'asr', provider: 'siliconflow', baseUrl: 'https://api.siliconflow.cn' }), 'custom_http');
  assert.equal(m.effectiveGatewayProtocol({ kind: 'llm', provider: 'siliconflow' }), 'openai_compatible');
});

test('模型服务页提供克隆协议下拉、能力标签与联动词案接线', () => {
  const src = readFileSync(new URL('./src/components/ModelGatewayManager.tsx', import.meta.url), 'utf8')
    + '\n' + readFileSync(new URL('./src/components/modelGateway/GatewayCard.tsx', import.meta.url), 'utf8')
    + '\n' + readFileSync(new URL('./src/components/modelGateway/CustomHttpFields.tsx', import.meta.url), 'utf8');
  const protoSrc = readFileSync(new URL('./src/gatewayProtocols.ts', import.meta.url), 'utf8');
  const all = src + '\n' + protoSrc;
  assert.match(src, /listGatewayCatalog\(identity\)/, '协议目录必须从管理面接口加载');
  assert.match(src, /protocolsFor\(form\.kind\)/, '协议下拉必须按类别读取下发的协议目录');
  assert.match(src, /gateway\.kindAsrFull/, '类型下拉必须包含 ASR 语音识别');
  assert.match(all, /gateway\.providerCosyVoice/, 'TTS Provider 必须提供自建 CosyVoice 选项');
  assert.match(src, /gatewaySupportsVoiceClone\(gw\)/, '列表必须显式展示克隆能力');
  assert.match(src, /gateway\.cloneSupported/, '克隆能力标签必须本地化');
  assert.match(src, /protocolHintOf\(form\.kind, form\.provider\)/, '切换协议后必须显示能力说明');
  assert.match(src, /const desc = protocols\.find\(\(p\) => p\.kind === kind && p\.id === id\)/, '协议说明必须来自下发的协议目录');
  assert.match(src, /desc\?\.hintKey \? t\(desc\.hintKey\)/, '协议说明文案必须读取目录下发的 hintKey');
  assert.match(src, /gateway\.transcribeSupported/, 'ASR 网关必须显示转写能力标签');
  assert.match(all, /gateway\.providerCustomHttp/, 'TTS 必须提供自定义 HTTP（请求模板）协议入口');
  assert.match(all, /gateway\.protocolAsrCustomHttp/, 'ASR 必须提供自定义 HTTP 转写协议入口');
  assert.match(src, /gateway\.customTemplateLabel/, '自定义 HTTP 表单必须提供请求模板字段');
  assert.match(src, /gateway\.customResponseTypeLabel/, '自定义 HTTP 表单必须提供响应提取方式');
  assert.match(src, /gateway\.customClonePathLabel/, '自定义 HTTP 表单必须提供远端克隆路径字段');
  assert.match(src, /gateway\.customCloneTemplateLabel/, '自定义 HTTP 表单必须提供克隆表单模板字段');
  assert.match(src, /gateway\.customCloneResponsePathLabel/, '自定义 HTTP 表单必须提供克隆响应字段路径');
  assert.match(src, /isCustomHttp/, '自定义 HTTP 高级字段必须按选定协议条件渲染');
  assert.match(src, /form\.provider === 'custom_http' \? form\.options : undefined/, '提交时必须只在 custom_http 协议下携带 options');
  assert.equal(
    m.hasUsableCredential({ ...tts({ provider: 'custom_http', protocol: 'custom_http', hasKey: false }) }),
    true,
    'custom_http 允许免鉴权接口，不能误报未配置密钥'
  );
});
