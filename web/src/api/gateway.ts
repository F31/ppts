// 模型网关（LLM/TTS/ASR 上游配置，admin only）
//
// 协议、默认模板与能力清单由后端目录接口下发（GET /api/model-gateways/catalog），
// 前端不再硬编码「哪些 provider 支持什么能力」。

import { requestJSON, requestRaw } from '../core';
import type { ClientIdentity } from './identity';
import { identityHeaders } from './identity';

export type GatewayKind = 'tts' | 'llm' | 'asr';

/** custom_http 自定义协议的请求/响应映射（与后端 customhttp.Config 对应）。 */
export type GatewayOptions = {
  path?: string;
  method?: string;
  authHeader?: string;
  authPrefix?: string;
  headers?: Record<string, string>;
  requestFormat?: string;
  requestTemplate?: string;
  fileField?: string;
  responseType?: string;
  responsePath?: string;
  timeoutSeconds?: number;
  // 远端音色克隆上传配置（TTS 配置 clonePath 后支持克隆）
  clonePath?: string;
  cloneMethod?: string;
  cloneRequestTemplate?: string;
  cloneFileField?: string;
  cloneResponsePath?: string;
};

export type ModelGateway = {
  tenantId: string;
  name: string;
  kind: GatewayKind;
  provider: string;
  baseUrl: string;
  model: string;
  visionModel: string;
  voice: string;
  sampleRate: number;
  isDefault: boolean;
  enabled: boolean;
  version: number;
  hasKey: boolean;
  keyMasked: string;
  // 后端确实存了密文但当前 AES 密钥解不开；与「未配置 key」是两回事，不能引导用户重填。
  keyUnreadable?: boolean;
  createdAt: number;
  updatedAt: number;
  // source 由管理面列表下发：tenant = 本租户自己的配置；platform = 平台共享（只读）。
  // 旧后端/单条响应可能不带该字段，按 tenant 处理（可编辑）。
  source?: 'tenant' | 'platform';
  /** 归一后的协议标识（后端按协议注册表计算；旧后端可能缺省）。 */
  protocol?: string;
  /** 该网关实际具备的能力清单（如 tts.synthesize / voice_clone.remote / asr.transcribe）。 */
  capabilities?: string[];
  /** 协议级非机密配置（custom_http 的请求模板/响应字段提取等）。 */
  options?: GatewayOptions;
};

export type GatewayProtocol = {
  id: string;
  kind: GatewayKind;
  labelKey: string;
  hintKey?: string;
  capabilities: string[];
  defaults: { baseUrl: string; model: string; voice: string; options?: GatewayOptions };
};

export type GatewayTestResult = { ok: boolean; latencyMs: number; error?: string; probeCode?: string };

export function gatewayPath(identity: ClientIdentity, method: string, path: string, body?: unknown, timeoutMs?: number): Promise<unknown> {
  return requestJSON<unknown>({
    method,
    url: path,
    headers: { 'Content-Type': 'application/json', ...identityHeaders(identity) },
    body,
    label: `${method} ${path}`,
    timeoutMs
  });
}

export type GatewayScope = 'tenant' | 'platform';

export async function listGatewayCatalog(identity: ClientIdentity): Promise<GatewayProtocol[]> {
  const data = (await gatewayPath(identity, 'GET', '/api/model-gateways/catalog')) as { protocols?: GatewayProtocol[] };
  return data.protocols ?? [];
}

export type EffectiveGatewayDefault = { name: string; source: 'tenant' | 'platform' };

export async function listGatewaysDetailed(
  identity: ClientIdentity,
  kind?: GatewayKind,
  scope: GatewayScope = 'tenant'
): Promise<{ gateways: ModelGateway[]; effectiveDefaults: Record<string, EffectiveGatewayDefault | null> }> {
  const suffix = `?scope=${scope}${kind ? `&kind=${kind}` : ''}`;
  const data = (await gatewayPath(identity, 'GET', `/api/model-gateways${suffix}`)) as {
    gateways?: ModelGateway[];
    effectiveDefaults?: Record<string, EffectiveGatewayDefault | null>;
  };
  return { gateways: data.gateways ?? [], effectiveDefaults: data.effectiveDefaults ?? {} };
}

export async function listGateways(identity: ClientIdentity, kind?: GatewayKind, scope: GatewayScope = 'tenant'): Promise<ModelGateway[]> {
  return (await listGatewaysDetailed(identity, kind, scope)).gateways;
}

export type GatewayDeleteResult = {
  replacementDefault?: string;
  fallbackToPlatform: boolean;
};

export async function createGateway(
  identity: ClientIdentity,
  input: { kind: GatewayKind; name: string; baseUrl: string; apiKey: string; model: string; provider?: string; visionModel?: string; voice?: string; sampleRate?: number; options?: GatewayOptions; isDefault?: boolean; enabled?: boolean },
  scope: GatewayScope = 'tenant'
): Promise<ModelGateway> {
  const data = (await gatewayPath(identity, 'POST', `/api/model-gateways?scope=${scope}`, input)) as { gateway?: ModelGateway };
  return data.gateway!;
}

export async function updateGateway(
  identity: ClientIdentity,
  name: string,
  input: { kind: GatewayKind; originalKind?: GatewayKind; version: number; baseUrl?: string; apiKey?: string; model?: string; provider?: string; visionModel?: string; voice?: string; sampleRate?: number; options?: GatewayOptions; isDefault?: boolean; enabled?: boolean },
  scope: GatewayScope = 'tenant'
): Promise<ModelGateway> {
  const data = (await gatewayPath(identity, 'PUT', `/api/model-gateways/${encodeURIComponent(name)}?scope=${scope}`, input)) as { gateway?: ModelGateway };
  return data.gateway!;
}

export async function deleteGateway(identity: ClientIdentity, name: string, kind: GatewayKind, scope: GatewayScope = 'tenant'): Promise<GatewayDeleteResult> {
  const res = await requestRaw({
    method: 'DELETE',
    url: `/api/model-gateways/${encodeURIComponent(name)}?kind=${kind}&scope=${scope}`,
    headers: { ...identityHeaders(identity) },
    label: `DELETE ${name}`
  });
  const rawRepl = res.headers.get('x-ppts-replacement-default');
  return {
    replacementDefault: rawRepl ? decodeURIComponent(rawRepl) : undefined,
    fallbackToPlatform: res.headers.get('x-ppts-fallback-to-platform') === 'true'
  };
}

export async function setDefaultGateway(identity: ClientIdentity, name: string, kind: GatewayKind, scope: GatewayScope = 'tenant'): Promise<void> {
  await gatewayPath(identity, 'POST', `/api/model-gateways/${encodeURIComponent(name)}/set-default?kind=${kind}&scope=${scope}`);
}

// source=platform 让租户作用域能测试「列表里可见的平台共享行」：后端会校验该行确实
// 可见（平台有、且本租户没有同名行），再用平台租户解析凭据。只读 ≠ 不可验证；
// 不加该参数时保持原语义，只测本租户自己的行。
export async function testGateway(
  identity: ClientIdentity,
  name: string,
  kind: GatewayKind,
  scope: GatewayScope = 'tenant',
  source?: 'platform'
): Promise<GatewayTestResult> {
  const suffix = source ? `&source=${source}` : '';
  return (await gatewayPath(identity, 'POST', `/api/model-gateways/${encodeURIComponent(name)}/test?kind=${kind}&scope=${scope}${suffix}`, undefined, 65000)) as GatewayTestResult;
}
