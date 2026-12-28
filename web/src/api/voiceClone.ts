// 我的音色（声音克隆）API。
//
// 音色是用户级资产：CRUD 走 /api/voice-clones，创建用 multipart（样本音频 + 元数据），
// 试听返回一次性音频 Blob（生命周期由调用组件管理，API 层不创建 URL）。

import type { ClientIdentity } from './identity';
import { identityHeaders, languageHeader } from './identity';
import { getJSON, patchJSON, deleteJSON } from './http';
import { requestRaw, ConnectError } from '../core';

export type VoiceCloneStatus = 'ready' | 'generating' | 'failed';

export type VoiceClone = {
  id: string;
  tenantId: string;
  ownerUserId: string;
  name: string;
  note: string;
  model: string;
  refText: string;
  sampleKey: string;
  /** 供应商侧已注册的克隆音色 ID（如 SiliconFlow 的 speech:...）；本地 CosyVoice 为零样本模式时为空。 */
  remoteVoiceId?: string;
  /** 创建该音色时绑定的 TTS 网关与协议（历史数据为空，按默认网关解析）。 */
  gatewayName?: string;
  protocol?: string;
  status: VoiceCloneStatus;
  usageCount: number;
  createdAt: string;
  updatedAt: string;
};

export type VoiceCloneGateway = {
  name: string;
  protocol?: string;
  model?: string;
  /** remote=远端注册自定义音色；zero_shot=本地 CosyVoice 参考音频。 */
  mode?: string;
  isDefault?: boolean;
};

export type VoiceCloneCapability = {
  supported: boolean;
  provider?: string;
  /** remote=远端注册的自定义音色；zero_shot=本地 CosyVoice 参考音频。 */
  mode?: string;
  /** 当前可用且支持克隆的网关；向导据此显式选择，避免依赖默认网关。 */
  gateways?: VoiceCloneGateway[];
};

export type VoiceCloneList = {
  clones: VoiceClone[];
  quota: number;
  capability?: VoiceCloneCapability;
};

export async function listVoiceClones(identity: ClientIdentity): Promise<VoiceCloneList> {
  return getJSON<VoiceCloneList>(identity, '/api/voice-clones');
}

export type CreateVoiceCloneInput = {
  name: string;
  note?: string;
  refText: string;
  model?: string;
  /** 选定的 TTS 网关名；留空表示跟随默认语音合成网关。 */
  gateway?: string;
  sample: File;
};

// createVoiceClone 用 multipart 上传样本音频；File 的大小/类型校验由调用方在向导里先做。
export async function createVoiceClone(identity: ClientIdentity, input: CreateVoiceCloneInput): Promise<VoiceClone> {
  const form = new FormData();
  form.append('name', input.name);
  form.append('note', input.note ?? '');
  form.append('refText', input.refText);
  form.append('model', input.model ?? '');
  form.append('gateway', input.gateway ?? '');
  form.append('sample', input.sample, input.sample.name || 'sample.wav');
  const data = await requestJSONForm<{ clone: VoiceClone }>(identity, '/api/voice-clones', form);
  return data.clone;
}

export async function renameVoiceClone(
  identity: ClientIdentity,
  id: string,
  input: { name: string; note?: string }
): Promise<void> {
  await patchJSON<Record<string, never>>(identity, `/api/voice-clones/${encodeURIComponent(id)}`, {
    name: input.name,
    note: input.note ?? ''
  });
}

export async function deleteVoiceClone(identity: ClientIdentity, id: string): Promise<void> {
  await deleteJSON<Record<string, never>>(identity, `/api/voice-clones/${encodeURIComponent(id)}`);
}

// transcribeVoiceSample 用自动语音识别把样本音频转写成参考文本（不落库、不建音色）。
export async function transcribeVoiceSample(identity: ClientIdentity, sample: File): Promise<string> {
  const form = new FormData();
  form.append('sample', sample, sample.name || 'sample.wav');
  const data = await requestJSONForm<{ text: string }>(identity, '/api/voice-clones/transcribe', form, 20_000);
  return (data.text ?? '').trim();
}

export type VoiceClonePreviewResult = {
  blob: Blob;
  durationMs: number;
};

// previewVoiceClone 用克隆音色合成样音。返回 Blob，URL 由组件创建与释放。
export async function previewVoiceClone(
  identity: ClientIdentity,
  id: string,
  body: { text?: string; language?: string } = {}
): Promise<VoiceClonePreviewResult> {
  const response = await requestRaw({
    method: 'POST',
    url: `/api/voice-clones/${encodeURIComponent(id)}/preview`,
    headers: {
      ...identityHeaders(identity),
      ...languageHeader(identity),
      'Content-Type': 'application/json'
    },
    body: { text: body.text, language: body.language },
    label: 'POST voice-clone preview',
    // 零样本推理在 CPU 上可能十几秒，留足往返余量（后端 30s 预算）。
    timeoutMs: 45_000
  });
  const blob = await response.blob();
  if (blob.size === 0) {
    throw new ConnectError('tts_failed', 'voice clone preview returned empty audio');
  }
  const duration = Number(response.headers.get('X-PPTS-Audio-Duration-Ms') ?? '');
  return {
    blob,
    durationMs: Number.isFinite(duration) && duration > 0 ? duration : 0
  };
}

// requestJSONForm 以 multipart 提交并解析 JSON 响应；不设置 Content-Type（浏览器自动带 boundary）。
async function requestJSONForm<T>(identity: ClientIdentity, url: string, form: FormData, timeoutMs?: number): Promise<T> {
  const response = await requestRaw({
    method: 'POST',
    url,
    headers: { ...identityHeaders(identity), ...languageHeader(identity) },
    body: form,
    label: `POST ${url}`,
    timeoutMs
  });
  const text = await response.text();
  if (!text) return {} as T;
  return JSON.parse(text) as T;
}
