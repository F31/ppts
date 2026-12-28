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

// describeApiError 是「接口失败 → 用户可读、可操作文案」的统一出口。
// 优先按业务 code 取本地化文案（i18n 静态字面量可被零孤儿门禁扫描）；
// 参数校验/状态类错误若服务端给了具体可读原因则保留原因；5xx/内部错误不回显内部细节。
export function describeApiError(error: unknown, fallback: string, t?: Translator): string {
  if (error instanceof ConnectError) {
    const raw = error.code;
    const code = raw === 'invalid' || raw === 'invalid_body' ? 'invalid_argument' : raw === 'forbidden' ? 'permission_denied' : raw;
    if (t) {
      switch (code) {
        case 'feature_disabled':
        case 'unimplemented':
        case 'http_501':
          return t('err.unimplemented');
        case 'http_404':
          return t('err.notFound');
        case 'not_found':
          return t('err.resourceNotFound');
        case 'http_401':
        case 'unauthenticated':
          return t('err.unauthenticated');
        case 'http_403':
        case 'permission_denied':
          return t('err.forbidden');
        case 'quota_exceeded':
          return t('err.quotaExceeded');
        case 'default_gateway_disabled':
          return t('err.defaultGatewayDisabled');
        case 'invitation_not_found':
          return t('invite.invalidLink');
        case 'email_bound_to_other_space':
          return t('invite.emailBoundOtherSpace');
        case 'invalid_role':
          return t('invite.invalidRole');
        case 'unexpected_response':
          return t('err.unexpectedResponse');
        case 'personal_tenant_no_members':
          return t('invite.personalSpaceNotice');
        case 'http_429':
        case 'resource_exhausted':
          return t('err.rateLimited');
        case 'rate_limited':
          return t('login.rateLimited');
        case 'account_locked':
          return t('err.accountLocked');
        case 'http_503':
        case 'unavailable':
          return t('err.unavailable');
        case 'internal':
        case 'internal_error':
        case 'http_500':
        case 'unknown':
          return t('err.internal');
        case 'registration_failed':
          return t('err.registrationFailed');
        case 'invalid_account':
          return t('login.accountInvalid');
        case 'weak_password':
          return t('login.passwordHint');
        case 'invalid_org_name':
          return t('login.orgNameInvalid');
        case 'invalid_account_type':
          return t('login.accountType');
        case 'invalid_invite_code':
          return t('login.inviteInvalid');
        case 'registration_disabled':
          return t('login.registrationDisabled');
        case 'registration_daily_limited':
          return t('login.dailyLimited');
        case 'invalid_token':
          return t('err.invalidToken');
        case 'invalid_current_password':
          return t('err.invalidCurrentPassword');
        case 'text_too_long':
          return t('err.textTooLong');
        case 'clone_unsupported':
          return t('err.cloneUnsupported');
        case 'tts_failed':
          return t('err.ttsFailed');
        case 'email_unverified':
          return t('err.emailUnverified');
        case 'already_exists':
        case 'http_409':
          return t('err.conflict');
        case 'invalid_argument':
        case 'http_400':
          if (!isGenericHttpMessage(error.message)) return error.message;
          return t('err.invalidArgument');
        default:
          break;
      }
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
