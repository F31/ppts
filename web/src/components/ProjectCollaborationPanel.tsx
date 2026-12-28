import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  addProjectCollaborator,
  collaboratorRoles,
  createProjectShareLink,
  listMembers,
  listProjectCollaborators,
  listProjectShareLinks,
  removeProjectCollaborator,
  revokeProjectShareLink,
  shareUrl,
  updateProjectCollaboratorRole,
  type ClientIdentity,
  type ProjectCollaborator,
  type ProjectShareLink,
} from '../api';
import { ConnectError } from '../core';
import { describeApiError } from '../apiError';
import { useDialogA11y } from '../a11y';
import { useI18n } from '../i18n';
import { navigate } from '../router';
import { roleKey, type Member } from '../types';
import { useConfirmDialog } from './ConfirmDialog';
import { Icon } from './Icon';

type Props = {
  open: boolean;
  onClose: () => void;
  identity: ClientIdentity;
  projectId: string;
  canEdit: boolean;
  isOrgAdmin: boolean;
  personalTenant?: boolean;
};

const collabRoleLabelKey: Record<string, string> = {
  viewer: roleKey.ROLE_VIEWER,
  reviewer: roleKey.ROLE_REVIEWER,
  editor: roleKey.ROLE_EDITOR,
  admin: roleKey.ROLE_ADMIN,
};

function memberDisplay(m: Member): string {
  return m.fullName || m.username || m.email || m.userId;
}

export function ProjectCollaborationPanel({ open, onClose, identity, projectId, canEdit, isOrgAdmin, personalTenant }: Props) {
  const { t } = useI18n();
  const dialogRef = useDialogA11y<HTMLElement>(onClose, open);
  const { ask: confirmAsk, dialog: confirmDialogEl } = useConfirmDialog();

  const [collaborators, setCollaborators] = useState<ProjectCollaborator[]>([]);
  const [members, setMembers] = useState<Member[]>([]);
  const [links, setLinks] = useState<ProjectShareLink[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');

  const [inviteInput, setInviteInput] = useState('');
  const [inviteRole, setInviteRole] = useState<string>('editor');
  const [suggestOpen, setSuggestOpen] = useState(false);
  const [inviting, setInviting] = useState(false);

  const [accessMode, setAccessMode] = useState<'view_only' | 'view_and_comment'>('view_only');
  const [sharePassword, setSharePassword] = useState('');
  const [expiresInDays, setExpiresInDays] = useState('30');
  const [creatingLink, setCreatingLink] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const [cols, mem, sh] = await Promise.all([
        listProjectCollaborators(identity, projectId),
        listMembers(identity).catch(() => [] as Member[]),
        listProjectShareLinks(identity, projectId).catch(() => [] as ProjectShareLink[]),
      ]);
      setCollaborators(cols);
      setMembers(mem);
      setLinks(sh);
    } catch (err) {
      setError(describeApiError(err, t('collab.loadFailed'), t));
    } finally {
      setLoading(false);
    }
  }, [identity, projectId, t]);

  useEffect(() => {
    if (!open) return;
    void load();
  }, [open, load]);

  const suggestions = useMemo(() => {
    const q = inviteInput.trim().toLowerCase();
    const taken = new Set(collaborators.map((c) => c.userId));
    return members
      .filter((m) => !taken.has(m.userId) && Boolean((m.email || '').trim() || (m.username || '').trim()))
      .filter((m) => {
        if (!q) return true;
        return `${m.email ?? ''} ${m.username ?? ''} ${m.fullName ?? ''}`.toLowerCase().includes(q);
      })
      .slice(0, 8);
  }, [inviteInput, members, collaborators]);

  const trimmedEmail = inviteInput.trim();
  const isExternalEmail =
    trimmedEmail.includes('@') &&
    !members.some((m) => (m.email || '').toLowerCase() === trimmedEmail.toLowerCase() || (m.username || '').toLowerCase() === trimmedEmail.toLowerCase());

  const goOrgInvite = (email?: string) => {
    onClose();
    navigate(`/settings/members?inviteEmail=${encodeURIComponent(email ?? '')}`);
  };

  const submitInvite = async (emailValue?: string) => {
    const target = (emailValue ?? inviteInput).trim();
    if (!target) {
      setError(t('collab.emailRequired'));
      return;
    }
    setInviting(true);
    setError('');
    setNotice('');
    try {
      await addProjectCollaborator(identity, projectId, target, inviteRole);
      setInviteInput('');
      setSuggestOpen(false);
      setNotice(t('collab.invitedDone', { email: target }));
      void load();
    } catch (err) {
      const notFound = err instanceof ConnectError && (err.code === 'not_found' || err.code === 'http_404');
      setError(
        notFound
          ? t('collab.notTenantMember')
          : describeApiError(err, t('collab.inviteFailed'), t)
      );
    } finally {
      setInviting(false);
    }
  };

  const changeRole = async (userId: string, role: string) => {
    setError('');
    try {
      await updateProjectCollaboratorRole(identity, projectId, userId, role);
      setCollaborators((prev) => prev.map((c) => (c.userId === userId ? { ...c, role } : c)));
    } catch (err) {
      setError(describeApiError(err, t('collab.roleFailed'), t));
      void load();
    }
  };

  const onRemove = async (c: ProjectCollaborator) => {
    const ok = await confirmAsk({ kind: 'confirm', titleKey: 'collab.removeTitle', messageKey: 'collab.removeConfirm', messageValues: { user: c.email || c.userId }, confirmKey: 'common.remove', danger: true });
    if (!ok) return;
    try {
      await removeProjectCollaborator(identity, projectId, c.userId);
      setCollaborators((prev) => prev.filter((item) => item.userId !== c.userId));
    } catch (err) {
      setError(describeApiError(err, t('collab.removeFailed'), t));
    }
  };

  const createLink = async () => {
    setCreatingLink(true);
    setError('');
    try {
      const created = await createProjectShareLink(identity, projectId, {
        accessMode,
        password: sharePassword.trim() || undefined,
        expiresInDays: Number(expiresInDays),
      });
      setLinks((prev) => [created, ...prev]);
      setSharePassword('');
      setNotice(t('collab.shareCreated'));
    } catch (err) {
      setError(describeApiError(err, t('collab.shareCreateFailed'), t));
    } finally {
      setCreatingLink(false);
    }
  };

  const copyLink = async (url: string) => {
    try {
      await navigator.clipboard.writeText(shareUrl(url));
      setNotice(t('collab.copied'));
    } catch {
      setError(t('collab.copyFailed'));
    }
  };

  const revokeLink = async (link: ProjectShareLink) => {
    const ok = await confirmAsk({ kind: 'confirm', titleKey: 'collab.revokeShareTitle', messageKey: 'collab.revokeShareConfirm', confirmKey: 'common.revoke', danger: true });
    if (!ok) return;
    try {
      await revokeProjectShareLink(identity, projectId, link.id);
      setLinks((prev) => prev.map((l) => (l.id === link.id ? { ...l, revoked: true } : l)));
    } catch (err) {
      setError(describeApiError(err, t('collab.revokeFailed'), t));
    }
  };

  if (!open) return null;

  return (
    <>
      <div className="drawer-backdrop" role="presentation" onClick={onClose}>
        <aside
          className="drawer-card collab-drawer"
          role="dialog"
          aria-modal="true"
          aria-label={t('collab.title')}
          data-testid="project-collaboration-panel"
          onClick={(e) => e.stopPropagation()}
          ref={dialogRef}
        >
          <header className="drawer-head">
            <div>
              <h2>{t('collab.title')}</h2>
              <small className="cell-sub">{t('collab.subtitle')}</small>
            </div>
            <button type="button" onClick={onClose} aria-label={t('common.close')}>{t('common.close')}</button>
          </header>

          {error && <p className="form-error" role="alert">{error}</p>}
          {notice && <p className="form-success" role="status">{notice}</p>}

          <section className="collab-section">
            <h3>{t('collab.membersTitle')}</h3>
            {canEdit && (
              <div className="collab-invite-box">
                <div className="collab-invite-row">
                  <div className="collab-autocomplete">
                    <input
                      value={inviteInput}
                      placeholder={t('collab.inviteInputPlaceholder')}
                      aria-label={t('collab.inviteInputPlaceholder')}
                      data-field="collab-email"
                      autoComplete="off"
                      onFocus={() => setSuggestOpen(true)}
                      onBlur={() => window.setTimeout(() => setSuggestOpen(false), 150)}
                      onChange={(e) => { setInviteInput(e.target.value); setSuggestOpen(true); }}
                    />
                    {suggestOpen && suggestions.length > 0 && (
                      <ul className="collab-suggestions" role="listbox">
                        {suggestions.map((m) => (
                          <li key={m.userId}>
                            <button
                              type="button"
                              role="option"
                              aria-selected="false"
                              data-action="collab-suggestion"
                              onMouseDown={(e) => e.preventDefault()}
                              onClick={() => { setInviteInput(m.email || m.username || ''); setSuggestOpen(false); }}
                            >
                              <strong>{memberDisplay(m)}</strong>
                              <small>{m.email || m.username}</small>
                            </button>
                          </li>
                        ))}
                      </ul>
                    )}
                  </div>
                  <select value={inviteRole} aria-label={t('members.role')} data-field="collab-role" onChange={(e) => setInviteRole(e.target.value)}>
                    {collaboratorRoles.map((r) => <option key={r} value={r}>{t(collabRoleLabelKey[r])}</option>)}
                  </select>
                  <button type="button" className="button-primary" data-action="collab-invite" disabled={inviting} onClick={() => void submitInvite()}>
                    {inviting ? t('common.loading') : t('collab.inviteButton')}
                  </button>
                </div>
                {isExternalEmail && (
                  <div className="collab-external-hint" role="note">
                    <span>{personalTenant ? t('collab.personalTenantHint') : t('collab.externalEmailHint')}</span>
                    {!personalTenant && isOrgAdmin && (
                      <button type="button" className="button-ghost" data-action="collab-go-org-invite" onClick={() => goOrgInvite(trimmedEmail)}>
                        {t('collab.goOrgInvite')}
                      </button>
                    )}
                  </div>
                )}
              </div>
            )}

            {loading ? (
              <p className="cell-sub">{t('common.loading')}</p>
            ) : collaborators.length === 0 ? (
              <p className="cell-sub">{t('collab.emptyCollaborators')}</p>
            ) : (
              <ul className="drawer-list">
                {collaborators.map((c) => (
                  <li key={c.userId} className="drawer-item collab-row">
                    <div className="drawer-item-main">
                      <strong>{c.fullName || c.username || c.email || c.userId}</strong>
                      <small className="cell-sub">{c.email || c.userId}</small>
                    </div>
                    {canEdit ? (
                      <div className="row-actions">
                        <select value={c.role} aria-label={t('members.colRole')} onChange={(e) => void changeRole(c.userId, e.target.value)}>
                          {collaboratorRoles.map((r) => <option key={r} value={r}>{t(collabRoleLabelKey[r])}</option>)}
                        </select>
                        <button type="button" className="button-ghost danger" onClick={() => void onRemove(c)}>{t('common.remove')}</button>
                      </div>
                    ) : (
                      <span className="role-pill">{t(collabRoleLabelKey[c.role] ?? roleKey.ROLE_VIEWER)}</span>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </section>

          <section className="collab-section">
            <h3>{t('collab.shareLinksTitle')}</h3>
            <p className="cell-sub">{t('collab.shareLinksHint')}</p>
            {canEdit && (
              <div className="collab-share-form">
                <div className="form-row">
                  <label>
                    {t('collab.accessMode')}
                    <select value={accessMode} onChange={(e) => setAccessMode(e.target.value as 'view_only' | 'view_and_comment')}>
                      <option value="view_only">{t('collab.accessViewOnly')}</option>
                      <option value="view_and_comment">{t('collab.accessViewComment')}</option>
                    </select>
                  </label>
                  <label>
                    {t('collab.expiresIn')}
                    <select value={expiresInDays} onChange={(e) => setExpiresInDays(e.target.value)}>
                      <option value="7">{t('collab.expire7d')}</option>
                      <option value="30">{t('collab.expire30d')}</option>
                      <option value="0">{t('collab.expireNever')}</option>
                    </select>
                  </label>
                </div>
                <div className="collab-share-create-row">
                  <input
                    type="text"
                    value={sharePassword}
                    placeholder={t('collab.passwordOptional')}
                    aria-label={t('collab.passwordOptional')}
                    onChange={(e) => setSharePassword(e.target.value)}
                  />
                  <button type="button" className="button-primary" data-action="collab-create-share" disabled={creatingLink} onClick={() => void createLink()}>
                    <Icon name="plus" size={14} />
                    {creatingLink ? t('common.loading') : t('collab.createLink')}
                  </button>
                </div>
              </div>
            )}
            {links.length === 0 ? (
              <p className="cell-sub">{t('collab.noLinks')}</p>
            ) : (
              <ul className="drawer-list">
                {links.map((l) => (
                  <li key={l.id} className={`drawer-item collab-link-item${l.revoked ? ' is-revoked' : ''}`}>
                    <div className="drawer-item-main">
                      <strong>{l.accessMode === 'view_and_comment' ? t('collab.accessViewComment') : t('collab.accessViewOnly')}{l.passwordProtected ? ` · ${t('collab.hasPassword')}` : ''}</strong>
                      <small className="cell-sub mono-id">{shareUrl(l.url)}</small>
                      <small className="cell-sub">
                        {l.revoked
                          ? t('collab.linkRevoked')
                          : l.expiresAt
                            ? t('collab.linkExpiresAt', { time: new Date(l.expiresAt).toLocaleString() })
                            : t('collab.expireNever')}
                      </small>
                    </div>
                    {!l.revoked && (
                      <div className="row-actions">
                        <button type="button" className="button-ghost" onClick={() => void copyLink(l.url)}>{t('collab.copyLink')}</button>
                        {canEdit && (
                          <button type="button" className="button-ghost danger" onClick={() => void revokeLink(l)}>{t('common.revoke')}</button>
                        )}
                      </div>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </section>
        </aside>
      </div>
      {confirmDialogEl}
    </>
  );
}
