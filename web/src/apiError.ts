import { ConnectError } from './api';

export type Translator = (key: string, vars?: Record<string, string | number>) => string;

// isUnimplemented 判定「当前部署未提供该能力」（后端 503 feature_disabled / 501 unimplemented）。
export function isUnimplemented(error: unknown): boolean {
  return (
    error instanceof ConnectError &&
    (error.code === 'feature_disabled' || error.code === 'unimplemented' || error.code === 'http_501')
  );
}

function isGenericHttpMessage(message: string): boolean {
  return !message || message.includes(': HTTP ');
}

// 错误码别名表：后端/传输层同一语义的多种写法统一到一个规范码。
const CODE_ALIASES: Record<string, string> = {
  invalid: 'invalid_argument',
  invalid_body: 'invalid_argument',
  forbidden: 'permission_denied'
};

// 规范错误码 → i18n 文案 key 的唯一映射表。
const CODE_MESSAGE_KEYS: Record<string, string> = {
  feature_disabled: 'err.unimplemented',
  unimplemented: 'err.unimplemented',
  http_501: 'err.unimplemented',
  http_404: 'err.notFound',
  not_found: 'err.resourceNotFound',
  http_401: 'err.unauthenticated',
  unauthenticated: 'err.unauthenticated',
  http_403: 'err.forbidden',
  permission_denied: 'err.forbidden',
  quota_exceeded: 'err.quotaExceeded',
  default_gateway_disabled: 'err.defaultGatewayDisabled',
  invitation_not_found: 'invite.invalidLink',
  email_bound_to_other_space: 'invite.emailBoundOtherSpace',
  invalid_role: 'invite.invalidRole',
  unexpected_response: 'err.unexpectedResponse',
  personal_tenant_no_members: 'invite.personalSpaceNotice',
  http_429: 'err.rateLimited',
  resource_exhausted: 'err.rateLimited',
  rate_limited: 'login.rateLimited',
  account_locked: 'err.accountLocked',
  http_503: 'err.unavailable',
  unavailable: 'err.unavailable',
  internal: 'err.internal',
  internal_error: 'err.internal',
  http_500: 'err.internal',
  unknown: 'err.internal',
  registration_failed: 'err.registrationFailed',
  invalid_account: 'login.accountInvalid',
  weak_password: 'login.passwordHint',
  invalid_org_name: 'login.orgNameInvalid',
  invalid_account_type: 'login.accountType',
  invalid_invite_code: 'login.inviteInvalid',
  registration_disabled: 'login.registrationDisabled',
  registration_daily_limited: 'login.dailyLimited',
  invalid_token: 'err.invalidToken',
  invalid_current_password: 'err.invalidCurrentPassword',
  text_too_long: 'err.textTooLong',
  clone_unsupported: 'err.cloneUnsupported',
  tts_failed: 'err.ttsFailed',
  email_unverified: 'err.emailUnverified',
  already_exists: 'err.conflict',
  http_409: 'err.conflict',
  exists: 'err.conflict',
  validation_failed: 'err.invalidArgument',
  account_disabled: 'err.accountDisabled',
  unauthorized: 'err.unauthenticated',
  feature_unavailable: 'err.unavailable',
  too_many_slides: 'err.tooManySlides',
  no_slides: 'err.noSlides',
  not_configured: 'err.notConfigured',
  locked: 'err.locked',
  gateway_not_found: 'err.resourceNotFound',
  revision_not_found: 'err.resourceNotFound',
  script_not_found: 'err.resourceNotFound',
  slide_not_found: 'err.resourceNotFound',
  page_not_found: 'err.resourceNotFound',
  idempotency_conflict: 'err.conflict',
  invalid_content_type: 'err.invalidArgument',
  invalid_job_id: 'err.invalidArgument',
  invalid_path: 'err.invalidArgument',
  invalid_revision: 'err.invalidArgument',
  invalid_source_revision: 'err.invalidArgument',
  report_not_ready: 'err.reportNotReady',
  report_corrupt: 'err.reportCorrupt'
};

function isInvalidArgumentCode(code: string): boolean {
  return code === 'invalid_argument' || code === 'http_400';
}

// describeApiError 是「接口失败 → 用户可读、可操作文案」的统一出口。
// 优先按业务 code 取本地化文案（i18n 静态字面量可被零孤儿门禁扫描）；
// 参数校验/状态类错误若服务端给了具体可读原因则保留原因；5xx/内部错误不回显内部细节。
export function describeApiError(error: unknown, fallback: string, t?: Translator): string {
  if (error instanceof ConnectError) {
    const code = CODE_ALIASES[error.code] ?? error.code;
    if (t) {
      if (isInvalidArgumentCode(code)) {
        return isGenericHttpMessage(error.message) ? t('err.invalidArgument') : error.message;
      }
      const key = CODE_MESSAGE_KEYS[code];
      if (key) return t(key);
      // 其余业务码：若服务端给了具体可读原因（非默认 "xxx: HTTP N"）优先展示，不丢细节。
      if (!isGenericHttpMessage(error.message)) return error.message;
    }
    if (!isGenericHttpMessage(error.message)) return error.message;
    return fallback;
  }
  if (error instanceof Error && error.message) return error.message;
  return fallback;
}

// isNotFound 判定「资源确实不存在」（含跨项目无权限故意返回的 404）。
export function isNotFound(error: unknown): boolean {
  return error instanceof ConnectError && (error.code === 'http_404' || error.code === 'not_found');
}

export type Settled<T> = { data: T | null; error: unknown };

// settle 把「可能失败的取值」变成显式结果，替代 .catch(() => null)。
export async function settle<T>(fn: () => Promise<T>): Promise<Settled<T>> {
  try {
    return { data: await fn(), error: null };
  } catch (error) {
    return { data: null, error };
  }
}
