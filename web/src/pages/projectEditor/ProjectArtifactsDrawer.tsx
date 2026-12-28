import { useCallback, useEffect, useState } from 'react';
import { getProjectArtifacts, type ClientIdentity, type ProjectArtifact } from '../../api';
import { useDialogA11y } from '../../a11y';
import { downloadArtifactById } from '../../artifactDownload';
import { describeApiError } from '../../apiError';
import { ArtifactPreviewModal } from '../../components/ArtifactPreviewModal';
import { useI18n } from '../../i18n';

type Props = {
  open: boolean;
  onClose: () => void;
  identity: ClientIdentity;
  projectId: string;
};

function formatBytes(n: number): string {
  const b = Number(n) || 0;
  if (b >= 1024 * 1024) return `${(b / 1024 / 1024).toFixed(1)} MB`;
  if (b >= 1024) return `${(b / 1024).toFixed(1)} KB`;
  return `${b} B`;
}

function canInlinePreview(a: ProjectArtifact): boolean {
  if (a.format === 'srt' || a.format === 'vtt') return false;
  if (a.format === 'mp4') return a.downloadable;
  return a.previewable !== false;
}

// ProjectArtifactsDrawer 项目内成品抽屉：不依赖 owner 专属的跨项目 /library，
// 项目内协作者与只读成员均可查看历史导出并直接下载或内嵌预览。
export function ProjectArtifactsDrawer({ open, onClose, identity, projectId }: Props) {
  const { t } = useI18n();
  const dialogRef = useDialogA11y<HTMLElement>(onClose, open);
  const [items, setItems] = useState<ProjectArtifact[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [actionError, setActionError] = useState('');
  const [downloadingId, setDownloadingId] = useState<string | null>(null);
  const [preview, setPreview] = useState<ProjectArtifact | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    setLoading(true);
    setError('');
    getProjectArtifacts(identity, projectId)
      .then((res) => {
        if (cancelled) return;
        const sorted = [...(res.artifacts ?? [])].sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt));
        setItems(sorted);
      })
      .catch((err) => {
        if (!cancelled) setError(describeApiError(err, t('library.loadFailed'), t));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, identity, projectId, reloadKey, t]);

  const onDownload = useCallback(async (a: ProjectArtifact) => {
    setDownloadingId(a.id);
    setActionError('');
    try {
      await downloadArtifactById(identity, a.id, a.format);
    } catch (err) {
      setActionError(describeApiError(err, t('library.downloadFailed'), t));
    } finally {
      setDownloadingId(null);
    }
  }, [identity, t]);

  const formatLabel = (f: ProjectArtifact['format']) => {
    switch (f) {
      case 'mp4': return t('artifacts.formatMp4');
      case 'srt': return t('artifacts.formatSrt');
      case 'vtt': return t('artifacts.formatVtt');
      case 'web_project': return t('artifacts.formatWebProject');
      case 'html_bundle': return t('artifacts.formatHtmlBundle');
      case 'html_single': return t('artifacts.formatHtmlSingle');
    }
  };

  if (!open) return null;
  return (
    <>
      <div className="drawer-backdrop" role="presentation" onClick={onClose}>
        <aside
          className="drawer-card"
          role="dialog"
          aria-modal="true"
          aria-label={t('projectArtifacts.title')}
          onClick={(e) => e.stopPropagation()}
          ref={dialogRef}
        >
          <header className="drawer-head">
            <div>
              <h2>{t('projectArtifacts.title')}</h2>
              <small className="cell-sub">{t('projectArtifacts.subtitle')}</small>
            </div>
            <button type="button" onClick={onClose} aria-label={t('common.close')}>{t('common.close')}</button>
          </header>
          {loading && <p className="cell-sub">{t('common.loading')}</p>}
          {error && (
            <div className="load-failure" role="alert">
              <p className="form-error">{error}</p>
              <button type="button" className="button-ghost" onClick={() => setReloadKey((k) => k + 1)}>{t('common.retry')}</button>
            </div>
          )}
          {!loading && !error && items.length === 0 && <p className="empty-state">{t('projectArtifacts.empty')}</p>}
          {actionError && <p className="form-error" role="alert">{actionError}</p>}
          <ul className="drawer-list project-artifacts-list">
            {items.map((a) => (
              <li key={a.id} className="drawer-item project-artifact-item">
                <div className="drawer-item-main">
                  <strong>{formatLabel(a.format)}</strong>
                  <small className="cell-sub">
                    {new Date(a.createdAt).toLocaleString()} · {formatBytes(a.sizeBytes)}{a.durationMs > 0 ? ` · ${Math.round(a.durationMs / 1000)}s` : ''}
                  </small>
                </div>
                <div className="row-actions">
                  {canInlinePreview(a) && (
                    <button type="button" className="button-ghost" onClick={() => setPreview(a)}>{t('library.preview')}</button>
                  )}
                  <button
                    type="button"
                    className="button-primary"
                    disabled={!a.downloadable || downloadingId === a.id}
                    onClick={() => void onDownload(a)}
                  >
                    {downloadingId === a.id ? t('common.loading') : t('artifacts.download')}
                  </button>
                </div>
              </li>
            ))}
          </ul>
        </aside>
      </div>
      {preview && (
        <ArtifactPreviewModal
          identity={identity}
          artifactId={preview.id}
          format={preview.format}
          title={formatLabel(preview.format)}
          onClose={() => setPreview(null)}
        />
      )}
    </>
  );
}
