// 模型服务「三态」判定（B4-M2 / A23）。
//
// 事实约束（逐文件核实，勿凭记忆修改）：
// - `model_gateways` 表只有配置字段，**没有** tested_at / status 列（migrations/0023_model_gateways.sql），
//   因此「检测通过 / 当前不可用」只能来自**本次会话内**的 `POST /api/model-gateways/{name}/test` 结果，
//   刷新页面即回到「未检测」。未检测 ≠ 不可用，UI 必须显式标注。
// - worker 侧真实 TTS 供应商由环境变量 `PPTS_TTS_PROVIDER`（fake | siliconflow）决定
//   （cmd/ppts/worker.go），**不经任何 HTTP/RPC 端点暴露**。控制台无法直接得知，
//   故不渲染 `fake` 这类内部枚举（见 docs/PPT讲解平台-控制台UI设计评审.md:53、:57），
//   只用可验证的等价信号：「本租户是否接入了可用（启用 + 有密钥）的网关」。
import type { GatewayTestResult, ModelGateway } from './api';

/** 单个网关的健康态（6 态：3 态主判定 + 无密钥/密钥不可读/已禁用细分）。 */
export type GatewayHealth = 'disabled' | 'noKey' | 'unreadable' | 'untested' | 'ok' | 'unavailable';

/** 取网关在列表中的唯一键（与后端 PUT/DELETE 的 (kind,name) 主键一致）。 */
export function gatewayKey(gw: Pick<ModelGateway, 'kind' | 'name'>): string {
  return `${gw.kind}:${gw.name}`;
}

/**
 * 本地回环 HTTP 网关可以免 API Key：Qwen3-TTS / liteaig 这类本机语音模型不校验凭据。
 * 只认 http + 127/8、localhost、::1，远程地址缺 key 仍必须报「未配置」，
 * 否则配置页会把一次必然 401 的请求显示成「已就绪」。
 */
export function isLoopbackBaseURL(baseUrl: string): boolean {
  try {
    const u = new URL(String(baseUrl ?? '').trim());
    if (u.protocol !== 'http:') return false;
    const host = u.hostname.toLowerCase();
    return host === 'localhost' || host === '[::1]' || host === '::1' || /^127\.\d+\.\d+\.\d+$/.test(host);
  } catch {
    return false;
  }
}

/**
 * 归一 TTS 网关的协议标识：空值按 openai_compatible；旧行
 * provider=openai_compatible 且地址是硅基流动官方域名视为 siliconflow。
 * 与后端 gateway.EffectiveProvider 保持一致。
 */
export function effectiveGatewayProvider(gw: { provider?: string; baseUrl?: string }): string {
  const provider = String(gw.provider ?? '').trim().toLowerCase() || 'openai_compatible';
  if (provider === 'openai_compatible') {
    try {
      const host = new URL(String(gw.baseUrl ?? '').trim()).hostname.toLowerCase();
      if (host === 'api.siliconflow.cn' || host.endsWith('.siliconflow.cn')) return 'siliconflow';
    } catch {
      // 非法 URL 按原 provider 处理，由后端校验拒绝。
    }
  }
  return provider;
}

/**
 * 该 TTS 网关是否支持声音克隆。
 * 优先采用后端协议注册表下发的 capabilities（voice_clone.remote / voice_clone.reference），
 * 旧后端缺省时回退到 provider 归一规则：硅基流动（远端自定义音色）或自建 CosyVoice（零样本）。
 */
export function gatewaySupportsVoiceClone(gw: { kind?: string; provider?: string; baseUrl?: string; capabilities?: string[] }): boolean {
  if (gw.kind !== 'tts') return false;
  if (Array.isArray(gw.capabilities) && gw.capabilities.length > 0) {
    return gw.capabilities.includes('voice_clone.remote') || gw.capabilities.includes('voice_clone.reference');
  }
  const provider = effectiveGatewayProvider(gw);
  return provider === 'siliconflow' || provider === 'cosyvoice';
}

/** 统一取展示用协议标识：后端已下发 protocol 时直接使用，否则按类别归一。 */
export function effectiveGatewayProtocol(gw: { kind?: string; provider?: string; baseUrl?: string; protocol?: string }): string {
  if (gw.protocol) return gw.protocol;
  if (gw.kind === 'tts' || gw.kind === 'asr') return effectiveGatewayProvider(gw);
  return 'openai_compatible';
}

/** 该网关是否具备可用凭据：显式 key、本机免鉴权服务，或 custom_http 自定义接口（模板可免鉴权）。 */
export function hasUsableCredential(gw: ModelGateway): boolean {
  return gw.hasKey || isLoopbackBaseURL(gw.baseUrl) || gw.protocol === 'custom_http' || gw.provider === 'custom_http';
}

/**
 * 计算单个网关的健康态。优先级：已禁用 → 密钥不可读 → 无密钥 → 未检测 → 检测通过 / 当前不可用。
 * 「密钥不可读」是服务端密钥与密文不匹配，用户重填 API Key 才能修（或管理员恢复原密钥），
 * 必须与「未配置 key」分开显示，否则会把人引向错误的操作。
 * 本机回环服务免 key 是合法配置，不进 noKey 分支，改由真实探活结果判定。
 */
export function gatewayHealth(gw: ModelGateway, result?: GatewayTestResult): GatewayHealth {
  if (!gw.enabled) return 'disabled';
  if (gw.keyUnreadable) return 'unreadable';
  if (!hasUsableCredential(gw)) return 'noKey';
  if (!result) return 'untested';
  return result.ok ? 'ok' : 'unavailable';
}

/** 语音合成（或 LLM）服务的总体状态，用于页面顶部的可用性提示条。 */
export type ServiceState = 'unconfigured' | 'unreadable' | 'unavailable' | 'untested' | 'ready';

/**
 * 是否为平台共享行。
 *
 * 平台行对租户是「直接用、不能改」：运行时 Resolve 在租户没有默认行时会回落到平台默认，
 * 但管理面写入路径只认本租户 (kind,name)，在租户作用域改平台行会 404。界面必须把这条
 * 边界显式画出来，否则用户会对着一个删不掉的条目反复点删除。
 *
 * 缺省（旧后端/单条响应）按本租户处理：宁可让用户看到可编辑按钮后被后端拒绝，
 * 也好过把可编辑的配置误标成只读、让人以为改不了。
 */
export function isPlatformShared(gw: { source?: string }): boolean {
  return gw.source === 'platform';
}

/**
 * 是否「本租户没有自己的可用配置，全靠平台共享」。
 *
 * 横幅要用专用文案说明「无需重复接入」。注意平台共享行现在**可以测试连接**：
 * 后端 `POST /{name}/test?source=platform` 允许租户作用域验证列表里可见的平台行，
 * 只是不允许修改。所以文案不能再暗示「连通性只能由平台侧检测」。
 */
export function inheritedOnly(gateways: ModelGateway[], kind: 'tts' | 'llm'): boolean {
  const usable = gateways.filter((gw) => gw.kind === kind && gw.enabled && hasUsableCredential(gw) && !gw.keyUnreadable);
  return usable.length > 0 && usable.every(isPlatformShared);
}

/**
 * 汇总某类型（tts/llm）服务的总体状态：
 * - `unconfigured`：本租户没有任何「启用 + 有密钥」的该类型网关（A23「未配置/模拟服务」的主场景）。
 * - `unreadable`：只有密文解不开的网关（跨实例搬迁 / 轮换密钥），需管理员恢复密钥或重填凭据。
 * - `unavailable`：有可用配置，但会话内检测结果全部为失败（最近一次检测判定不可用）。
 * - `untested`：有可用配置，但本次会话尚未检测过（未检测 ≠ 不可用）。
 * - `ready`：至少一个网关会话内检测通过。
 */
export function serviceState(
  gateways: ModelGateway[],
  kind: 'tts' | 'llm',
  results: Record<string, GatewayTestResult>
): ServiceState {
  const usable = gateways.filter((gw) => gw.kind === kind && gw.enabled && hasUsableCredential(gw) && !gw.keyUnreadable);
  if (usable.length === 0) {
    const unreadable = gateways.some((gw) => gw.kind === kind && gw.enabled && gw.keyUnreadable);
    return unreadable ? 'unreadable' : 'unconfigured';
  }
  let sawOk = false;
  let sawUntested = false;
  for (const gw of usable) {
    const result = results[gatewayKey(gw)];
    if (!result) sawUntested = true;
    else if (result.ok) sawOk = true;
  }
  if (sawOk) return 'ready';
  if (sawUntested) return 'untested';
  return 'unavailable';
}

/** 健康态 → i18n 键后缀（`gateway.health<X>`）。 */
export const healthKeySuffix: Record<GatewayHealth, string> = {
  disabled: 'Disabled',
  noKey: 'NoKey',
  unreadable: 'Unreadable',
  untested: 'Untested',
  ok: 'Ok',
  unavailable: 'Unavailable'
};

/** 总体服务态 → i18n 键后缀（`gateway.service<X>`）。 */
export const serviceKeySuffix: Record<ServiceState, string> = {
  unconfigured: 'Unconfigured',
  unreadable: 'Unreadable',
  unavailable: 'Unavailable',
  untested: 'Untested',
  ready: 'Ready'
};
