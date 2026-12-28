import { useContext, useState } from 'react';
import { createProject, type ClientIdentity } from '../../api';
import { describeApiError } from '../../apiError';
import { useDialogA11y } from '../../a11y';
import { useI18n } from '../../i18n';
import { navigate } from '../../router';
import { SessionContext } from '../../session';
import type { Project } from '../../types';
import { ImportDialog } from '../../components/ImportDialog';
import { Icon } from '../../components/Icon';

const ACCEPT = '.pptx,.pptm,.ppsx,.potx';
const SUPPORTED = /\.(pptx|pptm|ppsx|potx)$/i;

export function ProjectCreateModal({
  identity,
  mode,
  onClose,
  onChanged
}: {
  identity: ClientIdentity;
  mode: 'new' | 'import';
  onClose: () => void;
  onChanged: () => void;
}) {
  const { t } = useI18n();
  const session = useContext(SessionContext);
  const dialogRef = useDialogA11y<HTMLDivElement>(onClose);
  const [name, setName] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const [dragOver, setDragOver] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [createdProject, setCreatedProject] = useState<{ project: Project; file?: File } | null>(null);

  const maxBytes = session?.limits?.maxUploadBytes || 100 * 1024 * 1024;
  const maxMb = Math.round(maxBytes / (1024 * 1024));

  const pickFile = (f: File | undefined) => {
    if (!f) return;
    if (!SUPPORTED.test(f.name)) {
      setError(t('import.formatLimit'));
      return;
    }
    setError('');
    setFile(f);
    setName((current) => current.trim() || f.name.replace(SUPPORTED, ''));
  };

  const submit = async () => {
    if (mode === 'import' && !file) {
      setError(t('createModal.fileRequired'));
      return;
    }
    const title = name.trim() || (file ? file.name.replace(SUPPORTED, '') : '');
    if (!title) {
      setError(t('createModal.nameRequired'));
      return;
    }
    setBusy(true);
    setError('');
    try {
      const project = await createProject(identity, title);
      onChanged();
      if (file) {
        setCreatedProject({ project, file });
        setBusy(false);
        return;
      }
      onClose();
      navigate(`/projects/${project.id}/editor`);
    } catch (err) {
      setError(describeApiError(err, t('projects.createFailed'), t));
      setBusy(false);
    }
  };

  if (createdProject) {
    return (
      <ImportDialog
        identity={identity}
        project={createdProject.project}
        initialFile={createdProject.file}
        onClose={() => { onChanged(); onClose(); }}
        onCompleted={() => onChanged()}
      />
    );
  }

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label={mode === 'import' ? t('createModal.importTitle') : t('createModal.newTitle')} onClick={onClose}>
      <section className="modal-card p-create-modal" onClick={(e) => e.stopPropagation()} ref={dialogRef}>
        <header className="p-modal-head">
          <div>
            <h2>{mode === 'import' ? t('createModal.importTitle') : t('createModal.newTitle')}</h2>
            <p className="p-modal-sub">{t('createModal.subtitle')}</p>
          </div>
          <button type="button" className="p-modal-close" onClick={onClose} aria-label={t('common.close')}>×</button>
        </header>

        <form onSubmit={(e) => { e.preventDefault(); void submit(); }}>
          <label className="p-field">
            <span>{t('createModal.nameLabel')}</span>
            <input
              type="text"
              value={name}
              placeholder={t('createModal.namePlaceholder')}
              autoComplete="off"
              autoFocus
              data-field="project-name"
              onChange={(e) => setName(e.currentTarget.value)}
            />
          </label>

          <div className="p-field">
            <span>{t('createModal.fileLabel')}</span>
            <label
              className={`p-dropzone${dragOver ? ' drag' : ''}`}
              onDragOver={(e) => { e.preventDefault(); setDragOver(true); }}
              onDragLeave={() => setDragOver(false)}
              onDrop={(e) => { e.preventDefault(); setDragOver(false); pickFile(e.dataTransfer.files?.[0]); }}
            >
              <Icon name="upload" size={22} />
              <strong>{t('createModal.dropHint')}</strong>
              <small>{t('createModal.maxSizeHint', { max: maxMb })}</small>
              <input type="file" accept={ACCEPT} onChange={(e) => { pickFile(e.currentTarget.files?.[0]); e.currentTarget.value = ''; }} hidden />
            </label>
            {file && (
              <div className="p-chosen-file">
                <Icon name="file" size={15} />
                <span>{file.name}</span>
                <button type="button" onClick={() => setFile(null)} aria-label={t('common.remove')}>×</button>
              </div>
            )}
          </div>

          {error && <p className="form-error" role="alert">{error}</p>}
          <div className="p-modal-foot">
            <button type="button" className="button-ghost" onClick={onClose} disabled={busy}>{t('common.cancel')}</button>
            <button type="submit" className="button-primary" data-action="submit-create-project" disabled={busy}>
              {busy ? t('projects.creating') : t('createModal.submit')}
            </button>
          </div>
        </form>
      </section>
    </div>
  );
}
