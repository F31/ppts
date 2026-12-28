import { useContext, useEffect, useRef, useState } from 'react';
import {
  abortUpload,
  completeUpload,
  createUpload,
  sha256Hex,
  uploadToURL,
  type ClientIdentity,
  type CompletedUpload
} from '../api';
import { useI18n } from '../i18n';
import { SessionContext } from '../session';
import { navigate } from '../router';
import type { Project } from '../types';
import { useDialogA11y } from '../a11y';

// 默认上限与服务器缺省一致；运行时优先使用 /auth/session 下发的 maxUploadBytes。
const DEFAULT_MAX_BYTES = 100 * 1024 * 1024;
// 支持的 OOXML 演示文稿格式：.pptm/.ppsx/.potx 与 .pptx 同构；
// ppts 只读不执行宏，.pptm 的 vbaProject.bin 会被忽略。
const PPTX_MIMES = [
  'application/vnd.openxmlformats-officedocument.presentationml.presentation',
  'application/vnd.ms-powerpoint.presentation.macroEnabled.12',
  'application/vnd.openxmlformats-officedocument.presentationml.slideshow',
  'application/vnd.openxmlformats-officedocument.presentationml.template'
];
const PPTX_ACCEPT = ['.pptx', '.pptm', '.ppsx', '.potx', ...PPTX_MIMES].join(',');

function hasSupportedExtension(name: string): boolean {
  const lower = name.toLowerCase();
  return lower.endsWith('.pptx') || lower.endsWith('.pptm') || lower.endsWith('.ppsx') || lower.endsWith('.potx');
}

type Phase =
  | 'idle'
  | 'hashing'
  | 'session'
  | 'uploading'
  | 'verifying'
  | 'done'
  | 'doneWithWarnings'
  | 'error'
  | 'canceled';

type Props = {
  identity: ClientIdentity;
  project: Project;
  initialFile?: File;
  onClose: () => void;
  onCompleted: (jobId: string) => void;
};

export function ImportDialog({ identity, project, initialFile, onClose, onCompleted }: Props) {
  const { t } = useI18n();
  const sessionCtx = useContext(SessionContext);
  const maxUploadBytes = sessionCtx?.limits?.maxUploadBytes || DEFAULT_MAX_BYTES;
  const mb = maxUploadBytes / (1024 * 1024);
  const maxLabel = Number.isInteger(mb) ? `${mb} MB` : `${mb.toFixed(1)} MB`;
  const dialogRef = useDialogA11y<HTMLDivElement>(onClose);
  const [phase, setPhase] = useState<Phase>('idle');
  const [fileName, setFileName] = useState('');
  const [progress, setProgress] = useState(0);
  const [message, setMessage] = useState('');
  const [result, setResult] = useState<CompletedUpload | null>(null);
  const [dragOver, setDragOver] = useState(false);
  const abortRef = useRef<AbortController | null>(null);

  const busy = phase === 'hashing' || phase === 'session' || phase === 'uploading' || phase === 'verifying';

  const phaseText = (p: Phase): string => {
    switch (p) {
      case 'hashing':
        return t('import.hashing');
      case 'session':
        return t('import.session');
      case 'verifying':
        return t('import.verifying');
      default:
        return t('import.idle');
    }
  };

  const handleFile = async (file: File | null | undefined) => {
    if (!file || busy) return;
    // 格式校验：允许 OOXML 演示文稿（.pptx/.pptm/.ppsx/.potx）。
    const isPptx = hasSupportedExtension(file.name) || PPTX_MIMES.includes(file.type);
    if (!isPptx) {
      setFileName(file.name);
      setPhase('error');
      setMessage(t('import.formatLimit'));
      return;
    }
    // 大小校验。
    if (file.size > maxUploadBytes) {
      setFileName(file.name);
      setPhase('error');
      setMessage(t('import.sizeLimit', { max: maxLabel }));
      return;
    }
    setFileName(file.name);
    setProgress(0);
    setMessage('');
    setResult(null);
    const controller = new AbortController();
    abortRef.current = controller;
    let uploadId = '';
    try {
      setPhase('hashing');
      const hash = await sha256Hex(file);
      setPhase('session');
      const session = await createUpload(identity, project.id, file.name, file.size);
      uploadId = session.uploadId;
      const url = session.signedUploadUrls[0];
      if (!url) throw new Error(t('import.noUrl'));
      setPhase('uploading');
      await uploadToURL(url, file, {
        signal: controller.signal,
        onProgress: (loaded, total) => {
          setProgress(total > 0 ? Math.round((loaded / total) * 100) : 0);
        }
      });
      setProgress(100);
      setPhase('verifying');
      const done = await completeUpload(identity, uploadId, hash, file.size);
      setResult(done);
      setPhase(done.warnings && done.warnings.length ? 'doneWithWarnings' : 'done');
      onCompleted(done.jobId);
    } catch (error) {
      const aborted = controller.signal.aborted || (error instanceof DOMException && error.name === 'AbortError');
      if (aborted) {
        setPhase('canceled');
        setMessage(t('import.canceled'));
      } else {
        setPhase('error');
        setMessage(t('import.failed', { error: error instanceof Error ? error.message : String(error) }));
      }
      if (uploadId) {
        try {
          await abortUpload(identity, uploadId);
        } catch {
          // 中止失败不影响主提示。
        }
      }
    } finally {
      abortRef.current = null;
    }
  };

  const initialStartedRef = useRef(false);
  useEffect(() => {
    if (initialFile && !initialStartedRef.current) {
      initialStartedRef.current = true;
      void handleFile(initialFile);
    }
    // 仅挂载时自动开始一次调用方已选好的文件；后续重试走界面选择。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialFile]);

  const handleCancel = () => {
    abortRef.current?.abort();
  };

  const handleViewTask = () => {
    onClose();
    navigate('/jobs');
  };

  const isDone = phase === 'done' || phase === 'doneWithWarnings';

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label={t('import.aria', { title: project.title })} ref={dialogRef}>
      <section className="modal-card import-modal">
        <header>
          <div>
            <span className="eyebrow">{t('import.eyebrow')}</span>
            <h2>{project.title}</h2>
            <small>{t('import.cloudNote')}</small>
          </div>
          <button type="button" onClick={onClose}>
            {t('common.close')}
          </button>
        </header>

        <label
          className={`upload-entry${dragOver ? ' drag-over' : ''}`}
          onDragOver={(e) => {
            e.preventDefault();
            setDragOver(true);
          }}
          onDragLeave={() => setDragOver(false)}
          onDrop={(e) => {
            e.preventDefault();
            setDragOver(false);
            void handleFile(e.dataTransfer.files?.[0]);
          }}
        >
          <span>{busy ? t('import.busy') : t('import.dragHere')}</span>
          <small className="upload-limit">{t('import.limitHint', { max: maxLabel })}</small>
          <input
            type="file"
            disabled={busy}
            accept={PPTX_ACCEPT}
            onChange={(e) => {
              void handleFile(e.currentTarget.files?.[0]);
              e.currentTarget.value = '';
            }}
          />
        </label>

        {fileName && <p className="upload-note">{t('import.chosen', { name: fileName })}</p>}
        {fileName.toLowerCase().endsWith('.pptm') && (
          <p className="upload-note">{t('import.macroNote')}</p>
        )}

        {phase === 'uploading' && (
          <div
            className="progress"
            role="progressbar"
            aria-valuenow={progress}
            aria-valuemin={0}
            aria-valuemax={100}
          >
            <div className="progress-bar" style={{ width: `${progress}%` }} />
            <span className="progress-label">{t('import.progress', { pct: progress })}</span>
          </div>
        )}

        {isDone ? (
          <div className="report">
            <p className="report-title">{t('import.success')}</p>
            <p className="muted">{t('import.done', { rev: result?.sourceRevisionId ?? '', job: result?.jobId ?? '' })}</p>
            {phase === 'doneWithWarnings' && result?.warnings && result.warnings.length > 0 && (
              <div className="report-list">
                <span className="muted">{t('import.report')}</span>
                <ul>
                  {result.warnings.map((w, i) => (
                    <li key={i}>{w}</li>
                  ))}
                </ul>
              </div>
            )}
            <div className="draft-actions">
              <button type="button" className="primary" onClick={handleViewTask}>
                {t('import.viewTask')}
              </button>
              <button type="button" onClick={onClose}>
                {t('common.close')}
              </button>
            </div>
          </div>
        ) : phase === 'error' || phase === 'canceled' ? (
          <p className={`api-status ${phase === 'error' ? 'error' : ''}`}>
            {message || t('import.failed', { error: '' })}
          </p>
        ) : busy ? (
          <p className="api-status">{message || phaseText(phase)}</p>
        ) : null}

        {phase === 'uploading' && (
          <div className="draft-actions">
            <button type="button" className="button-ghost" onClick={handleCancel}>
              {t('import.cancel')}
            </button>
          </div>
        )}
      </section>
    </div>
  );
}
