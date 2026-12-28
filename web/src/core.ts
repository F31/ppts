/**
 * core.ts —— 前端 HTTP 唯一出口（P2-C1）。
 *
 * 抽出它的原因不是"整洁"，而是三处真实缺口：
 *
 * 1) **所有请求都没有超时**。`fetch` 默认永不超时：服务端不响应时 Promise 永远 pending，
 *    界面卡在 loading 而没有失败态——这既是"假状态"，也让用户没有任何修复入口（A26）。
 *    这里统一注入 15s 超时；流式/长连接必须显式传 `timeoutMs: 0` 声明"无超时"，
 *    宁要一个显式的 0，也不要一个被漏掉的默认值。
 * 2) **瞬时抖动 = 直接失败**。一次 502/网络闪断就让用户看到报警面板。幂等方法（GET/HEAD）
 *    与显式带 `Idempotency-Key` 的 POST 做退避重试；若服务端返回 `Retry-After` 则优先按其秒数等待
 *    （上限 30s），避免过早重试放大限流压力。
 * 3) **错误处理有多份实现**。此前每个 helper 都在重复同一套 `fetch → !ok → httpConnectError → 解析`，
 *    任何一份漏掉 `httpConnectError` 就会让 apiError.ts 的 `isNotFound/isUnimplemented`
 *    静默失效（它们判据是 `instanceof ConnectError`）。
 *
 * 依赖方向（无环）：core.ts 不认识 identity/语言偏好等 api 层概念，只接受已构造好的 headers。
 * apiError.ts 现在依赖 core（而不是反过来依赖会发请求的 api.ts）。
 */

export const DEFAULT_TIMEOUT_MS = 15000;

// MAX_ATTEMPTS 是总尝试次数（首次 + 重试）。保持 3 而不是更大：
// 用户此刻就在等这个请求，指数退避下三次已经覆盖绝大多数瞬时故障，再多只是让用户多等。
export const MAX_ATTEMPTS = 3;

export class ConnectError extends Error {
  readonly code: string;
  readonly retryAfterSeconds?: number;
  // rule 是业务信封里的规则编号（如动画规格校验的 V3）。前端按编号取本地文案，
  // 不依赖服务端那句话的措辞——文案改了不该让用户看到英文。
  readonly rule?: string;
  // details 是信封里除 code/message/rule 之外的字段（如时长超限的 limitSeconds /
  // actualSeconds）。做成一袋原始字段而不是逐个加 readonly 属性：每加一个业务字段
  // 就要改一次错误类型，而客户端并不需要理解它们的语义，只需要能取到数字拼本地文案。
  readonly details?: Record<string, unknown>;

  constructor(code: string, message: string, retryAfterSeconds?: number, rule?: string,
    details?: Record<string, unknown>) {
    super(message);
    this.name = 'ConnectError';
    this.code = code;
    this.retryAfterSeconds = retryAfterSeconds;
    this.rule = rule;
    this.details = details;
  }
}

// ─── 会话过期通知（全局唯一出口）──────────────────────────────────────────────
// 401 是「会话过期」的信号，但并非所有 401 都代表会话过期：
//   - 登录失败返回 code=invalid_credentials（应留在登录页显示，不触发跳转）；
//   - 私密分享口令错误返回 404（匿名播放，不属于登录会话）。
// 因此只在 code=http_401 / unauthenticated（来自 AuthMiddleware 的拒绝）时通知
// App 清理本地身份并跳转登录页。App.tsx 负责注册/注销回调；core.ts 保持对
// identity/router 的无知，只提供一个可通知的钩子（保持依赖方向不变）。
type SessionExpiredHandler = () => void;
let sessionExpiredHandler: SessionExpiredHandler | null = null;

export function setSessionExpiredHandler(handler: SessionExpiredHandler | null): void {
  sessionExpiredHandler = handler;
}

// 重试等待提示：退避或 Retry-After 睡眠前通知非空，结束/取消时通知 null。
export type RetryStatus = { url: string; delayMs: number; attempt: number } | null;
type RetryStatusListener = (info: RetryStatus) => void;
let retryStatusListener: RetryStatusListener | null = null;

export function setRetryStatusListener(listener: RetryStatusListener | null): void {
  retryStatusListener = listener;
}

// 403 权限拒绝通知：管理员刚改完角色时本地缓存的 role/capabilities 还是旧的，
// App 收到通知后节流刷新 /auth/session 同步最新权限。与 401 不同：不登出、不清身份。
type PermissionDeniedHandler = () => void;
let permissionDeniedHandler: PermissionDeniedHandler | null = null;

export function setPermissionDeniedHandler(handler: PermissionDeniedHandler | null): void {
  permissionDeniedHandler = handler;
}

function notifySessionExpired(): void {
  sessionExpiredHandler?.();
}

function isSessionExpiredCode(code: string): boolean {
  return code === 'http_401' || code === 'unauthenticated';
}

// httpConnectError 是全站唯一的「HTTP 失败 → ConnectError」转换实现。
//
// 为什么必须唯一且必须用 ConnectError：apiError.ts 的 isNotFound / isUnimplemented /
// describeApiError 都以 `error instanceof ConnectError` 为判据（探测容错、功能未启用提示等全靠它）。
// 任何一处自制错误解析、或抛出原生 Error，都会让这条判据静默失效——
// 「正常的 404 业务语义」与「未接线的功能」会被当成真故障上报给用户（违反 A26）。
//
// code 优先级：后端 {code,message} 信封优先，缺省时回退 http_<status>。
// 两个入口：connectErrorFrom 构造（流式/SSE 需要把错误交给回调而非 throw），
// httpConnectError 抛出（绝大多数场景）。两者共用同一份解析逻辑，杜绝第二份实现。
export async function connectErrorFrom(response: Response, label: string): Promise<ConnectError> {
  let code = `http_${response.status}`;
  let message = `${label}: HTTP ${response.status}`;
  let rule: string | undefined;
  let details: Record<string, unknown> | undefined;
  try {
    const envelope = (await response.json()) as { code?: string; message?: string; rule?: string } & Record<string, unknown>;
    if (envelope.code) code = envelope.code;
    if (envelope.message) message = envelope.message;
    if (envelope.rule) rule = envelope.rule;
    // 整袋原始字段留一份：文案本地化要靠 limitSeconds / actualSeconds 这类数字，
    // 只把服务端那句中文转给前端，英文界面就会突然冒出中文（export_duration_exceeded 正是这样）。
    details = envelope;
  } catch {
    // 非 JSON 错误体（如网关 HTML 错误页）：保留 http_<status> 与默认 message。
  }
  // 仅当确属会话过期（AuthMiddleware 的 401）才通知 App 清理身份并跳转登录页；
  // 登录失败（invalid_credentials）、口令错误（404）等其他 4xx 不触发。
  if (response.status === 401 && isSessionExpiredCode(code)) {
    notifySessionExpired();
  }
  if (response.status === 403 && (code === 'permission_denied' || code === 'http_403')) {
    permissionDeniedHandler?.();
  }
  const retryHeader = response.headers.get('Retry-After');
  const retrySeconds = retryHeader === null ? NaN : Number(retryHeader);
  return new ConnectError(code, message,
    Number.isFinite(retrySeconds) && retrySeconds > 0 ? Math.ceil(retrySeconds) : undefined, rule, details);
}

export async function httpConnectError(response: Response, label: string): Promise<never> {
  throw await connectErrorFrom(response, label);
}

// ─── 重试判据（纯函数，可单测）───────────────────────────────────────────────

// retryableMethod 只允许幂等方法重试。
//
// POST/PATCH/PUT 不在其中：**这些方法的重试会重复写**。一个真实后果是——
// 服务端已有 Idempotency-Key 的端点不会重复创建，但我们无法假设每个端点都有，
// 与其赌，不如把重试限定在没有副作用的读取上。
export function retryableMethod(method: string): boolean {
  const m = method.toUpperCase();
  return m === 'GET' || m === 'HEAD';
}

// retryableStatus 判定哪些状态码值得重试。
//
// 4xx（除 408/429）不重试：401/403/404 重试多少次结果都一样，只会放大服务端负载并延迟用户看到真实原因。
// 502/503/504 代表网关层瞬时故障，重试大概率成功。
export function retryableStatus(status: number): boolean {
  return status === 408 || status === 429 || status === 502 || status === 503 || status === 504;
}

// 503 feature_disabled / unimplemented 是稳定的能力声明而非瞬时故障，重试必然再失败。
export function retryableError(err: unknown): boolean {
  return !(err instanceof ConnectError && (err.code === 'feature_disabled' || err.code === 'unimplemented' || err.code === 'http_501'));
}

// backoffMs 退避时长：1s → 2s → 4s，带 ±20% 抖动。
//
// 抖动不是可有可无：整页刷新时所有并发请求会同时失败，若无抖动它们会在完全相同的时刻重试，
// 重现一次自我造成的流量尖峰（惊群），而服务端往往正处在崩溃边缘。
export function backoffMs(attempt: number, random: () => number = Math.random): number {
  const base = Math.min(1000 * 2 ** Math.max(0, attempt), 4000);
  const jitter = 0.8 + random() * 0.4; // [0.8, 1.2)
  return Math.round(base * jitter);
}

// shouldRetryNext 综合判定是否发起下一次尝试。抽出这个函数是为了让规则只有一处、且能被测试直接击中。
export function shouldRetryNext(args: {
  method: string;
  attempt: number; // 已完成次数（首次成功后为 1）
  maxAttempts?: number;
  // allowPostRetry：仅当请求显式携带 Idempotency-Key 时为 true。
  allowPostRetry?: boolean;
}): boolean {
  const max = args.maxAttempts ?? MAX_ATTEMPTS;
  if (!retryableMethod(args.method) && !(args.allowPostRetry && args.method.toUpperCase() === 'POST')) return false;
  return args.attempt < max;
}

// ─── signal 组合 ─────────────────────────────────────────────────────────────

// combinedSignal 把「调用方取消」与「本次尝试超时」合成一个 signal。
//
// 必须**每次尝试重建**：TimeoutSignal 一旦触发就永久 aborted，若跨尝试复用，
// 重试的请求会在发出的同一瞬间被上一次的超时直接取消——表现为"重试后立刻失败，且错误消失得很快"。
// 返回 null 表示不需要任何 signal（两者都缺）。
function combinedSignal(external?: AbortSignal, timeoutMs?: number): { signal?: AbortSignal; done: () => void } {
  const controller = new AbortController();
  const cleanups: Array<() => void> = [];
  let timer: ReturnType<typeof setTimeout> | undefined;

  if (external) {
    if (external.aborted) controller.abort(external.reason);
    else {
      const onAbort = () => controller.abort(external.reason);
      external.addEventListener('abort', onAbort, { once: true });
      cleanups.push(() => external.removeEventListener('abort', onAbort));
    }
  }
  if (timeoutMs && timeoutMs > 0) {
    timer = setTimeout(() => controller.abort(new DOMException('request timeout', 'TimeoutError')), timeoutMs);
  }
  return {
    signal: controller.signal,
    done: () => {
      if (timer) clearTimeout(timer);
      cleanups.forEach((fn) => fn());
    }
  };
}

// abortLike 判定错误是否为中止/超时（不可重试）。
//
// 用户在 effects 清理里主动取消一个请求是正常的生命周期行为，重试它等于把一个已经开始卸载的组件
// 重新挂回网络上——既浪费，也可能把结果写回已卸载的 setState。
function abortLike(error: unknown): boolean {
  const name = (error as { name?: string } | null)?.name;
  return name === 'AbortError' || name === 'TimeoutError';
}

// ─── 请求出口 ────────────────────────────────────────────────────────────────

export type RequestOptions = {
  method: string;
  url: string;
  headers?: Record<string, string>;
  body?: unknown;
  // signal 由调用方提供用于取消（组件卸载等）。与内部超时信号组合，不能直接透传给 fetch。
  signal?: AbortSignal;
  // timeoutMs 为 0 表示无超时。仅流式/长连接（SSE）可以这么做，且必须在调用处注明理由。
  timeoutMs?: number;
  // maxAttempts 覆盖全局 MAX_ATTEMPTS；传 1 表示显式不重试。
  maxAttempts?: number;
  label?: string;
};

const sleep = (ms: number): Promise<void> => new Promise((resolve) => setTimeout(resolve, ms));

function serialiseBody(body: unknown): BodyInit | undefined {
  if (body === undefined || body === null) return undefined;
  if (typeof body === 'string') return body;
  if (body instanceof FormData || body instanceof Blob || body instanceof URLSearchParams) return body;
  return JSON.stringify(body);
}

// 响应超时清理句柄：JSON 请求在读完整 body 后才清理超时定时器，避免「headers 一到就关掉超时，
// 慢响应体永远挂着」的假超时；流式请求（timeoutMs=0）没有定时器。
const bodyCleanupMap = new WeakMap<Response, () => void>();

function retryDelayMs(err: unknown, attemptIndex: number): number {
  const retryAfter = (err as { retryAfterSeconds?: number } | null)?.retryAfterSeconds;
  if (typeof retryAfter === 'number' && Number.isFinite(retryAfter) && retryAfter > 0) {
    return Math.min(Math.ceil(retryAfter * 1000), 30_000);
  }
  return backoffMs(attemptIndex);
}

async function waitBeforeRetry(url: string, ms: number, nextAttempt: number): Promise<void> {
  retryStatusListener?.({ url, delayMs: ms, attempt: nextAttempt });
  try {
    await sleep(ms);
  } finally {
    retryStatusListener?.(null);
  }
}

export async function requestRaw(opts: RequestOptions): Promise<Response> {
  const { method, url, headers, body, signal, maxAttempts } = opts;
  const timeoutMs = opts.timeoutMs === undefined ? DEFAULT_TIMEOUT_MS : opts.timeoutMs;
  const hasIdempotencyKey = Boolean(headers && (headers['Idempotency-Key'] || headers['idempotency-key']));
  const allowPostRetry = method.toUpperCase() === 'POST' && hasIdempotencyKey;
  const canRetryMethod = retryableMethod(method) || allowPostRetry;
  const attemptCap = maxAttempts ?? (canRetryMethod ? MAX_ATTEMPTS : 1);
  let lastError: unknown;
  let httpError: ConnectError | undefined;

  for (let attempt = 1; attempt <= attemptCap; attempt++) {
    if (signal?.aborted) throw signal.reason ?? new DOMException('aborted', 'AbortError');

    const combo = combinedSignal(signal, timeoutMs);
    try {
      const response = await fetch(url, {
        method,
        headers,
        body: serialiseBody(body),
        credentials: 'same-origin',
        signal: combo.signal
      });
      if (!response.ok) {
        // 非 2xx 也要先读完错误体，bodyCleanup 在读完（或解析失败）时清理。
        const err = await connectErrorFrom(response, opts.label ?? `${method} ${url}`);
        combo.done();
        if (shouldRetryNext({ method, attempt, maxAttempts: attemptCap, allowPostRetry }) && retryableStatus(response.status) && retryableError(err)) {
          lastError = err;
          await waitBeforeRetry(url, retryDelayMs(err, attempt - 1), attempt + 1);
          continue;
        }
        httpError = err;
        break;
      }
      if (timeoutMs > 0) bodyCleanupMap.set(response, combo.done);
      else combo.done();
      return response;
    } catch (error) {
      combo.done();
      lastError = error;
      if (abortLike(error)) {
        retryStatusListener?.(null);
        throw error;
      }
      if (shouldRetryNext({ method, attempt, maxAttempts: attemptCap, allowPostRetry }) && retryableError(error)) {
        await waitBeforeRetry(url, retryDelayMs(error, attempt - 1), attempt + 1);
        continue;
      }
      retryStatusListener?.(null);
      throw error;
    }
  }
  if (httpError) throw httpError;
  throw lastError;
}

export async function requestJSON<T>(opts: RequestOptions): Promise<T> {
  const response = await requestRaw(opts);
  try {
    const text = await response.text();
    if (!text) return undefined as T;
    try {
      return JSON.parse(text) as T;
    } catch {
      // 未挂载的 GET API 落入 SPA 兜底时状态码是 200、body 是 <!doctype html>——转成统一 ConnectError。
      throw new ConnectError('unexpected_response', `${opts.label ?? opts.url}: expected JSON but got non-JSON body`);
    }
  } finally {
    bodyCleanupMap.get(response)?.();
    bodyCleanupMap.delete(response);
  }
}

export async function requestVoid(opts: RequestOptions): Promise<void> {
  const response = await requestRaw(opts);
  try {
    // 读掉响应体以释放底层连接并保持超时覆盖到 body 结束。
    await response.text();
  } finally {
    bodyCleanupMap.get(response)?.();
    bodyCleanupMap.delete(response);
  }
}
