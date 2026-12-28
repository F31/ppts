import { useCallback, useEffect, useState } from 'react';
import { createDownload, getArtifactManifest, type ClientIdentity } from '../api';
import { useDialogA11y } from '../a11y';
import { describeApiError } from '../apiError';
import { useI18n } from '../i18n';
import type { PlaybackManifest } from '../types';
import { Player } from '../Player';

type Props = {
  identity: ClientIdentity;
  artifactId: string;
  format: string;
  title?: string;
  onClose: () => void;
};

// ArtifactPreviewModal 与成品库预览口径一致：MP4 用签名 URL 直接 <video> 播放；
// 其他格式读取该成品绑定的时间轴清单交给 <Player>，保证预览与下载的是同一版内容。
export function ArtifactPreviewModal({ identity, artifactId, format, title, onClose }: Props) {
  const { t } = useI18n();
  const dialogRef = useDialogA11y<HTMLElement>(onClose);
  const [url, setUrl] = useState('');
  const [manifest, setManifest] = useState<PlaybackManifest | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [reloadKey, setReloadKey] = useState(0);

  const isVideo = format === 'mp4' || format === 'ARTIFACT_FORMAT_MP4';

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    setUrl('');
    setManifest(null);
    const load = isVideo
      ? createDownload(identity, artifactId, 3600).then((d) => ({ url: d.signedUrl, manifest: null }))
      : getArtifactManifest(identity, artifactId).then((m) => ({ url: '', manifest: m }));
    load
      .then((res) => {
        if (cancelled) return;
        if (res.manifest) setManifest(res.manifest);
        else setUrl(res.url);
      })
      .catch((err) => {
        if (!cancelled) setError(describeApiError(err, t('library.previewFailed'), t));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [identity, artifactId, isVideo, reloadKey, t]);

  const stopProp = useCallback((e: React.MouseEvent) => e.stopPropagation(), []);

  return (
    <div className="modal-backdrop" role="presentation" onClick={onClose}>
      <section
        className="modal-card library-preview"
        role="dialog"
        aria-modal="true"
        aria-label={t('library.previewTitle')}
        onClick={stopProp}
        ref={dialogRef}
      >
        <header>
          <div>
            <span className="eyebrow">{t('library.previewEyebrow')}</span>
            <h2>{title || t('library.previewTitle')}</h2>
          </div>
          <button type="button" onClick={onClose}>{t('common.close')}</button>
        </header>
        {loading && <p className="empty-state">{t('common.loading')}</p>}
        {!loading && error && (
          <div className="load-failure" role="alert">
            <p className="form-error">{error}</p>
            <button type="button" className="button-ghost" onClick={() => setReloadKey((k) => k + 1)}>{t('common.retry')}</button>
          </div>
        )}
        {!loading && !error && isVideo && url && (
          <video className="library-preview-video" src={url} controls playsInline preload="metadata" />
        )}
        {!loading && !error && !isVideo && manifest && (
          <div className="library-preview-player">
            <Player manifest={manifest} embedded />
          </div>
        )}
      </section>
    </div>
  );
}
