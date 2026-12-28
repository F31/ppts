import { lazy, Suspense, useEffect, useRef, useState } from 'react';
import { Link, useRoute } from './router';
import { useSession } from './session';
import { useI18n } from './i18n';
import { useTheme } from './ThemeContext';
import { roleKey, type Project, type Role } from './types';
import { can } from './permissions';
import { useDialogA11y } from './a11y';
import { GlobalTaskIndicator } from './components/GlobalTaskIndicator';
import { getMyProfile, getQuota, getUsage, listProjectsPage, saveMyProfile, changePassword, type MyProfile } from './api';
import { describeApiError, settle } from './apiError';
import { Icon } from './components/Icon';
import { visibleSettingsMenus } from './navigation';
import { preloadRouteChunk } from './pagePrefetch';

const CommandPalette = lazy(() => import('./components/CommandPalette').then((m) => ({ default: m.CommandPalette })));

function formatCompactDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  const h = Math.floor(s / 3600);
  const m = Math.round((s % 3600) / 60);
  return h > 0 ? `${h}h ${m}m` : `${m}m`;
}

export function AppShell({ children, role, roleReady = true }: { children: React.ReactNode; role?: Role; roleReady?: boolean }) {
  const route = useRoute();
  const { identity, logout, local, features } = useSession();
  const { t, lang, toggle } = useI18n();
  const { theme, toggle: toggleTheme } = useTheme();
  const isEditorRoute = route.parts[0] === 'projects' && Boolean(route.parts[1]) && (!route.parts[2] || route.parts[2] === 'editor');

  const [activeJobCount, setActiveJobCount] = useState(0);
  const [recentProjects, setRecentProjects] = useState<Project[]>([]);
  const [quotaUsed, setQuotaUsed] = useState<number | null>(null);
  const [quotaLimit, setQuotaLimit] = useState<number | null>(null);
  const [userMenuOpen, setUserMenuOpen] = useState(false);
  const userAreaRef = useRef<HTMLDivElement>(null);
  const [paletteOpen, setPaletteOpen] = useState(false);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && (e.key === 'k' || e.key === 'K')) {
        e.preventDefault();
        setPaletteOpen((open) => !open);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  useEffect(() => {
    setUserMenuOpen(false);
  }, [route.path, route.query]);

  useEffect(() => {
    if (!userMenuOpen) return;
    const onDoc = (e: MouseEvent) => {
      if (userAreaRef.current && !userAreaRef.current.contains(e.target as Node)) setUserMenuOpen(false);
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setUserMenuOpen(false); };
    document.addEventListener('mousedown', onDoc);
    document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDoc); document.removeEventListener('keydown', onKey); };
  }, [userMenuOpen]);

  useEffect(() => {
    if (isEditorRoute || !identity) return;
    let cancelled = false;
    // 与首页/项目页首屏 pageSize=12 对齐以命中共享去重缓存，侧栏只取前 4 条；不再随每次路由切换重拉。
    listProjectsPage(identity, { pageSize: 12 })
      .then((page) => { if (!cancelled) setRecentProjects(page.projects.slice(0, 4)); })
      .catch(() => { if (!cancelled) setRecentProjects([]); });
    return () => { cancelled = true; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [identity?.tenantId, identity?.userId, identity?.accessToken, identity?.cookieSession, isEditorRoute]);

  useEffect(() => {
    if (isEditorRoute || !identity) return;
    let cancelled = false;
    const month = new Date().toISOString().slice(0, 7);
    void Promise.all([settle(() => getUsage(identity, month)), settle(() => getQuota(identity))]).then(([usage, quota]) => {
      if (cancelled) return;
      setQuotaUsed(usage.data ? usage.data.secondsUsed : null);
      setQuotaLimit(quota.data && quota.data.monthlySeconds > 0 ? quota.data.monthlySeconds : null);
    });
    return () => { cancelled = true; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [identity?.tenantId, identity?.userId, identity?.accessToken, identity?.cookieSession, isEditorRoute]);

  const visibleSettings = visibleSettingsMenus(role, roleReady, {
    personalTenant: identity?.tenantType === 'personal',
    publicAreaEnabled: features?.public_area !== false
  });
  const settingsHome = visibleSettings[0]?.to ?? '/settings/usage';
  const head = route.parts[0] ?? 'home';
  const activeKey = head === 'jobs' ? 'jobs' : head === 'projects' ? 'projects' : head === 'settings' ? 'settings' : 'home';

  // 个人资料弹窗
  const [profileOpen, setProfileOpen] = useState(false);
  const profileDialogRef = useDialogA11y<HTMLDivElement>(() => setProfileOpen(false), profileOpen);
  const [profileDraft, setProfileDraft] = useState<MyProfile>({ username: '', fullName: '', gender: '', birthDate: '', phone: '' });
  const [profileLoading, setProfileLoading] = useState(false);
  const [profileSaving, setProfileSaving] = useState(false);
  const [profileError, setProfileError] = useState('');
  const [profileDone, setProfileDone] = useState(false);
  const [changePasswordOpen, setChangePasswordOpen] = useState(false);
  const changePasswordDialogRef = useDialogA11y<HTMLDivElement>(() => setChangePasswordOpen(false), changePasswordOpen);
  const [pwCurrent, setPwCurrent] = useState('');
  const [pwNew, setPwNew] = useState('');
  const [pwConfirm, setPwConfirm] = useState('');
  const [pwWorking, setPwWorking] = useState(false);
  const [pwError, setPwError] = useState('');
  const [pwDone, setPwDone] = useState(false);
  const resetPwForm = () => {
    setPwCurrent(''); setPwNew(''); setPwConfirm(''); setPwError(''); setPwDone(false); setPwWorking(false);
  };
  const submitChangePassword = async () => {
    setPwError('');
    if (pwNew !== pwConfirm) { setPwError(t('user.passwordMismatch')); return; }
    setPwWorking(true);
    try { await changePassword(pwCurrent, pwNew); setPwDone(true); }
    catch (err) { setPwError(describeApiError(err, t('user.changePasswordFailed'), t)); }
    finally { setPwWorking(false); }
  };
  useEffect(() => {
    if (!profileOpen || !identity) return;
    let cancelled = false;
    setProfileLoading(true);
    setProfileError('');
    setProfileDone(false);
    getMyProfile(identity)
      .then((profile) => { if (!cancelled) setProfileDraft(profile); })
      .catch((err) => { if (!cancelled) setProfileError(describeApiError(err, t('user.profileLoadFailed'), t)); })
      .finally(() => { if (!cancelled) setProfileLoading(false); });
    return () => { cancelled = true; };
  }, [profileOpen, identity, t]);
  const submitProfile = async () => {
    if (!identity) return;
    setProfileSaving(true);
    setProfileError('');
    setProfileDone(false);
    try { const saved = await saveMyProfile(identity, profileDraft); setProfileDraft(saved); setProfileDone(true); }
    catch (err) { setProfileError(describeApiError(err, t('user.profileSaveFailed'), t)); }
    finally { setProfileSaving(false); }
  };

  const displayName = identity?.account || identity?.userId || '-';
  const quotaPct = quotaLimit && quotaUsed !== null ? Math.min(100, Math.round((quotaUsed / quotaLimit) * 100)) : null;

  if (isEditorRoute) {
    return <main className="p-editor-main">{children}</main>;
  }

  return (
    <div className="p-shell">
      <aside className="p-sidebar" aria-label={t('shell.mainNav')}>
        <Link to="/home" className="p-brand" title={t('shell.brand')}>
          <span className="p-brand-mark" aria-hidden="true">
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinejoin="round">
              <path d="M4.5 7.5A2.5 2.5 0 0 1 7 5h10a2.5 2.5 0 0 1 2.5 2.5v9A2.5 2.5 0 0 1 17 19H7a2.5 2.5 0 0 1-2.5-2.5z" />
              <path d="m10 9.2 4.6 2.8L10 14.8z" fill="currentColor" stroke="none" />
            </svg>
          </span>
          <span className="p-brand-text">
            <strong>{t('shell.brand')}</strong>
            <small>{t('shell.aiWorkbench')}</small>
          </span>
        </Link>

        <button type="button" className="p-quick-search" onClick={() => setPaletteOpen(true)} aria-label={t('palette.trigger')} title={t('palette.trigger')}>
          <Icon name="search" size={15} />
          <span>{t('shell.searchHint')}</span>
          <kbd>⌘K</kbd>
        </button>

        <nav className="p-nav" aria-label={t('shell.mainNav')}>
          {([
            { key: 'home', to: '/home', labelKey: 'nav.workbench', icon: 'home' as const },
            { key: 'projects', to: '/projects', labelKey: 'nav.projectsShort', icon: 'folder' as const },
            { key: 'jobs', to: '/jobs', labelKey: 'nav.jobsShort', icon: 'tasks' as const }
          ]).map((item) => (
            <Link key={item.key} to={item.to} onMouseEnter={() => preloadRouteChunk(item.key)} onFocus={() => preloadRouteChunk(item.key)} className={`p-nav-item${activeKey === item.key ? ' active' : ''}`} aria-current={activeKey === item.key ? 'page' : undefined}>
              <Icon name={item.icon} size={18} />
              <span>{t(item.labelKey)}</span>
              {item.key === 'jobs' && activeJobCount > 0 && <span className="p-nav-count">{activeJobCount > 99 ? '99+' : activeJobCount}</span>}
            </Link>
          ))}
        </nav>

        {recentProjects.length > 0 && (
          <>
            <div className="p-side-label">{t('home.recentProjects')}</div>
            <div className="p-recent">
              {recentProjects.map((p, idx) => (
                <Link key={p.id} to={`/projects/${p.id}/editor`} className="p-recent-link" title={p.title}>
                  <span className={`p-dot ${p.currentRevision > 0 ? (idx % 2 === 1 ? 'sage' : '') : 'amber'}`} aria-hidden="true" />
                  <span>{p.title}</span>
                </Link>
              ))}
            </div>
          </>
        )}

        <div className="p-side-foot">
          <Link to="/settings/usage" className="p-quota" title={t('nav.settingsUsage')}>
            <div className="p-quota-top">
              <span>{t('shell.monthlyGen')}</span>
              <strong>{quotaUsed !== null ? formatCompactDuration(quotaUsed) : '—'}</strong>
            </div>
            {quotaPct !== null && (
              <div className="p-quota-bar"><i style={{ width: `${Math.max(quotaPct > 0 ? 2 : 0, quotaPct)}%` }} /></div>
            )}
            <small>{quotaLimit !== null ? t('shell.quotaMonthlyCap', { time: formatCompactDuration(quotaLimit) }) : t('shell.quotaUnlimited')}</small>
          </Link>

          <div className="p-user-area" ref={userAreaRef}>
            {userMenuOpen && (
              <div className="user-menu p-user-menu" role="menu">
                <button type="button" data-action="open-profile" onClick={() => { setUserMenuOpen(false); setProfileOpen(true); }}>
                  {t('user.profile')}
                </button>
                {identity?.account && (
                  <button type="button" onClick={() => { setUserMenuOpen(false); setChangePasswordOpen(true); }}>
                    {t('user.changePassword')}
                  </button>
                )}
                {can(role, 'library.view') && (
                  <Link to="/library" className="user-menu-link" onClick={() => setUserMenuOpen(false)}>{t('nav.library')}</Link>
                )}
                {identity?.operator && (
                  <Link to="/admin" className="user-menu-link" onClick={() => setUserMenuOpen(false)}>{t('nav.admin')}</Link>
                )}
                <Link to={settingsHome} className="user-menu-link" onClick={() => setUserMenuOpen(false)}>{t('user.settings')}</Link>
                {local ? (
                  <p className="user-menu-note">{t('user.localSession')}</p>
                ) : (
                  <button type="button" className="danger" onClick={() => { setUserMenuOpen(false); void logout(); }}>
                    {t('user.logout')}
                  </button>
                )}
              </div>
            )}
            <button type="button" className="p-user-row" data-action="open-user-menu" aria-haspopup="menu" aria-expanded={userMenuOpen} onClick={() => setUserMenuOpen((v) => !v)}>
              <span className="p-avatar">{displayName.slice(0, 1).toUpperCase()}</span>
              <span className="p-user-meta">
                <strong>{displayName}</strong>
                <span>{role ? t(roleKey[role]) : identity?.tenantName ?? ''}</span>
              </span>
              <Icon name="sliders" size={15} />
            </button>
          </div>
        </div>
      </aside>

      <main className="p-main">
        <div className="p-util-bar">
          <GlobalTaskIndicator compact onActiveCountChange={setActiveJobCount} />
          <div className="utility-group utility-inline">
            <button type="button" className="util-btn" data-action="toggle-theme" onClick={toggleTheme} title={t('shell.themeToggle')} aria-label={t('shell.themeToggle')}>
              <Icon name={theme === 'dark' ? 'moon' : 'sun'} size={15} />
              <span>{theme === 'dark' ? t('shell.darkLabel') : t('shell.lightLabel')}</span>
            </button>
            <span className="util-divider" aria-hidden="true" />
            <button type="button" className="util-btn" data-action="toggle-lang" onClick={toggle} title={t('shell.languageToggle')} aria-label={t('shell.languageToggle')}>
              <Icon name="globe" size={15} />
              <span>{lang === 'zh' ? 'EN' : '中文'}</span>
            </button>
          </div>
        </div>
        <div className="p-page">{children}</div>
      </main>

      {profileOpen && identity && (() => {
        const tenantName = identity.tenantName;
        const showUserSubId = !!identity.account && identity.account !== identity.userId;
        return (
          <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label={t('user.title')} ref={profileDialogRef}>
            <section className="modal-card profile-modal">
              <header>
                <div>
                  <span className="eyebrow">{t('user.title')}</span>
                  <h2 className="profile-name">{displayName}</h2>
                  {showUserSubId && <small className="profile-subid">{t('user.userId')}: {identity.userId}</small>}
                </div>
                <button type="button" data-action="close-profile" onClick={() => setProfileOpen(false)}>{t('common.close')}</button>
              </header>
              <dl className="profile-dl">
                <div><dt>{t('user.account')}</dt><dd>{identity.account || identity.userId}</dd></div>
                <div>
                  <dt>{t('user.tenant')}</dt>
                  <dd>
                    <strong className="profile-name">{tenantName ?? identity.tenantId}</strong>
                    {tenantName && tenantName !== identity.tenantId && <small className="profile-subid">{identity.tenantId}</small>}
                  </dd>
                </div>
                <div><dt>{t('user.role')}</dt><dd>{role ? t(roleKey[role]) : t('user.roleFallback')}</dd></div>
              </dl>
              <div className="profile-edit">
                <label>
                  {t('user.fullName')}
                  <input data-field="fullName" value={profileDraft.fullName ?? ''} disabled={profileLoading} onChange={(e) => { const v = e.currentTarget.value; setProfileDraft((p) => ({ ...p, fullName: v })); }} />
                </label>
                <label>
                  {t('user.gender')}
                  <select value={profileDraft.gender ?? ''} disabled={profileLoading} onChange={(e) => { const v = e.currentTarget.value; setProfileDraft((p) => ({ ...p, gender: v })); }}>
                    <option value="">—</option>
                    <option value="male">{t('members.gender.male')}</option>
                    <option value="female">{t('members.gender.female')}</option>
                    <option value="other">{t('members.gender.other')}</option>
                    <option value="unknown">{t('members.gender.unknown')}</option>
                  </select>
                </label>
                <label>
                  {t('user.birthDate')}
                  <input type="month" value={profileDraft.birthDate ?? ''} disabled={profileLoading} onChange={(e) => { const v = e.currentTarget.value; setProfileDraft((p) => ({ ...p, birthDate: v })); }} />
                </label>
                <label>
                  {t('user.phone')}
                  <input data-field="phone" value={profileDraft.phone ?? ''} disabled={profileLoading} onChange={(e) => { const v = e.currentTarget.value; setProfileDraft((p) => ({ ...p, phone: v })); }} />
                </label>
              </div>
              {profileError && <p className="form-error" role="alert">{profileError}</p>}
              {profileDone && <p className="form-success" role="status">{t('user.profileSaved')}</p>}
              <div className="draft-actions">
                <button type="button" disabled={profileLoading || profileSaving} onClick={() => void submitProfile()}>
                  {profileSaving ? t('common.saving') : t('common.save')}
                </button>
              </div>
            </section>
          </div>
        );
      })()}

      {changePasswordOpen && (
        <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label={t('user.changePasswordTitle')} ref={changePasswordDialogRef}>
          <section className="modal-card change-password-modal">
            <header>
              <div>
                <span className="eyebrow">{t('user.changePasswordTitle')}</span>
                <h2>{t('user.changePasswordTitle')}</h2>
              </div>
              <button type="button" onClick={() => { setChangePasswordOpen(false); resetPwForm(); }}>{t('common.close')}</button>
            </header>
            {pwDone ? (
              <p className="form-success" role="status">{t('user.passwordChanged')}</p>
            ) : (
              <>
                <label>
                  {t('user.currentPassword')}
                  <input type="password" autoComplete="current-password" value={pwCurrent} onChange={(e) => setPwCurrent(e.currentTarget.value)} />
                </label>
                <label>
                  {t('user.newPassword')}
                  <input type="password" autoComplete="new-password" value={pwNew} onChange={(e) => setPwNew(e.currentTarget.value)} />
                </label>
                <label>
                  {t('user.confirmNewPassword')}
                  <input type="password" autoComplete="new-password" value={pwConfirm} onChange={(e) => setPwConfirm(e.currentTarget.value)} />
                </label>
                {pwError && <p className="form-error" role="alert">{pwError}</p>}
                <div className="draft-actions">
                  <button type="button" disabled={pwWorking} onClick={() => void submitChangePassword()}>{t('user.changePassword')}</button>
                  <button type="button" onClick={() => { setChangePasswordOpen(false); resetPwForm(); }}>{t('common.cancel')}</button>
                </div>
              </>
            )}
          </section>
        </div>
      )}
      {paletteOpen && (
        <Suspense fallback={null}>
          <CommandPalette open={paletteOpen} onClose={() => setPaletteOpen(false)} role={role} roleReady={roleReady} />
        </Suspense>
      )}
    </div>
  );
}
