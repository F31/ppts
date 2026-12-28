import { useEffect, useState } from 'react';
import { navigate } from '../router';
import { useDialogA11y } from '../a11y';
import { useI18n } from '../i18n';

export function NavigationGuardDialog() {
  const { t } = useI18n();
  const [blocked, setBlocked] = useState<{ to: string; message: string } | null>(null);
  const dialogRef = useDialogA11y<HTMLDivElement>(() => setBlocked(null), Boolean(blocked));

  useEffect(() => {
    const onBlocked = (e: Event) => {
      const detail = (e as CustomEvent<{ to?: string; message?: string }>).detail;
      if (detail?.to && detail?.message) setBlocked({ to: detail.to, message: detail.message });
    };
    window.addEventListener('ppts:navigation-blocked', onBlocked);
    return () => window.removeEventListener('ppts:navigation-blocked', onBlocked);
  }, []);

  if (!blocked) return null;
  return (
    <div className="modal-backdrop" role="presentation" onClick={() => setBlocked(null)}>
      <div
        className="modal-card confirm-dialog-card"
        role="alertdialog"
        aria-modal="true"
        aria-label={t('editor.unsavedDialogTitle')}
        data-testid="navigation-guard-dialog"
        onClick={(e) => e.stopPropagation()}
        ref={dialogRef}
      >
        <header><h2>{t('editor.unsavedDialogTitle')}</h2></header>
        <p>{blocked.message}</p>
        <div className="draft-actions form-actions-right">
          <button type="button" className="button-ghost" onClick={() => setBlocked(null)}>{t('common.cancel')}</button>
          <button
            type="button"
            className="button-primary"
            data-action="confirm-guarded-navigation"
            onClick={() => {
              const target = blocked.to;
              setBlocked(null);
              navigate(target, { bypassGuard: true });
            }}
          >
            {t('editor.unsavedLeaveAction')}
          </button>
        </div>
      </div>
    </div>
  );
}
