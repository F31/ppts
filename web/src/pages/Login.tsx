import { useEffect, useRef, useState } from 'react';
import type { ClientIdentity } from '../api';
import { oidcConfigured, isDevIdentityEnabled, startOIDCLogin } from '../auth';
import { getAuthConfig, loginEmail, registerEmail, forgotPassword } from '../api';
import { useI18n } from '../i18n';
import { useTheme } from '../ThemeContext';
import { Icon } from '../components/Icon';
import { useSession } from '../session';
import { useRoute } from '../router';
import { describeApiError } from '../apiError';
import { ConnectError } from '../core';
import { registrationAccountError, registrationPasswordError } from '../registrationValidation';
import { canEnterLocalFromLogin, localIdentityFromConfig, type LocalIdentity } from '../localAuth';

const defaultTenantId = '00000000-0000-0000-0000-000000000000';
type EmailMode = 'signin' | 'register' | 'forgot';
type AccountType = 'personal' | 'organization';

// 组织名称校验规则（与后端 internal/api/emailauth.go 的 validateOrgName 一致）：
// 长度 2~40 个字符，允许中英文/数字/空格/-_&.。返回 i18n 键，合法返回 null。
const ORG_NAME_MIN = 2;
const ORG_NAME_MAX = 40;

function orgNameError(name: string): string | null {
  const chars = Array.from(name); // 按码点计数，对齐 Go 的 utf8.RuneCountInString
  if (chars.length < ORG_NAME_MIN || chars.length > ORG_NAME_MAX) return 'login.orgNameLength';
  for (const ch of chars) {
    if (/[\p{L}\p{N}]/u.test(ch) || ' -_&.'.includes(ch)) continue;
    return 'login.orgNameInvalid';
  }
  return null;
}

export function Login() {
  const { loginDev, loginLocal, loginEmail: loginEmailSession } = useSession();
  const { t, lang, toggle } = useI18n();
  const { theme, toggle: toggleTheme } = useTheme();
  const route = useRoute();
  // 会话过期跳转回来时在顶部给出提示（/login?reason=session_expired）。
  const sessionExpired = route.query.get('reason') === 'session_expired';
  const [tenantId, setTenantId] = useState(defaultTenantId);
  const [userId, setUserId] = useState('dev-user');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');

  // 邮箱能力探测（B5 门控：能力未配置则隐藏入口，不做假登录）。
  const [emailEnabled, setEmailEnabled] = useState<boolean | null>(null);
  // localEntry：本地单租户模式的固定身份。拿到它就说明本实例没有账号体系，
  // 页面必须给出可用的入口，而不是一句「登录服务尚未配置」把人拦住。
  const [localEntry, setLocalEntry] = useState<LocalIdentity | null>(null);
  const [registerEnabled, setRegisterEnabled] = useState(true);
  const [inviteRequired, setInviteRequired] = useState(false);
  const [inviteCode, setInviteCode] = useState('');
  const [emailMode, setEmailMode] = useState<EmailMode>('signin');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  // 注册的账号类型：个人（默认，单成员租户）或组织（需填组织名称）。
  const [accountType, setAccountType] = useState<AccountType>('personal');
  const [orgName, setOrgName] = useState('');
  // forgotSent：忘记密码提交后的统一提示（不泄露账号是否存在）。
  const [forgotSent, setForgotSent] = useState(false);
  const requestInFlight = useRef(false);
  const [registerRetryAt, setRegisterRetryAt] = useState(0);
  const [now, setNow] = useState(Date.now());
  const retrySeconds = Math.max(0, Math.ceil((registerRetryAt - now) / 1000));
  useEffect(() => {
    if (!registerRetryAt) return;
    const timer = window.setInterval(() => {
      const timestamp = Date.now();
      setNow(timestamp);
      if (timestamp >= registerRetryAt) setRegisterRetryAt(0);
    }, 1000);
    return () => window.clearInterval(timer);
  }, [registerRetryAt]);

  useEffect(() => {
    let cancelled = false;
    getAuthConfig()
      .then((cfg) => {
        if (cancelled) return;
        setEmailEnabled(cfg.email_password);
        setLocalEntry(localIdentityFromConfig(cfg));
        setRegisterEnabled(cfg.registration_enabled !== false);
        setInviteRequired(cfg.invite_required === true);
      })
      .catch(() => {
        if (!cancelled) setEmailEnabled(false);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const submitDev = async () => {
    if (submitting) return;
    setSubmitting(true);
    setError('');
    const trimmedTenant = tenantId.trim();
    const trimmedUser = userId.trim();
    if (!trimmedTenant || !trimmedUser) {
      setError(t('login.required'));
      setSubmitting(false);
      return;
    }
    const identity: ClientIdentity = { tenantId: trimmedTenant, userId: trimmedUser };
    loginDev(identity);
    setSubmitting(false);
  };

  const onOIDC = async () => {
    if (submitting) return;
    setSubmitting(true);
    setError('');
    try {
      await startOIDCLogin();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('login.oidcFailed'));
      setSubmitting(false);
    }
  };

  const submitEmail = async () => {
    if (submitting || requestInFlight.current || (emailMode === 'register' && registerRetryAt > Date.now())) return;
    setSubmitting(true);
    setError('');
    const trimmedEmail = email.trim();
    if (!trimmedEmail) {
      setError(t('login.emailRequired'));
      setSubmitting(false);
      return;
    }
    if (emailMode === 'forgot') {
      try {
        await forgotPassword(trimmedEmail);
        setForgotSent(true);
      } catch (err) {
        setError(describeApiError(err, t('login.forgotFailed'), t));
      } finally {
        setSubmitting(false);
      }
      return;
    }
    if (!password) {
      setError(t('login.emailRequired'));
      setSubmitting(false);
      return;
    }
    const trimmedOrg = orgName.trim();
    if (emailMode === 'register') {
      const validation = registrationAccountError(trimmedEmail) || registrationPasswordError(password, trimmedEmail);
      if (validation || (inviteRequired && !inviteCode.trim())) {
        setError(t(validation ?? 'login.inviteRequired'));
        setSubmitting(false);
        return;
      }
    }
    if (emailMode === 'register' && accountType === 'organization') {
      const orgErr = orgNameError(trimmedOrg);
      if (orgErr) {
        setError(t(orgErr));
        setSubmitting(false);
        return;
      }
    }
    requestInFlight.current = true;
    try {
      const res =
        emailMode === 'register'
          ? await registerEmail({
              account: trimmedEmail,
              password,
              accountType,
              orgName: accountType === 'organization' ? trimmedOrg : undefined,
              inviteCode,
            })
          : await loginEmail({ account: trimmedEmail, password });
      loginEmailSession({
        tenantId: res.tenant_id,
        userId: res.user_id,
        cookieSession: true,
        account: res.account,
        accountKind: res.account_kind,
        emailVerified: res.email_verified,
        operator: res.operator,
        tenantName: res.tenant_name,
        tenantType: res.tenant_type,
      });
    } catch (err) {
      if (emailMode === 'register' && err instanceof ConnectError &&
          ['rate_limited', 'registration_daily_limited', 'http_429'].includes(err.code)) {
        const wait = err.retryAfterSeconds;
        if (wait) {
          const timestamp = Date.now();
          setNow(timestamp);
          setRegisterRetryAt(timestamp + wait * 1000);
        }
      }
      setError(
        describeApiError(
          err,
          emailMode === 'register' ? t('login.registerFailed') : t('login.invalidCredentials'),
          t
        )
      );
      setSubmitting(false);
    } finally {
      requestInFlight.current = false;
    }
  };

  const showOIDC = oidcConfigured();
  const showDev = isDevIdentityEnabled();
  // 组织名称的行内提示与提交门禁：仅在"组织"模式下校验。
  const registerOrg = emailMode === 'register' && accountType === 'organization';
  const orgErr = registerOrg && orgName.trim() !== '' ? orgNameError(orgName.trim()) : null;
  const registerBlocked =
    (registerOrg && orgNameError(orgName.trim()) !== null) ||
    (emailMode === 'register' && inviteRequired && inviteCode.trim() === '');

  return (
    <main className="login-page">
      <div className="login-top-actions">
        <button type="button" className="theme-toggle" onClick={toggleTheme} title={t('shell.themeToggle')} aria-label={t('shell.themeToggle')}>
          <Icon name={theme === 'dark' ? 'sun' : 'moon'} size={16} />
        </button>
        <button type="button" className="lang-toggle login-lang" onClick={toggle} title={t('shell.languageToggle')}>
          {lang === 'zh' ? t('lang.en') : t('lang.zh')}
        </button>
      </div>
      <aside className="login-brand">
        <span className="brand-mark">{t('shell.brand')}</span>
        <h1>{t('login.tagline')}</h1>
        <p>{t('login.flow')}</p>
      </aside>
      <section className="login-card">
        <span className="eyebrow">{t('login.eyebrow')}</span>
        {showOIDC && (
          <>
            <button type="button" className="primary-login" disabled={submitting} onClick={() => void onOIDC()}>
              {submitting ? t('login.redirecting') : t('login.oidc')}
            </button>
            <div className="login-divider">
              <span>{t('login.or')}</span>
            </div>
          </>
        )}
        {emailEnabled === true && (
          <form className="email-auth" onSubmit={(e) => { e.preventDefault(); if (!submitting && !registerBlocked && !forgotSent) void submitEmail(); }}>
            <label>
              {t('login.email')}
              <input
                type="text"
                value={email}
                autoComplete="username"
                placeholder={t('login.accountPlaceholder')}
                onChange={(e) => setEmail(e.currentTarget.value)}
              />
              {emailMode === 'register' && email.trim() && registrationAccountError(email) &&
                <small className="field-error">{t('login.accountInvalid')}</small>}
            </label>
            {emailMode !== 'forgot' && (
              <label>
                {t('login.password')}
                <input
                  type="password"
                  value={password}
                  autoComplete={emailMode === 'register' ? 'new-password' : 'current-password'}
                  onChange={(e) => setPassword(e.currentTarget.value)}
                />
                {emailMode === 'register' && <small>{t('login.passwordHint')}</small>}
                {emailMode === 'register' && password && registrationPasswordError(password, email) &&
                  <small className="field-error">{t(registrationPasswordError(password, email)!)}</small>}
              </label>
            )}
            {emailMode === 'register' && inviteRequired && (
              <label>
                {t('login.inviteCode')}
                <input
                  value={inviteCode}
                  autoComplete="off"
                  onChange={(e) => setInviteCode(e.currentTarget.value)}
                />
                {!inviteCode.trim() && <small className="field-error">{t('login.inviteRequired')}</small>}
              </label>
            )}
            {emailMode === 'register' && (
              <fieldset className="account-type">
                <legend>{t('login.accountType')}</legend>
                <label className={`account-type-option ${accountType === 'personal' ? 'selected' : ''}`}>
                  <input
                    type="radio"
                    name="accountType"
                    checked={accountType === 'personal'}
                    onChange={() => setAccountType('personal')}
                  />
                  <span>
                    <strong>{t('login.accountPersonal')}</strong>
                    <small>{t('login.accountPersonalHint')}</small>
                  </span>
                </label>
                <label className={`account-type-option ${accountType === 'organization' ? 'selected' : ''}`}>
                  <input
                    type="radio"
                    name="accountType"
                    checked={accountType === 'organization'}
                    onChange={() => setAccountType('organization')}
                  />
                  <span>
                    <strong>{t('login.accountOrganization')}</strong>
                    <small>{t('login.accountOrganizationHint')}</small>
                  </span>
                </label>
                {accountType === 'organization' && (
                  <label className="org-name">
                    {t('login.orgName')}
                    <input
                      value={orgName}
                      placeholder={t('login.orgNamePlaceholder')}
                      onChange={(e) => setOrgName(e.currentTarget.value)}
                    />
                    {orgErr && <small className="field-error" role="alert">{t(orgErr)}</small>}
                  </label>
                )}
              </fieldset>
            )}
            {forgotSent ? (
              <p className="form-success" role="status">{t('login.forgotSent')}</p>
            ) : (
              <button type="submit" className="primary-login" disabled={submitting || registerBlocked || (emailMode === 'register' && retrySeconds > 0)}>
                {submitting
                  ? t('login.submitting')
                  : emailMode === 'register'
                    ? t('login.register')
                    : emailMode === 'forgot'
                      ? t('login.forgotSubmit')
                      : t('login.signIn')}
              </button>
            )}
            {emailMode === 'register' && retrySeconds > 0 && (
              <p className="form-error" role="status">{t('login.retryWait')} {Math.floor(retrySeconds / 3600)}h {Math.floor(retrySeconds % 3600 / 60)}m {retrySeconds % 60}s</p>
            )}
            <p className="email-switch">
              {emailMode === 'register' ? (
                <button type="button" className="email-link" disabled={submitting} onClick={() => setEmailMode('signin')}>
                  {t('login.alreadyHave')}
                </button>
              ) : emailMode === 'forgot' ? (
                <button type="button" className="email-link" disabled={submitting} onClick={() => { setEmailMode('signin'); setForgotSent(false); }}>
                  {t('login.backToSignIn')}
                </button>
              ) : (
                <>
                  {registerEnabled && (
                    <button type="button" className="email-link" disabled={submitting} onClick={() => setEmailMode('register')}>
                      {t('login.needAccount')}
                    </button>
                  )}
                  <button type="button" className="email-link" disabled={submitting} onClick={() => setEmailMode('forgot')}>
                    {t('login.forgotPassword')}
                  </button>
                </>
              )}
            </p>
          </form>
        )}
        {showDev ? (
          <>
            <label>
              {t('login.tenantId')}
              <input value={tenantId} onChange={(e) => setTenantId(e.currentTarget.value)} placeholder={defaultTenantId} />
            </label>
            <label>
              {t('login.userId')}
              <input value={userId} onChange={(e) => setUserId(e.currentTarget.value)} placeholder="dev-user" />
            </label>
            <button type="button" className="dev-login" disabled={submitting} onClick={() => void submitDev()}>
              {submitting ? t('login.loggingIn') : t('login.dev')}
            </button>
            <p className="dev-login-note">{t('login.devNote')}</p>
          </>
        ) : canEnterLocalFromLogin(localEntry) ? (
          <div className="local-entry">
            <button type="button" className="button-primary" disabled={submitting} onClick={() => { if (localEntry) loginLocal(localEntry); }}>
              {t('login.enterLocal')}
            </button>
            <p className="dev-login-note">{t('login.localNote')}</p>
          </div>
        ) : !showOIDC && emailEnabled === false ? (
          <p className="login-unconfigured">{t('login.unconfigured')}</p>
        ) : null}
        {error && <p className="form-error" role="alert">{error}</p>}
        {sessionExpired && <p className="form-error" role="alert">{t('err.unauthenticated')}</p>}
      </section>
    </main>
  );
}
