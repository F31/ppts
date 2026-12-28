import { useCallback, useEffect, useState } from 'react';
import { listMembers, removeMember, setMemberRole, updateMemberProfile, type ClientIdentity } from '../api';
import { useI18n } from '../i18n';
import { useConfirmDialog } from '../components/ConfirmDialog';
import { Icon } from '../components/Icon';
import { roleKey, type Member, type Role } from '../types';

const roles: Role[] = ['ROLE_OWNER', 'ROLE_ADMIN', 'ROLE_EDITOR', 'ROLE_REVIEWER', 'ROLE_VIEWER'];
const genders = ['male', 'female', 'other', 'unknown'] as const;

type MemberForm = {
  mode: 'new' | 'edit';
  userId: string;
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
  return m.username || m.email || m.userId;
}

export function SettingsMembers({ identity }: { identity: ClientIdentity }) {
  const { t } = useI18n();
  const confirmDialog = useConfirmDialog();
  const { ask: confirmAsk, dialog: confirmDialogEl } = confirmDialog;
  const [members, setMembers] = useState<Member[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [form, setForm] = useState<MemberForm | null>(null);
  const [query, setQuery] = useState('');
  const [roleFilter, setRoleFilter] = useState<'all' | Role>('all');

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      setMembers(await listMembers(identity));
    } catch (err) {
      setError(err instanceof Error ? err.message : t('members.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [identity, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const startNew = () => {
    setError('');
    setForm({ mode: 'new', userId: '', role: 'ROLE_EDITOR', username: '', fullName: '', gender: '', birthDate: '', phone: '' });
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  const startEdit = (member: Member) => {
    setError('');
    setForm({
      mode: 'edit',
      userId: member.userId,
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
    const userId = form.userId.trim();
    if (!userId) {
      setError(t('members.invalidUser'));
      return;
    }
    setError('');
    setNotice('');
    try {
      await setMemberRole(identity, userId, form.role);
      await updateMemberProfile(identity, userId, {
        username: form.username.trim(),
        fullName: form.fullName.trim(),
        gender: form.gender,
        birthDate: form.birthDate,
        phone: form.phone.trim(),
      });
      setNotice(form.mode === 'new'
        ? t('members.added', { user: userId, role: t(roleKey[form.role]) })
        : t('members.updated', { user: userId, role: t(roleKey[form.role]) }));
      setForm(null);
      void load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('members.updateFailed'));
    }
  };

  const onRemove = async (userId: string) => {
    const ok = await confirmAsk({ kind: 'confirm', titleKey: 'members.removeTitle', messageKey: 'members.removeConfirm', messageValues: { user: userId }, confirmKey: 'common.delete', danger: true });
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

  return (
    <div className="page-stack members-page">
      <section className="page-header-row">
        <div>
          <span className="eyebrow">{t('members.eyebrow')}</span>
          <h1>{t('members.title')}</h1>
          <small className="page-sub">{t('members.subtitle')}</small>
        </div>
        <div className="page-actions">
          <button type="button" className="button-primary" onClick={startNew}>
            {t('members.add')}
          </button>
          <button type="button" className="button-ghost" onClick={() => void load()}>
            {t('common.refresh')}
          </button>
        </div>
      </section>

      {error && <p className="form-error" role="alert">{error}</p>}
      {notice && <p className="floating-notice" role="status">{notice}</p>}

      <div className="stat-grid stat-grid-4 member-stats" aria-label={t('members.title')}>
        <div className="stat-card"><span className="stat-label">{t('members.statTotal')}</span><strong className="stat-value">{members.length}</strong></div>
        <div className="stat-card"><span className="stat-label">{t('members.statAdmins')}</span><strong className="stat-value">{admins}</strong></div>
        <div className="stat-card"><span className="stat-label">{t('members.statEditors')}</span><strong className="stat-value">{editors}</strong></div>
        <div className="stat-card"><span className="stat-label">{t('members.statOthers')}</span><strong className="stat-value">{others}</strong></div>
      </div>

      {form && (
        <section className="panel editor-form member-form-panel">
          <header className="table-head">
            <div className="panel-title-with-icon">
              <button type="button" className="icon-btn plain" onClick={() => setForm(null)} aria-label={t('common.cancel')}><Icon name="arrow-left" size={17} /></button>
              <h2>{form.mode === 'new' ? t('members.editorNew') : t('members.editorEdit')}</h2>
            </div>
          </header>
          <div className="form-row">
            <label>
              {t('members.userId')}
              <input
                value={form.userId}
                placeholder={t('members.userIdPlaceholder')}
                disabled={form.mode === 'edit'}
                title={form.mode === 'edit' ? t('members.userIdImmutable') : ''}
                onChange={(e) => setForm((c) => (c ? { ...c, userId: e.target.value } : c))}
              />
            </label>
            <label>
              {t('members.role')}
              <select
                value={form.role}
                onChange={(e) => setForm((c) => (c ? { ...c, role: e.target.value as Role } : c))}
              >
                {roles.map((role) => (
                  <option key={role} value={role} disabled={role === 'ROLE_OWNER' && form.mode === 'new'}>
                    {t(roleKey[role])}
                  </option>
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
          <div className="draft-actions form-actions-right">
            <button type="button" className="button-ghost" onClick={() => setForm(null)}>{t('common.cancel')}</button>
            <button type="button" className="button-primary" onClick={() => void save()}>{t('common.save')}</button>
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
                  <span className="mono-id">{member.userId}</span>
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
      {confirmDialogEl}
    </div>
  );
}
