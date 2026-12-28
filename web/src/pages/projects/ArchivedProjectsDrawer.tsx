import { useCallback, useEffect, useState } from 'react';
import { listArchivedProjects, restoreProject, type ArchivedProject, type ClientIdentity } from '../../api';
import { useDialogA11y } from '../../a11y';
import { useI18n } from '../../i18n';

type Props = {
  open: boolean;
  onClose: () => void;
  identity: ClientIdentity;
  onRestored: (title: string) => void;
};

// ArchivedProjectsDrawer 自包含已归档项目的拉取与恢复：把归档列表/busy/错误状态从 Projects 页面主体拆出，
// 错误直接渲染在抽屉内部（不再被抽屉遮罩盖住的页面顶部报错吞掉）。
export function ArchivedProjectsDrawer({ open, onClose, identity, onRestored }: Props) {
  const { t } = useI18n();
  const dialogRef = useDialogA11y<HTMLElement>(onClose, open);
  const [items, setItems] = useState<ArchivedProject[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setBusy(true);
    setError('');
    listArchivedProjects(identity)
      .then((list) => {
        if (!cancelled) setItems(list);
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : t('projects.loadFailed'));
      })
      .finally(() => {
        if (!cancelled) setBusy(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, identity, t]);

  const restore = useCallback(async (p: ArchivedProject) => {
    setBusy(true);
    setError('');
    try {
      await restoreProject(identity, p.id);
      setItems((cur) => cur.filter((x) => x.id !== p.id));
      onRestored(p.title);
    } catch (err) {
      setError(err instanceof Error ? err.message : t('projects.restoreFailed'));
    } finally {
      setBusy(false);
    }
  }, [identity, onRestored, t]);

  if (!open) return null;
  return (
    <div className="drawer-backdrop" role="presentation" onClick={onClose}>
      <aside
        className="drawer-card"
        role="dialog"
        aria-modal="true"
        aria-label={t('projects.archivedTitle')}
        onClick={(e) => e.stopPropagation()}
        ref={dialogRef}
      >
        <header className="drawer-head">
          <h2>{t('projects.archivedTitle')}</h2>
          <button type="button" onClick={onClose} aria-label={t('common.close')}>
            {t('common.close')}
          </button>
        </header>
        {busy && <p className="cell-sub">{t('common.loading')}</p>}
        {error && <p className="form-error" role="alert">{error}</p>}
        {!busy && !error && items.length === 0 && <p className="cell-sub">{t('projects.archivedEmpty')}</p>}
        <ul className="drawer-list">
          {items.map((p) => (
            <li key={p.id} className="drawer-item">
              <div className="drawer-item-main">
                <strong>{p.title}</strong>
                <small className="cell-sub">
                  {t('projects.archivedBy')}: {p.archivedByName || p.archivedByEmail || p.archivedBy || t('common.none')}
                </small>
                <small className="cell-sub">
                  {t('projects.archivedAt')}:{' '}
                  {p.archivedAtUnix ? new Date(p.archivedAtUnix * 1000).toLocaleString() : t('common.none')}
                </small>
              </div>
              <button type="button" className="button-ghost" disabled={busy} onClick={() => void restore(p)}>
                {t('projects.restore')}
              </button>
            </li>
          ))}
        </ul>
      </aside>
    </div>
  );
}
