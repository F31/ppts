import { useCallback, useEffect, useState } from 'react';
import {
  createTenantInvite,
  listMembers,
  listTenantInvites,
  removeMember,
  revokeTenantInvite,
  setMemberRole,
  updateMemberProfile,
  type ClientIdentity,
  type CreateInvitationResult,
  type TenantInvitation,
} from '../api';
import { useI18n } from '../i18n';
import { useSession } from '../session';
import { useRoute } from '../router';
import { describeApiError } from '../apiError';
import { useConfirmDialog } from '../components/ConfirmDialog';
import { Icon } from '../components/Icon';
import { roleKey, type Member, type Role } from '../types';

const roles: Role[] = ['ROLE_OWNER', 'ROLE_ADMIN', 'ROLE_EDITOR', 'ROLE_REVIEWER', 'ROLE_VIEWER'];
const inviteRoles: Role[] = ['ROLE_ADMIN', 'ROLE_EDITOR', 'ROLE_REVIEWER', 'ROLE_VIEWER'];
const genders = ['male', 'female', 'other', 'unknown'] as const;

type MemberForm = {
  mode: 'new' | 'edit';
  userId: string;
  email: string;
  role: Role;
  username: string;
  fullName: string;
  gender: string;
  birthDate: string;
  phone: string;
};

function formatDate(s?: string): string {
  if (!s) return '—';
  const d = new Date(s);
  if (isNaN(d.getTime())) return s;
  return d.toLocaleString();
}

function displayName(m: Member): string {
  return m.fullName || m.username || m.email || m.userId;
}

function roleToInviteRole(r: Role): string {
  return r.replace('ROLE_', '').toLowerCase();
}

function inviteRoleLabel(role: string, t: (key: string) => string): string {
  const k = roleKey[(`ROLE_${role.toUpperCase()}`) as Role];
  return k ? t(k) : role;
}

function inviteStatusLabel(status: string, t: (key: string) => string): string {
  switch (status) {
    case 'pending': return t('invite.status.pending');
    case 'accepted': return t('invite.status.accepted');
    case 'revoked': return t('invite.status.revoked');
    case 'expired': return t('invite.status.expired');
    default: return status;
  }
}

export function SettingsMembers({ identity }: { identity: ClientIdentity }) {
  const { t } = useI18n();
  const route = useRoute();
  const { identity: sessionIdentity } = useSession();
  const isPersonalTenant = (sessionIdentity?.tenantType ?? identity.tenantType) === 'personal';
  const confirmDialog = useConfirmDialog();
  const { ask: confirmAsk, dialog: confirmDialogEl } = confirmDialog;
  const [members, setMembers] = useState<Member[]>([]);
  const [invitations, setInvitations] = useState<TenantInvitation[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [form, setForm] = useState<MemberForm | null>(null);
  const [saving, setSaving] = useState(false);
  const [lastInvite, setLastInvite] = useState<CreateInvitationResult | null>(null);
  const [copied, setCopied] = useState(false);
  const [query, setQuery] = useState('');
  const [roleFilter, setRoleFilter] = useState<'all' | Role>('all');

  const loadInvites = useCallback(async () => {
    if (isPersonalTenant) return;
    try {
      setInvitations(await listTenantInvites(identity));
    } catch {
      setInvitations([]);
    }
  }, [identity, isPersonalTenant]);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const [memberList] = await Promise.all([listMembers(identity), loadInvites()]);
      setMembers(memberList);
    } catch (err) {
      setError(err instanceof Error ? err.message : t('members.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [identity, loadInvites, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const startNew = useCallback((email = '') => {
    setError('');
    setForm({ mode: 'new', userId: '', email, role: 'ROLE_EDITOR', username: '', fullName: '', gender: '', birthDate: '', phone: '' });
    window.scrollTo({ top: 0, behavior: 'smooth' });
  }, []);

  useEffect(() => {
    if (isPersonalTenant) return;
    const inviteEmail = route.query.get('inviteEmail');
    if (inviteEmail !== null) {
      startNew(inviteEmail.trim());
      window.history.replaceState({}, '', '/settings/members');
    }
  }, [route.query, startNew, isPersonalTenant]);

  const startEdit = (member: Member) => {
    setError('');
    setForm({
      mode: 'edit',
      userId: member.userId,
      email: member.email ?? '',
      role: member.role,
      username: member.username ?? '',
      fullName: member.fullName ?? '',
      gender: member.gender ?? '',
      birthDate: member.birthDate ?? '',
      phone: member.phone ?? '',
    });
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  const save = async () => {
    if (!form) return;
    setError('');
    setNotice('');
    if (form.mode === 'new') {
      const email = form.email.trim();
      if (!email.includes('@')) {
        setError(t('invite.emailRequired'));
        return;
      }
      setSaving(true);
      try {
        const res = await createTenantInvite(identity, email, roleToInviteRole(form.role));
        if (res.status === 'already_member') {
          setNotice(t('invite.alreadyMemberNotice', { email }));
        } else if (res.status === 'added') {
          setNotice(t('invite.addedDirectly', { email }));
        } else {
          setLastInvite(res);
          setNotice(res.emailSent ? t('invite.sentByEmailNotice', { email }) : t('invite.createdNotice', { email }));
        }
        setForm(null);
        void load();
      } catch (err) {
        setError(describeApiError(err, t('invite.createFailed'), t));
      } finally {
        setSaving(false);
      }
      return;
    }
    const userId = form.userId.trim();
    if (!userId) {
      setError(t('members.invalidUser'));
      return;
    }
    setSaving(true);
    try {
      await setMemberRole(identity, userId, form.role);
      await updateMemberProfile(identity, userId, {
        username: form.username.trim(),
        fullName: form.fullName.trim(),
        gender: form.gender,
        birthDate: form.birthDate,
        phone: form.phone.trim(),
      });
      setNotice(t('members.updated', { user: userId, role: t(roleKey[form.role]) }));
      setForm(null);
      void load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('members.updateFailed'));
    } finally {
      setSaving(false);
    }
  };

  const copyInviteLink = async (url: string) => {
    try {
      await navigator.clipboard.writeText(`${window.location.origin}${url}`);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      setError(t('artifactShare.copyFailed'));
    }
  };

  const onRevokeInvite = async (inv: TenantInvitation) => {
    const ok = await confirmAsk({
      kind: 'confirm',
      titleKey: 'invite.revokeTitle',
      messageKey: 'invite.revokeConfirm',
      messageValues: { email: inv.email },
      confirmKey: 'common.revoke',
      danger: true,
    });
    if (!ok) return;
    try {
      await revokeTenantInvite(identity, inv.id);
      setNotice(t('invite.revokedDone'));
      void loadInvites();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('invite.createFailed'));
    }
  };

  const onRemove = async (userId: string) => {
    const ok = await confirmAsk({ kind: 'confirm', titleKey: 'members.removeTitle', messageKey: 'members.removeConfirm', messageValues: { user: userId }, confirmKey: 'common.remove', danger: true });
    if (!ok) return;
    setError('');
    setNotice('');
    try {
      await removeMember(identity, userId);
      setNotice(t('members.removed', { user: userId }));
      void load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('members.removeFailed'));
    }
  };

  const admins = members.filter((m) => m.role === 'ROLE_OWNER' || m.role === 'ROLE_ADMIN').length;
  const editors = members.filter((m) => m.role === 'ROLE_EDITOR').length;
  const others = Math.max(0, members.length - admins - editors);
  const q = query.trim().toLowerCase();
  const visible = members.filter((m) => {
    const matchesRole = roleFilter === 'all' || m.role === roleFilter;
    const hay = `${m.username ?? ''} ${m.email ?? ''} ${m.fullName ?? ''} ${m.userId}`.toLowerCase();
    return matchesRole && (!q || hay.includes(q));
  });

  if (isPersonalTenant) {
    return (
      <div className="page-stack members-page">
        <section className="page-header-row">
          <div>
            <span className="eyebrow">{t('members.eyebrow')}</span>
            <h1>{t('members.title')}</h1>
          </div>
        </section>
        <section className="panel editor-form">
          <p className="empty-state">{t('invite.personalSpaceNotice')}</p>
        </section>
      </div>
    );
  }

  return (
    <div className="page-stack members-page">
      <section className="page-header-row">
        <div>
          <span className="eyebrow">{t('members.eyebrow')}</span>
          <h1>{t('members.title')}</h1>
          <small className="page-sub">{t('members.subtitle')}</small>
        </div>
        <div className="page-actions">
          <button type="button" className="button-primary" data-action="start-invite-member" onClick={() => startNew()}>
            <Icon name="plus" size={14} />
            {t('invite.actionLabel')}
          </button>
          <button type="button" className="button-ghost" onClick={() => void load()}>
            {t('common.refresh')}
          </button>
        </div>
      </section>

      {error && <p className="form-error" role="alert">{error}</p>}
      {notice && <p className="floating-notice" role="status">{notice}</p>}

      {lastInvite?.url && (
        <section className="panel invite-link-card" data-testid="invite-link-card">
          <div className="invite-link-main">
            <strong>{t('invite.linkReadyTitle', { email: lastInvite.email })}</strong>
            <small className="cell-sub">{lastInvite.emailSent ? t('invite.linkAlsoEmailed') : t('invite.linkManualHint')}</small>
            <code className="invite-url-code">{window.location.origin}{lastInvite.url}</code>
          </div>
          <div className="row-actions">
            <button type="button" className="button-primary" data-action="copy-last-invite" onClick={() => void copyInviteLink(lastInvite.url!)}>
              {copied ? t('artifactShare.copied') : t('common.copy')}
            </button>
            <button type="button" className="button-ghost" onClick={() => setLastInvite(null)}>{t('common.close')}</button>
          </div>
        </section>
      )}

      <div className="stat-grid stat-grid-4 member-stats" aria-label={t('members.title')}>
        <div className="stat-card"><span className="stat-label">{t('members.statTotal')}</span><strong className="stat-value">{members.length}</strong></div>
        <div className="stat-card"><span className="stat-label">{t('members.statAdmins')}</span><strong className="stat-value">{admins}</strong></div>
        <div className="stat-card"><span className="stat-label">{t('members.statEditors')}</span><strong className="stat-value">{editors}</strong></div>
        <div className="stat-card"><span className="stat-label">{t('members.statOthers')}</span><strong className="stat-value">{others}</strong></div>
      </div>

      {form && (
        <section className="panel editor-form member-form-panel" data-testid="member-form-panel">
          <header className="table-head">
            <div className="panel-title-with-icon">
              <button type="button" className="icon-btn plain" onClick={() => setForm(null)} aria-label={t('common.cancel')}><Icon name="arrow-left" size={17} /></button>
              <h2>{form.mode === 'new' ? t('invite.formTitle') : t('members.editorEdit')}</h2>
            </div>
          </header>
          {form.mode === 'new' ? (
            <>
              <p className="cell-sub">{t('invite.orgInviteHint')}</p>
              <div className="form-row">
                <label>
                  {t('invite.emailLabel')}
                  <input
                    type="email"
                    value={form.email}
                    placeholder="name@company.com"
                    autoComplete="off"
                    data-field="invite-member-email"
                    onChange={(e) => setForm((c) => (c ? { ...c, email: e.target.value } : c))}
                  />
                </label>
                <label>
                  {t('members.role')}
                  <select
                    value={form.role}
                    data-field="invite-member-role"
                    onChange={(e) => setForm((c) => (c ? { ...c, role: e.target.value as Role } : c))}
                  >
                    {inviteRoles.map((role) => (
                      <option key={role} value={role}>{t(roleKey[role])}</option>
                    ))}
                  </select>
                </label>
              </div>
            </>
          ) : (
            <>
              <div className="form-row">
                <label>
                  {t('members.userId')}
                  <input value={form.userId} disabled title={t('members.userIdImmutable')} />
                </label>
                <label>
                  {t('members.role')}
                  <select
                    value={form.role}
                    onChange={(e) => setForm((c) => (c ? { ...c, role: e.target.value as Role } : c))}
                  >
                    {roles.map((role) => (
                      <option key={role} value={role}>{t(roleKey[role])}</option>
                    ))}
                  </select>
                </label>
              </div>
              <div className="form-row">
                <label>
                  {t('members.fieldUsername')}
                  <input value={form.username} placeholder={t('members.fieldUsernamePlaceholder')} onChange={(e) => setForm((c) => (c ? { ...c, username: e.target.value } : c))} />
                </label>
                <label>
                  {t('members.fieldFullName')}
                  <input value={form.fullName} placeholder={t('members.fieldFullNamePlaceholder')} onChange={(e) => setForm((c) => (c ? { ...c, fullName: e.target.value } : c))} />
                </label>
              </div>
              <div className="form-row member-meta-form-row">
                <label>
                  {t('members.fieldGender')}
                  <select value={form.gender} onChange={(e) => setForm((c) => (c ? { ...c, gender: e.target.value } : c))}>
                    <option value="">—</option>
                    {genders.map((g) => (<option key={g} value={g}>{t(`members.gender.${g}`)}</option>))}
                  </select>
                </label>
                <label>
                  {t('members.fieldBirth')}
                  <input type="month" value={form.birthDate} onChange={(e) => setForm((c) => (c ? { ...c, birthDate: e.target.value } : c))} />
                </label>
                <label>
                  {t('members.fieldPhone')}
                  <input value={form.phone} placeholder={t('members.fieldPhonePlaceholder')} onChange={(e) => setForm((c) => (c ? { ...c, phone: e.target.value } : c))} />
                </label>
              </div>
            </>
          )}
          <div className="draft-actions form-actions-right">
            <button type="button" className="button-ghost" onClick={() => setForm(null)}>{t('common.cancel')}</button>
            <button type="button" className="button-primary" data-action="save-member-form" disabled={saving} onClick={() => void save()}>
              {saving ? t('common.loading') : form.mode === 'new' ? t('invite.sendInvite') : t('common.save')}
            </button>
          </div>
        </section>
      )}

      <section className="panel member-directory-panel">
        <header className="table-head member-list-toolbar">
          <div className="panel-title-with-count">
            <h2>{t('members.listTitle')}</h2>
            <span className="count-pill">{visible.length}</span>
          </div>
          <div className="member-filters">
            <label className="mg-search member-search">
              <Icon name="search" size={15} />
              <input value={query} placeholder={t('members.searchPlaceholder')} aria-label={t('members.searchPlaceholder')} onChange={(e) => setQuery(e.target.value)} />
            </label>
            <select className="member-role-filter" value={roleFilter} aria-label={t('members.colRole')} onChange={(e) => setRoleFilter(e.target.value as 'all' | Role)}>
              <option value="all">{t('members.filterAllRoles')}</option>
              {roles.map((role) => <option key={role} value={role}>{t(roleKey[role])}</option>)}
            </select>
          </div>
        </header>

        {loading ? (
          <p className="empty-state">{t('common.loading')}</p>
        ) : members.length === 0 ? (
          <p className="empty-state">{t('members.empty')}</p>
        ) : visible.length === 0 ? (
          <div className="mg-empty">
            <p>{t('members.noResults')}</p>
            <button type="button" className="button-ghost" onClick={() => { setQuery(''); setRoleFilter('all'); }}>{t('members.clearSearch')}</button>
          </div>
        ) : (
          <>
          <div className="member-directory-head" aria-hidden="true"><span>{t('members.colUser')}</span><span>{t('members.colRole')}</span><span>{t('members.colActions')}</span></div>
          <div className="member-directory">
            {visible.map((member) => (
              <article key={member.userId} className="member-row-card">
                <span className="member-avatar" aria-hidden="true">{displayName(member).trim().slice(0, 1).toUpperCase()}</span>
                <div className="member-card-identity">
                  <strong>{displayName(member)}</strong>
                  <span className="mono-id">{member.email || member.userId}</span>
                </div>
                <div className="member-card-meta">
                  <span>{t('members.colEmail')}: {member.email || '—'}</span>
                  <span>{t('members.colPhone')}: {member.phone || '—'} · {t('members.colGender')}: {member.gender ? t(`members.gender.${member.gender}`) : '—'} · {t('members.colBirth')}: {member.birthDate || '—'}</span>
                  <span>{t('members.colName')}: {member.fullName || '—'} · {t('members.colCreated')}: {formatDate(member.createdAt)}</span>
                </div>
                <div className="member-card-side">
                  <span className={`role-pill role-${member.role.replace('ROLE_', '').toLowerCase()}`}>{t(roleKey[member.role])}</span>
                  <div className="row-actions">
                    <button
                      type="button"
                      onClick={() => startEdit(member)}
                      disabled={member.role === 'ROLE_OWNER'}
                      title={member.role === 'ROLE_OWNER' ? t('members.ownerLocked') : t('members.changeRole')}
                    >
                      {t('common.edit')}
                    </button>
                    <button
                      type="button"
                      className="danger"
                      onClick={() => void onRemove(member.userId)}
                      disabled={member.role === 'ROLE_OWNER'}
                      title={member.role === 'ROLE_OWNER' ? t('members.ownerLocked') : t('members.removeHint')}
                    >
                      {t('common.remove')}
                    </button>
                  </div>
                </div>
              </article>
            ))}
          </div>
          </>
        )}
      </section>

      {invitations.length > 0 && (
        <section className="panel member-directory-panel" data-testid="tenant-invitations-panel">
          <header className="table-head">
            <div className="panel-title-with-count">
              <h2>{t('invite.pendingTitle')}</h2>
              <span className="count-pill">{invitations.filter((i) => i.status === 'pending').length}</span>
            </div>
          </header>
          <div className="member-directory">
            {invitations.map((inv) => (
              <article key={inv.id} className="member-row-card invite-row" data-status={inv.status}>
                <div className="member-card-identity">
                  <strong>{inv.email}</strong>
                  <small className="cell-sub">{t('invite.expiresAtLabel', { time: formatDate(inv.expiresAt) })}</small>
                </div>
                <div className="member-card-side">
                  <span className="role-pill">{inviteRoleLabel(inv.role, t)}</span>
                  <span className={`role-pill invite-status-${inv.status}`}>{inviteStatusLabel(inv.status, t)}</span>
                  {inv.status === 'pending' && inv.url && (
                    <div className="row-actions">
                      <button type="button" className="button-ghost" onClick={() => void copyInviteLink(inv.url!)}>{t('artifactShare.copy')}</button>
                      <button type="button" className="button-ghost danger" onClick={() => void onRevokeInvite(inv)}>{t('common.revoke')}</button>
                    </div>
                  )}
                </div>
              </article>
            ))}
          </div>
        </section>
      )}
      {confirmDialogEl}
    </div>
  );
}
