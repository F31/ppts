import { useEffect, useState } from 'react';
import { resetPassword, verifyEmail } from '../api';
import { describeApiError } from '../apiError';
import { useI18n } from '../i18n';
import { navigate } from '../router';

// AccountRecovery 同时承载两个无认证页面：
//   - mode="verify"：消费邮箱验证令牌（GET /verify-email?token=...）；
//   - mode="reset" ：用重置令牌设置新密码（GET /reset-password?token=...）。
export function AccountRecovery({ mode, token }: { mode: 'verify' | 'reset'; token: string }) {
  const { t } = useI18n();
  // 固化初始 token，避免地址栏清理 query 后父组件重渲染传入空字符串。
  const [initialToken] = useState(token);
  const [state, setState] = useState<'idle' | 'working' | 'done' | 'error'>(mode === 'verify' ? 'working' : 'idle');
  const [error, setError] = useState('');
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');

  // token 不进浏览器历史与后续 Referer：挂载后立即从地址栏移除。
  useEffect(() => {
    const url = new URL(window.location.href);
    if (url.searchParams.has('token')) {
      url.searchParams.delete('token');
      window.history.replaceState({}, document.title, url.pathname + url.search + url.hash);
    }
  }, []);

  useEffect(() => {
    if (mode !== 'verify') return;
    if (!initialToken) {
      setState('error');
      setError(t('recovery.missingToken'));
      return;
    }
    let cancelled = false;
    verifyEmail(initialToken)
      .then(() => {
        if (!cancelled) setState('done');
      })
      .catch((err) => {
        if (!cancelled) {
          setState('error');
          setError(describeApiError(err, t('recovery.verifyFailed'), t));
        }
      });
    return () => {
      cancelled = true;
    };
  }, [mode, initialToken, t]);

  const submitReset = async () => {
    if (!initialToken) {
      setError(t('recovery.missingToken'));
      return;
    }
    if (password !== confirm) {
      setError(t('recovery.passwordMismatch'));
      return;
    }
    setState('working');
    setError('');
    try {
      await resetPassword(initialToken, password);
      setState('done');
    } catch (err) {
      setState('error');
      setError(describeApiError(err, t('recovery.resetFailed'), t));
    }
  };

  return (
    <main className="login-page">
      <aside className="login-brand">
        <span className="brand-mark">{t('shell.brand')}</span>
        <h1>{t('login.tagline')}</h1>
      </aside>
      <section className="login-card">
        <span className="eyebrow">{mode === 'verify' ? t('recovery.verifyEyebrow') : t('recovery.resetEyebrow')}</span>
        {state === 'done' ? (
          <>
            <p className="form-success" role="status">
              {mode === 'verify' ? t('recovery.verifyDone') : t('recovery.resetDone')}
            </p>
            <button type="button" className="primary-login" onClick={() => navigate('/login')}>
              {t('recovery.backToLogin')}
            </button>
          </>
        ) : (
          <>
            {mode === 'reset' && (
              <>
                <label>
                  {t('recovery.newPassword')}
                  <input
                    type="password"
                    value={password}
                    autoComplete="new-password"
                    onChange={(e) => setPassword(e.currentTarget.value)}
                  />
                </label>
                <label>
                  {t('recovery.confirmPassword')}
                  <input
                    type="password"
                    value={confirm}
                    autoComplete="new-password"
                    onChange={(e) => setConfirm(e.currentTarget.value)}
                  />
                </label>
                <button type="button" className="primary-login" disabled={state === 'working'} onClick={() => void submitReset()}>
                  {state === 'working' ? t('recovery.submitting') : t('recovery.resetSubmit')}
                </button>
              </>
            )}
            {mode === 'verify' && state === 'working' && <p className="login-unconfigured">{t('recovery.verifying')}</p>}
            {error && <p className="form-error" role="alert">{error}</p>}
            <p className="email-switch">
              <button type="button" className="email-link" onClick={() => navigate('/login')}>
                {t('recovery.backToLogin')}
              </button>
            </p>
          </>
        )}
      </section>
    </main>
  );
}
