// 逐页动画规格的读写（tasks 3.1–3.3）。
//
// 后端是 REST（internal/api/animation.go），不是 ConnectRPC：
// 一页一份规格是资源式 CRUD，与 /api/context-rules 同形；业务 RPC 面仍走 Connect。
// 三个端点的语义差别很重要，别在这里抹平：
//   GET .../animation            200=有规格 / 404=从没配过（不是错误）
//   GET .../animation/anchors    总能回答"这一页有什么可以动"（与规格无关）
//   GET  .../animation/preview/capability   部署级能力探测（始终可用，不需要渲染服务）
//   POST .../animation/preview             编译这一页，返回浏览器播放的场景

import { ConnectError, requestRaw } from '../core';
import type { Annotation, FocusSpan, Motion, Shot } from '../../../shared/types.ts';
import type { AnimationAnchors, AnimationSavePayload, AnimationSpec } from '../animationState';
import { defaultSpecQuery } from '../animationPrefill';
import { getJSON, postJSON, putJSON } from './http';
import { identityHeaders, languageHeader, type ClientIdentity } from './identity';

export type AnimationScope = {
  projectId: string;
  slideId: string;
  /** 0/undefined = 当前源版本（后端按项目当前 revision 解析）。 */
  sourceRevisionNo?: number;
  language?: string;
};

function basePath(scope: AnimationScope): string {
  return `/api/projects/${encodeURIComponent(scope.projectId)}/slides/${encodeURIComponent(scope.slideId)}/animation`;
}

function queryOf(scope: AnimationScope, extra?: Record<string, string>): string {
  const params = new URLSearchParams();
  if (scope.sourceRevisionNo && scope.sourceRevisionNo > 0) params.set('sourceRevisionNo', String(scope.sourceRevisionNo));
  if (scope.language) params.set('language', scope.language);
  for (const [key, value] of Object.entries(extra ?? {})) params.set(key, value);
  const qs = params.toString();
  return qs ? `?${qs}` : '';
}

// getAnimationAnchors 取页级上下文：可挂元素（含文字）、分段序号、页时长、可选预设。
//
// 它与规格的读取分开，是因为"还没配置过动效的页"最需要它——把两件事塞进一个响应，
// 就得给 404 加语义。
export type StaleAnimationSlide = { slideId: string; missing: string[] };

export async function getStaleAnimationAnchors(
  identity: ClientIdentity,
  projectId: string,
  opts?: { sourceRevisionNo?: number; language?: string }
): Promise<{ slides: StaleAnimationSlide[] }> {
  const params = new URLSearchParams();
  if (opts?.sourceRevisionNo && opts.sourceRevisionNo > 0) params.set('sourceRevisionNo', String(opts.sourceRevisionNo));
  if (opts?.language) params.set('language', opts.language);
  const qs = params.toString();
  // 不把查询串拼进同一个模板字符串：api-contract-check 的路径扫描遇到嵌套反引号
  // 会截断成半条路径（归一后匹配不到后端路由）。先落路径字面量，再按需追加查询串。
  const route = `/api/projects/${encodeURIComponent(projectId)}/animation/stale-anchors`;
  return getJSON<{ slides: StaleAnimationSlide[] }>(identity, qs ? `${route}?${qs}` : route);
}

export async function getAnimationAnchors(identity: ClientIdentity, scope: AnimationScope): Promise<AnimationAnchors> {
  return getJSON<AnimationAnchors>(identity, `${basePath(scope)}/anchors${queryOf(scope)}`);
}

// getAnimationSpec 读取已保存的规格；这一页从没配过时返回 null。
//
// 不区分"404 因为没配"与"404 因为页不存在"：两者在面板上的下一步都是"先选一个预设"，
// 而真正的"页不存在"会在 anchors 端点先失败。
export async function getAnimationSpec(identity: ClientIdentity, scope: AnimationScope): Promise<AnimationSpec | null> {
  try {
    return await getJSON<AnimationSpec>(identity, `${basePath(scope)}${queryOf(scope)}`);
  } catch (err) {
    if (err instanceof ConnectError && (err.code === 'not_found' || err.code === 'http_404')) return null;
    throw err;
  }
}

// getDefaultAnimationSpec 让服务端按预设生成一份默认规格（未保存）。
//
// 生成放在服务端而不是前端：预设定义（catalog.json）是唯一来源，前端再实现一遍
// "标题用哪个动效、要点怎么隔段"就等于有了两个版本，改 catalog 时必然漏一处。
//
// prefill=true 时服务端还会跑一遍讲稿绑定预填（规则名 + 置信度写进每条 clip，
// 响应里多一个 prefill 说明）。两个开关都不带时，响应与引入预填之前逐字节相同。
export async function getDefaultAnimationSpec(
  identity: ClientIdentity,
  scope: AnimationScope,
  presetId: string,
  prefill = false
): Promise<AnimationSpec> {
  return getJSON<AnimationSpec>(identity, `${basePath(scope)}${queryOf(scope, defaultSpecQuery(presetId, prefill))}`);
}

/**
 * 预填的异步状态。四个取值各自对应界面要做的下一件事：
 *
 *   succeeded  有结果了，按 spec 渲染
 *   pending    先用响应里带的那份规则规格，继续轮询同一个 jobId
 *   stale      页面内容变了，这次结果对不上当前页面——重新发起一次
 *   failed / canceled  模型没成功，手里的规则规格就是最终结果
 */
export type AnimationPrefillStatus = 'succeeded' | 'pending' | 'stale' | 'failed' | 'canceled';

export type AnimationPrefillResponse = {
  status: AnimationPrefillStatus;
  jobId?: string;
  /** 失败/过期的原因（任务的错误码或 result_missing 等），仅用于提示，不参与判断。 */
  reason?: string;
  spec?: AnimationSpec;
};

/**
 * startAnimationPrefill 发起一次预填。
 *
 * 为什么是 POST 而不是继续用 `GET ?prefill=true`：只有 script 档会问模型，
 * 而那一步要十几秒。同步请求会让「打开编辑器」变成一个可能挂住的长请求，
 * 超时上限还得跟着调——而用户想要的只是「先给我一版」。
 *
 * 服务端的契约是：**总会返回一份可用的 spec**（规则算的）。pending 时这份 spec 是底稿，
 * 模型结果好了再由 getAnimationPrefillResult 换上去。所以这里拿到的 spec 永远可以直接渲染。
 */
export async function startAnimationPrefill(
  identity: ClientIdentity,
  scope: AnimationScope,
  presetId: string
): Promise<AnimationPrefillResponse> {
  const query = presetId ? { preset: presetId } : undefined;
  return postJSON<AnimationPrefillResponse>(identity, `${basePath(scope)}/prefill${queryOf(scope, query)}`, {});
}

/** getAnimationPrefillResult 按 jobId 取异步预填的结果（pending 时返回 status=pending）。 */
export async function getAnimationPrefillResult(
  identity: ClientIdentity,
  scope: AnimationScope,
  jobId: string
): Promise<AnimationPrefillResponse> {
  return getJSON<AnimationPrefillResponse>(identity, `${basePath(scope)}/prefill${queryOf(scope, { jobId })}`);
}

// AnimationConflictError 是 409 的语义化版本：本地草案已经过期。
//
// 带 latest 是因为"冲突了"本身不是可行动的信息——用户需要看到服务器那份是什么样，
// 才能决定是覆盖还是采用。
export class AnimationConflictError extends Error {
  readonly latest: AnimationSpec | null;

  constructor(latest: AnimationSpec | null) {
    super('animation: spec conflict');
    this.name = 'AnimationConflictError';
    this.latest = latest;
  }
}

// saveAnimationSpec 保存草案。expectedRevision 就是草案里的 revision（乐观并发）。
export async function saveAnimationSpec(
  identity: ClientIdentity,
  scope: AnimationScope,
  payload: AnimationSavePayload
): Promise<AnimationSpec> {
  try {
    return await putJSON<AnimationSpec>(identity, `${basePath(scope)}${queryOf(scope)}`, payload as unknown as Record<string, unknown>);
  } catch (err) {
    if (err instanceof ConnectError && err.code === 'conflict') {
      // 409 的响应体里有 latest，但 requestRaw 对非 2xx 直接抛错，读不到 body。
      // 与其为了一个罕见路径另开一条请求通道，不如拉一次最新版——多一次 GET，
      // 换的是"冲突提示里一定能看到服务器那份"。
      let latest: AnimationSpec | null = null;
      try {
        latest = await getAnimationSpec(identity, scope);
      } catch {
        latest = null;
      }
      throw new AnimationConflictError(latest);
    }
    throw err;
  }
}

// AnimationPreviewCapability 回答「这个部署有没有开单页预览」。
//
// 预览在浏览器里播放，不依赖渲染服务是否此刻可达。configured 为 false 时
// reason 说明总闸为什么关着（目前是 animation_disabled）。
export type AnimationPreviewCapability = {
  configured: boolean;
  /** ok / animation_disabled / renderer_not_configured / assets_not_configured / ... */
  reason: string;
  budgetMs: number;
  message?: string;
};

export async function getAnimationPreviewCapability(
  identity: ClientIdentity,
  scope: AnimationScope
): Promise<AnimationPreviewCapability> {
  return getJSON<AnimationPreviewCapability>(identity, `${basePath(scope)}/preview/capability${queryOf(scope)}`);
}

// previewAnimation 编译这一页，返回浏览器可直接播放的场景。
//
// 场景与 HTML 成片的一页同构（底板、图层位图、焦点、镜头），播放器复用同一份求值。
// 不返回视频：单页 MP4 要占渲染槽，讲稿一长就超 60 秒预算。
export type AnimationPreviewLayer = {
  elementId?: string;
  kind?: string;
  box: { x: number; y: number; w: number; h: number };
  image: string;
  origin?: string;
  clips?: Motion[];
};

export type AnimationPreviewScene = {
  fps: number;
  width: number;
  height: number;
  durationMs: number;
  /** 舞台底图。plate 为 true 时这是挖掉元素本体的底板。 */
  image: string;
  plate: boolean;
  layers: AnimationPreviewLayer[];
  focus: FocusSpan[];
  annotations?: Annotation[];
  overlays?: import('../../../shared/types').Overlay[];
  lookCrop?: boolean;
  lookCropPadPx?: number;
  clearRects?: { x: number; y: number; w: number; h: number }[];
  shots: Shot[];
  layerCount: number;
  focusCount: number;
  focusSkipped: number;
  focusSkipReason?: string;
  entranceSkipped?: boolean;
};

export type AnimationPreview = {
  scene: AnimationPreviewScene;
  /** 实际带上位图的元素图层数。0 表示这一页没有可播放的元素动效。 */
  layers: number;
  /** 这次预览里生效的焦点条数：0 表示这一段没写焦点，或这一页没配焦点。 */
  focus: number;
  /** 写了焦点但没能显示的条数（目标找不到、画布比例不支持）。 */
  focusSkipped: number;
  /** 跳过的原因码：target_missing / canvas_aspect；没有跳过时为空串。 */
  focusSkipReason: string;
  /** boxesReliable 失败：本页入场层被跳过，回退纯注视。 */
  entranceSkipped?: boolean;
};

export async function previewAnimation(
  identity: ClientIdentity,
  scope: AnimationScope,
  timelineKey: string,
  spec?: AnimationSavePayload
): Promise<AnimationPreview> {
  // 底板在 API 进程里生成，正常远小于渲染一页 MP4。45s 只挡住一张异常大的页图。
  const res = await requestRaw({
    method: 'POST',
    // 必须带 queryOf(scope)：服务端按 (sourceRevisionNo, language) 这个复合键取**已保存的规格**。
    // 少了它就会按 rev0 去找，规格明明存在却报 no_animation（curl 手工带参数能成功、
    // 页面点预览永远失败，正是这个差异）。
    url: `${basePath(scope)}/preview${queryOf(scope)}`,
    headers: { ...identityHeaders(identity), ...languageHeader(identity), 'Content-Type': 'application/json' },
    body: spec ? { timelineKey, spec } : { timelineKey },
    label: 'POST animation preview',
    timeoutMs: 45000
  });
  // 200 不等于「拿到了场景」：未注册/被 SPA 兜底的路径也可能回 200 + text/html。
  const contentType = (res.headers.get('Content-Type') ?? '').toLowerCase();
  if (!contentType.startsWith('application/json')) {
    throw new ConnectError(
      'unexpected_content_type',
      `POST animation preview: expected application/json, got ${contentType || 'no Content-Type'}`
    );
  }
  const scene = (await res.json()) as AnimationPreviewScene;
  if (!scene || typeof scene.image !== 'string' || !scene.image.startsWith('data:image/')) {
    throw new ConnectError('preview_empty_body', 'POST animation preview: response has no page image');
  }
  if (!(scene.durationMs > 0) || !(scene.width > 0) || !(scene.height > 0)) {
    throw new ConnectError('preview_empty_body', 'POST animation preview: scene is missing timing or canvas');
  }
  scene.layers = scene.layers ?? [];
  scene.focus = scene.focus ?? [];
  scene.shots = scene.shots ?? [];
  const layers = Number(scene.layerCount ?? scene.layers.length);
  const focus = Number(scene.focusCount ?? scene.focus.length);
  const focusSkipped = Number(scene.focusSkipped ?? 0);
  return {
    scene,
    layers: Number.isFinite(layers) ? layers : 0,
    focus: Number.isFinite(focus) ? focus : 0,
    focusSkipped: Number.isFinite(focusSkipped) ? focusSkipped : 0,
    focusSkipReason: scene.focusSkipReason ?? '',
    entranceSkipped: Boolean(scene.entranceSkipped)
  };
}

// ---- 整份应用（一键动效）----------------------------------------------------
//
// 不让前端循环调「GET 默认规格 + PUT」：N 页就是 2N 次请求，中途失败会留下
// 半份换过风格的 deck，而「跳过人手改过的页」是存储侧判据（TriggerSource=manual /
// approved / locked），在前端判断等于把业务规则复制一份。
// 一次请求、一次响应，逐页结果可列出复核清单。

export type AnimationApplyAllScope = {
  projectId: string;
  /** 0/undefined = 当前源版本。 */
  sourceRevisionNo?: number;
  language?: string;
};

export type AnimationApplyAllSlide = {
  slideId: string;
  status: 'applied' | 'skipped';
  /** locked / approved / manual_edits / duration_unknown / page_unavailable / ... */
  reason?: string;
  revision?: number;
};

export type AnimationApplyAllResponse = {
  presetId: string;
  total: number;
  applied: number;
  skipped: number;
  results: AnimationApplyAllSlide[];
};

/** applyAnimationToAll 把同一预设套用到整份 deck；默认跳过已有人手改动的页。 */
export async function applyAnimationToAll(
  identity: ClientIdentity,
  scope: AnimationApplyAllScope,
  presetId: string,
  overwrite = false,
  withEntrance = false,
  filmForm?: string
): Promise<AnimationApplyAllResponse> {
  const params = new URLSearchParams();
  if (scope.sourceRevisionNo && scope.sourceRevisionNo > 0) {
    params.set('sourceRevisionNo', String(scope.sourceRevisionNo));
  }
  if (scope.language) params.set('language', scope.language);
  const qs = params.toString();
  // 保持成单个简单插值：api-contract-check 的路由归一化用 [^}]* 匹配 ${...}，
  // 嵌套模板会让路径尾部残留字符，被误判成「后端没有这条路由」。
  const query = qs ? `?${qs}` : '';
  const path = `/api/projects/${encodeURIComponent(scope.projectId)}/animation/apply-all${query}`;
  return postJSON<AnimationApplyAllResponse>(identity, path, {
    presetId,
    overwrite,
    withEntrance,
    ...(filmForm ? { filmForm } : {})
  });
}

// 批量套用：把某一页已调好的规格复制到选中的页。后端要求全成或全不成，
// 预检不通过时返回 422 + 逐页原因，且一页都不写；客户端必须如实显示这个结果。

export type AnimationBatchSnapshot = {
  slideId: string;
  existed: boolean;
  revision?: number;
  presetId?: string;
  intensity?: number;
  motionMode?: string;
  formSource?: string;
  tracks?: unknown[];
};

/** 后端逐页结果只有两种终态；用字面量联合，避免 UI 把字符串当成功判定。 */
export type AnimationBatchSlideResult = {
  slideId: string;
  status: 'applied' | 'skipped';
  reason?: string;
  revision?: number;
};

export type AnimationBatchResponse = {
  sourceSlideId: string;
  total: number;
  applied: number;
  results: AnimationBatchSlideResult[];
  previous: AnimationBatchSnapshot[];
};

export type AnimationBatchRestoreResponse = {
  total: number;
  restored: number;
  results: AnimationBatchSlideResult[];
};

function batchQuery(scope: AnimationApplyAllScope): string {
  const params = new URLSearchParams();
  if (scope.sourceRevisionNo && scope.sourceRevisionNo > 0) {
    params.set('sourceRevisionNo', String(scope.sourceRevisionNo));
  }
  if (scope.language) params.set('language', scope.language);
  const qs = params.toString();
  return qs ? `?${qs}` : '';
}

/** applyAnimationBatch 以 sourceSlideId 为模板，一次性套用到 slideIds。 */
export async function applyAnimationBatch(
  identity: ClientIdentity,
  scope: AnimationApplyAllScope,
  sourceSlideId: string,
  slideIds: string[],
  overwrite = false
): Promise<AnimationBatchResponse> {
  const query = batchQuery(scope);
  const path = `/api/projects/${encodeURIComponent(scope.projectId)}/animation/apply-batch${query}`;
  return postJSON<AnimationBatchResponse>(identity, path, { sourceSlideId, slideIds, overwrite });
}

/** restoreAnimationBatch 用套用时返回的快照一次性撤销。 */
export async function restoreAnimationBatch(
  identity: ClientIdentity,
  scope: AnimationApplyAllScope,
  snapshots: AnimationBatchSnapshot[]
): Promise<AnimationBatchRestoreResponse> {
  const query = batchQuery(scope);
  const path = `/api/projects/${encodeURIComponent(scope.projectId)}/animation/apply-batch/restore${query}`;
  return postJSON<AnimationBatchRestoreResponse>(identity, path, { snapshots });
}
