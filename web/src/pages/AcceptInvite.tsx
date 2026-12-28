import { useEffect, useState } from 'react';
import { getPublicInvitation, registerByInvitation, type PublicInvitation } from '../api';
import { describeApiError } from '../apiError';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { roleKey, type Role } from '../types';
import { useSession } from '../session';

function roleLabelKey(role: string): string {
  const proto = `ROLE_${role.toUpperCase()}` as Role;
  return roleKey[proto] ?? roleKey.ROLE_VIEWER;
}

export function AcceptInvite({ token }: { token: string }) {
  const { t } = useI18n();
  const { identity, loginEmail } = useSession();
  const [info, setInfo] = useState<PublicInvitation | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState('');
  const [password, setPassword] = useState('');
  const [confirm, setConfirm] = useState('');
  const [username, setUsername] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [working, setWorking] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    let cancelled = false;
    if (!token) {
      setLoadError(t('invite.invalidLink'));
      setLoading(false);
      return;
    }
    setLoading(true);
    getPublicInvitation(token)
      .then((data) => {
        if (!cancelled) setInfo(data);
      })
      .catch((err) => {
        if (!cancelled) setLoadError(describeApiError(err, t('invite.invalidLink'), t));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [token, t]);

  const submit = async () => {
    if (password !== confirm) {
      setError(t('recovery.passwordMismatch'));
      return;
    }
    setWorking(true);
    setError('');
    try {
      const res = await registerByInvitation(token, { password, username: username.trim() || undefined });
      loginEmail({
        tenantId: res.tenant_id,
        userId: res.user_id,
        cookieSession: true,
        account: res.account ?? info?.email,
        accountKind: res.account_kind,
        emailVerified: res.email_verified,
        operator: res.operator,
        tenantName: res.tenant_name,
        tenantType: res.tenant_type
      });
      navigate('/home');
    } catch (err) {
      setError(describeApiError(err, t('invite.acceptFailed'), t));
      setWorking(false);
    }
  };

  return (
    <main className="login-page">
      <aside className="login-brand">
        <span className="brand-mark">{t('shell.brand')}</span>
        <h1>{t('login.tagline')}</h1>
      </aside>
      <section className="login-card invite-card" data-testid="accept-invite-card">
        <span className="eyebrow">{t('invite.eyebrow')}</span>
        {loading ? (
          <p className="login-unconfigured">{t('common.loading')}</p>
        ) : loadError || !info ? (
          <>
            <p className="form-error" role="alert">{loadError || t('invite.invalidLink')}</p>
            <button type="button" className="primary-login" onClick={() => navigate('/login')}>
              {t('recovery.backToLogin')}
            </button>
          </>
        ) : (
          <>
            <h2 className="invite-title">{t('invite.joinTitle', { tenant: info.tenantName })}</h2>
            <div className="invite-summary">
              <div><small className="cell-sub">{t('invite.emailLabel')}</small><strong>{info.email}</strong></div>
              <div>
                <small className="cell-sub">{t('members.role')}</small>
                <strong>{t(roleLabelKey(info.role))}</strong>
              </div>
            </div>
            <p className="login-unconfigured">
              {t('invite.expiresHint', { time: new Date(info.expiresAt).toLocaleString() })}
            </p>
            {identity && (
              <p className="snapshot-banner" role="note">{t('invite.signedInSwitchHint', { account: identity.account ?? identity.userId })}</p>
            )}
            <label>
              {t('invite.usernameOptional')}
              <input value={username} maxLength={64} autoComplete="username" onChange={(e) => setUsername(e.target.value)} />
            </label>
            <label>
              {t('recovery.newPassword')}
              <input
                type={showPassword ? 'text' : 'password'}
                value={password}
                autoComplete="new-password"
                data-field="invite-password"
                onChange={(e) => setPassword(e.target.value)}
              />
            </label>
            <label className="checkbox-row">
              <input type="checkbox" checked={showPassword} onChange={(e) => setShowPassword(e.target.checked)} />
              {t(showPassword ? 'invite.hidePassword' : 'invite.showPassword')}
            </label>
            <label>
              {t('recovery.confirmPassword')}
              <input
                type={showPassword ? 'text' : 'password'}
                value={confirm}
                autoComplete="new-password"
                data-field="invite-confirm"
                onChange={(e) => setConfirm(e.target.value)}
              />
            </label>
            <p className="login-unconfigured">{t('login.passwordHint')}</p>
            {error && <p className="form-error" role="alert">{error}</p>}
            <button type="button" className="primary-login" data-action="accept-invite-submit" disabled={working} onClick={() => void submit()}>
              {working ? t('invite.accepting') : t('invite.acceptSubmit')}
            </button>
          </>
        )}
      </section>
    </main>
  );
}
