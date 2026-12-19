import { useCallback, useEffect, useRef, useState } from 'react';
import {
  createVoiceClone,
  deleteVoiceClone,
  listVoiceClones,
  previewVoiceClone,
  renameVoiceClone,
  type ClientIdentity,
  type VoiceClone
} from '../api';
import { describeApiError } from '../apiError';
import { useDialogA11y } from '../a11y';
import { useConfirmDialog } from '../components/ConfirmDialog';
import { useI18n } from '../i18n';
import type { Translate } from './projectEditor/model';

const SAMPLE_MIN_SEC = 3;
const SAMPLE_MAX_SEC = 30;
const SAMPLE_MAX_BYTES = 10 << 20;
const DEFAULT_QUOTA = 5;
const PREVIEW_TEXT_ZH = '你好，这是用我的声音生成的讲解语音。';
const PREVIEW_TEXT_EN = 'Hello, this is a sample narration in my own voice.';

type WizardStep = 1 | 2 | 3 | 4;

/**
 * 我的音色（声音克隆）设置页。
 *
 * 与原型一致的四步向导：样本 → 参考文本 → 命名授权 → 生成试听。
 * 授权勾选不可默认、不可跳过；样本先做本地校验（时长/大小/格式），
 * 再以 multipart 上传；试听用一次性 Blob，URL 由本组件创建与释放。
 */
export function SettingsVoiceClones({ identity }: { identity: ClientIdentity }) {
  const { t, lang } = useI18n();
  const confirmDialog = useConfirmDialog();
  const [clones, setClones] = useState<VoiceClone[]>([]);
  const [quota, setQuota] = useState(DEFAULT_QUOTA);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [wizardOpen, setWizardOpen] = useState(false);
  const [previewId, setPreviewId] = useState('');
  const previewURLs = useRef<string[]>([]);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const data = await listVoiceClones(identity);
      setClones(data.clones ?? []);
      setQuota(data.quota ?? DEFAULT_QUOTA);
    } catch (err) {
      setError(describeApiError(err, t('voiceclone.loadFailed'), t));
    } finally {
      setLoading(false);
    }
  }, [identity, t]);

  useEffect(() => {
    void load();
  }, [load]);

  // 组件卸载时释放所有试听 Blob URL，避免内存泄漏。
  useEffect(() => {
    return () => {
      previewURLs.current.forEach((url) => URL.revokeObjectURL(url));
      previewURLs.current = [];
    };
  }, []);

  const playPreview = async (clone: VoiceClone) => {
    setPreviewId(clone.id);
    setError('');
    try {
      const result = await previewVoiceClone(identity, clone.id, {
        text: lang === 'zh' ? PREVIEW_TEXT_ZH : PREVIEW_TEXT_EN,
        language: lang === 'zh' ? 'zh-CN' : 'en-US'
      });
      const url = URL.createObjectURL(result.blob);
      previewURLs.current.push(url);
      const audio = new Audio(url);
      void audio.play().catch(() => {
        setNotice(t('voiceclone.previewPlayBlocked'));
      });
    } catch (err) {
      setError(describeApiError(err, t('voiceclone.previewFailed'), t));
    } finally {
      setPreviewId('');
    }
  };

  const onDelete = async (clone: VoiceClone) => {
    const ok = await confirmDialog.ask({
      kind: 'confirm',
      titleKey: 'voiceclone.deleteTitle',
      messageKey: 'voiceclone.deleteConfirm',
      messageValues: { name: clone.name, count: String(clone.usageCount) },
      confirmKey: 'common.delete',
      danger: true
    });
    if (!ok) return;
    setError('');
    try {
      await deleteVoiceClone(identity, clone.id);
      setNotice(t('voiceclone.deleted'));
      void load();
    } catch (err) {
      setError(describeApiError(err, t('voiceclone.deleteFailed'), t));
    }
  };

  const onRename = async (clone: VoiceClone) => {
    const name = window.prompt(t('voiceclone.renamePrompt'), clone.name);
    if (!name || !name.trim()) return;
    setError('');
    try {
      await renameVoiceClone(identity, clone.id, { name: name.trim(), note: clone.note });
      setNotice(t('voiceclone.renamed'));
      void load();
    } catch (err) {
      setError(describeApiError(err, t('voiceclone.renameFailed'), t));
    }
  };

  const quotaReached = clones.length >= quota;

  return (
    <div className="page-stack">
      <section className="page-header-row">
        <div>
          <span className="eyebrow">{t('voiceclone.eyebrow')}</span>
          <h1>{t('voiceclone.title')}</h1>
          <small className="page-sub">{t('voiceclone.subtitle')}</small>
        </div>
        <div className="page-actions">
          <button
            type="button"
            className="button-primary"
            disabled={quotaReached}
            title={quotaReached ? t('voiceclone.quotaReached') : ''}
            onClick={() => setWizardOpen(true)}
          >
            {t('voiceclone.new')}
          </button>
          <button type="button" onClick={() => void load()}>{t('common.refresh')}</button>
        </div>
      </section>

      {error && <p className="form-error" role="alert">{error}</p>}
      {notice && <p className="floating-notice" role="status" aria-live="polite">{notice}</p>}

      <section className="quota-bar">
        <div className="quota-icon"><svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><rect x="9" y="2" width="6" height="12" rx="3" /><path d="M5 10a7 7 0 0 0 14 0M12 17v5M8 22h8" /></svg></div>
        <div className="quota-text">
          <strong>{clones.length} / {quota}</strong> {t('voiceclone.quotaUsed')}
          <small>{t('voiceclone.quotaHint')}</small>
        </div>
      </section>

      {loading ? (
        <p className="empty-state">{t('common.loading')}</p>
      ) : clones.length === 0 ? (
        <section className="panel">
          <p className="empty-state">{t('voiceclone.empty')}</p>
        </section>
      ) : (
        <div className="voiceclone-grid">
          {clones.map((clone) => (
            <article key={clone.id} className="vcard">
              <div className="vcard-top">
                <div className="vcard-avatar"><svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><rect x="9" y="2" width="6" height="12" rx="3" /><path d="M5 10a7 7 0 0 0 14 0M12 17v5M8 22h8" /></svg></div>
                <div className="vcard-id">
                  <div className="vcard-name">{clone.name} <span className="clone-tag">{t('voiceclone.cloneTag')}</span></div>
                  <small className="cell-sub">{clone.note || t('voiceclone.noNote')} · {formatDate(clone.createdAt)}</small>
                </div>
                <span className={`clone-status ${clone.status}`}>{t(`voiceclone.status.${clone.status}`)}</span>
              </div>
              <div className="vcard-meta-row">
                <span>{t('voiceclone.model')}: {clone.model || t('voiceclone.defaultModel')}</span>
                <span>{t('voiceclone.usage', { count: clone.usageCount })}</span>
              </div>
              <div className="row-actions">
                <button type="button" disabled={previewId === clone.id} onClick={() => void playPreview(clone)}>
                  {previewId === clone.id ? t('voiceclone.previewing') : t('voiceclone.preview')}
                </button>
                <button type="button" onClick={() => void onRename(clone)}>{t('common.edit')}</button>
                <button type="button" className="danger" onClick={() => void onDelete(clone)}>{t('common.delete')}</button>
              </div>
            </article>
          ))}
        </div>
      )}

      {wizardOpen && (
        <CloneWizard
          identity={identity}
          t={t}
          lang={lang}
          quota={quota}
          onClose={() => setWizardOpen(false)}
          onCreated={() => {
            setWizardOpen(false);
            setNotice(t('voiceclone.created'));
            void load();
          }}
        />
      )}
      {confirmDialog.dialog}
    </div>
  );
}

function formatDate(iso: string): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleDateString();
}

/* ---------------- 克隆向导 ---------------- */

type WizardProps = {
  identity: ClientIdentity;
  t: Translate;
  lang: 'zh' | 'en';
  quota: number;
  onClose: () => void;
  onCreated: () => void;
};

function CloneWizard({ identity, t, lang, quota, onClose, onCreated }: WizardProps) {
  const dialogRef = useDialogA11y<HTMLDivElement>(onClose);
  const [step, setStep] = useState<WizardStep>(1);
  const [method, setMethod] = useState<'record' | 'upload'>('record');
  const [sample, setSample] = useState<File | null>(null);
  const [sampleSec, setSampleSec] = useState(0);
  const [sampleError, setSampleError] = useState('');
  const [refText, setRefText] = useState(lang === 'zh' ? '你好，这是我录制的一段声音样本，希望它能准确还原我的发音和语气。' : 'Hello, this is a voice sample I recorded to capture my pronunciation and tone.');
  const [name, setName] = useState(t('voiceclone.defaultName'));
  const [note, setNote] = useState('');
  const [consent1, setConsent1] = useState(false);
  const [consent2, setConsent2] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  // 录音相关
  const [recording, setRecording] = useState(false);
  const mediaRecorder = useRef<MediaRecorder | null>(null);
  const chunks = useRef<Blob[]>([]);
  const recTimer = useRef<number | null>(null);
  // 已录制秒数：onstop 回调在 startRecording 时创建，读取 state 会拿到旧闭包值（恒为 0），
  // 因此真实时长用 ref 实时累计，渲染显示再同步到 state。
  const elapsedRef = useRef(0);

  useEffect(() => {
    return () => {
      if (recTimer.current) window.clearInterval(recTimer.current);
      if (mediaRecorder.current && mediaRecorder.current.state !== 'inactive') mediaRecorder.current.stop();
    };
  }, []);

  const acceptSample = (file: File, seconds?: number) => {
    setSampleError('');
    if (file.size > SAMPLE_MAX_BYTES) {
      setSampleError(t('voiceclone.sampleTooLarge'));
      setSample(null);
      return;
    }
    const ext = (file.name.split('.').pop() ?? '').toLowerCase();
    if (!['wav', 'mp3', 'm4a', 'webm', 'ogg'].includes(ext)) {
      setSampleError(t('voiceclone.sampleFormat'));
      setSample(null);
      return;
    }
    setSample(file);
    setSampleSec(seconds ?? 0);
  };

  const startRecording = async () => {
    setError('');
    // 非安全上下文（HTTP 且非 localhost）下浏览器不提供 mediaDevices。
    if (!navigator.mediaDevices?.getUserMedia || typeof MediaRecorder === 'undefined') {
      setError(t('voiceclone.micUnsupported'));
      return;
    }
    try {
      const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
      // 各浏览器支持容器不同（Chrome/Firefox: webm/ogg，Safari: mp4），
      // 不传 mimeType 让浏览器选默认，文件名按实际类型决定。
      const recorder = new MediaRecorder(stream);
      chunks.current = [];
      recorder.ondataavailable = (e) => {
        if (e.data.size > 0) chunks.current.push(e.data);
      };
      recorder.onstop = () => {
        stream.getTracks().forEach((track) => track.stop());
        const seconds = elapsedRef.current;
        if (seconds < SAMPLE_MIN_SEC) {
          setSample(null);
          setSampleSec(seconds);
          setSampleError(t('voiceclone.sampleTooShort', { min: SAMPLE_MIN_SEC }));
          return;
        }
        const mime = recorder.mimeType || chunks.current[0]?.type || 'audio/webm';
        const blob = new Blob(chunks.current, { type: mime });
        const ext = mime.includes('mp4') ? 'm4a' : mime.includes('ogg') ? 'ogg' : 'webm';
        const file = new File([blob], `sample.${ext}`, { type: blob.type });
        acceptSample(file, seconds);
      };
      recorder.start();
      mediaRecorder.current = recorder;
      setRecording(true);
      setSampleSec(0);
      elapsedRef.current = 0;
      recTimer.current = window.setInterval(() => {
        elapsedRef.current = Math.min(elapsedRef.current + 1, SAMPLE_MAX_SEC);
        setSampleSec(elapsedRef.current);
        if (elapsedRef.current >= SAMPLE_MAX_SEC) stopRecording();
      }, 1000);
    } catch (err: unknown) {
      // 不再把所有失败都说成「权限被拒」：设备缺失/被占用/策略拦截对应不同指引。
      const name = err instanceof DOMException ? err.name : '';
      if (name === 'NotFoundError' || name === 'DevicesNotFoundError' || name === 'OverconstrainedError') {
        setError(t('voiceclone.micNotFound'));
      } else if (name === 'NotReadableError' || name === 'TrackStartError' || name === 'AbortError') {
        setError(t('voiceclone.micBusy'));
      } else {
        setError(t('voiceclone.micDenied'));
      }
    }
  };

  const stopRecording = () => {
    if (recTimer.current) {
      window.clearInterval(recTimer.current);
      recTimer.current = null;
    }
    if (mediaRecorder.current && mediaRecorder.current.state !== 'inactive') {
      mediaRecorder.current.stop();
    }
    setRecording(false);
  };

  const onFilePicked = (files: FileList | null) => {
    const file = files?.[0];
    if (file) acceptSample(file);
  };

  const sampleValid = Boolean(sample) && !sampleError && (method === 'upload' || sampleSec >= SAMPLE_MIN_SEC);
  const refValid = refText.trim().length >= 5 && refText.trim().length <= 200;
  const canNext =
    step === 1 ? sampleValid :
    step === 2 ? refValid :
    step === 3 ? consent1 && consent2 && name.trim().length > 0 : true;

  const submit = async () => {
    if (!sample) return;
    setBusy(true);
    setError('');
    try {
      await createVoiceClone(identity, {
        name: name.trim(),
        note: note.trim(),
        refText: refText.trim(),
        sample
      });
      onCreated();
    } catch (err) {
      setError(describeApiError(err, t('voiceclone.createFailed'), t));
      setBusy(false);
    }
  };

  const next = () => {
    if (step === 3) {
      // 进入生成步：用真实 API 创建音色；成功后向导直接关闭回到列表。
      void submit();
      return;
    }
    if (step < 4) setStep((step + 1) as WizardStep);
  };

  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label={t('voiceclone.wizardTitle')} ref={dialogRef}>
      <section className="modal-card clone-wizard">
        <header>
          <div>
            <span className="eyebrow">{t('voiceclone.eyebrow')}</span>
            <h2>{t('voiceclone.wizardTitle')}</h2>
          </div>
          <button type="button" onClick={onClose} aria-label={t('common.close')}>×</button>
        </header>

        <ol className="wizard-steps" aria-label={t('voiceclone.steps')}>
          {[1, 2, 3].map((n) => (
            <li key={n} className={n < step ? 'done' : n === step ? 'current' : ''}>
              <span>{n}</span>
              {t(`voiceclone.step${n}`)}
            </li>
          ))}
        </ol>

        <div className="wizard-body">
          {step === 1 && (
            <div className="wizard-step">
              <div className="segmented">
                <button type="button" className={method === 'record' ? 'active' : ''} onClick={() => setMethod('record')}>{t('voiceclone.record')}</button>
                <button type="button" className={method === 'upload' ? 'active' : ''} onClick={() => { stopRecording(); setMethod('upload'); }}>{t('voiceclone.upload')}</button>
              </div>
              {method === 'record' ? (
                <div className="recorder">
                  <div className={`recorder-wave ${recording ? 'active' : ''}`} aria-hidden="true">
                    {Array.from({ length: 24 }, (_, i) => <i key={i} style={{ height: `${8 + ((i * 7) % 22)}px` }} />)}
                  </div>
                  <div className="recorder-time">00:{String(sampleSec).padStart(2, '0')}</div>
                  <small>{t('voiceclone.recordHint', { min: SAMPLE_MIN_SEC, max: SAMPLE_MAX_SEC })}</small>
                  <button
                    type="button"
                    className={`rec-btn ${recording ? 'stopping' : ''}`}
                    onClick={() => (recording ? stopRecording() : void startRecording())}
                    aria-label={recording ? t('voiceclone.stop') : t('voiceclone.startRecord')}
                  >
                    {recording ? '■' : '●'}
                  </button>
                  {sample && !recording && <p className="form-success" role="status">{t('voiceclone.sampleReady', { sec: sampleSec })}</p>}
                  {sampleError && <p className="form-error" role="alert">{sampleError}</p>}
                </div>
              ) : (
                <div>
                  <label className="dropzone">
                    <svg viewBox="0 0 24 24" width="28" height="28" fill="none" stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round"><path d="M12 16V4M7 9l5-5 5 5" /><path d="M4 16v3a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-3" /></svg>
                    <span>{t('voiceclone.dropHint')}</span>
                    <small>{t('voiceclone.dropFormats')}</small>
                    <input type="file" accept="audio/*" onChange={(e) => onFilePicked(e.currentTarget.files)} />
                  </label>
                  {sample && <p className="form-success" role="status">{sample.name} · {(sample.size / 1024).toFixed(0)} KB</p>}
                  {sampleError && <p className="form-error" role="alert">{sampleError}</p>}
                </div>
              )}
            </div>
          )}

          {step === 2 && (
            <div className="wizard-step">
              <label className="field-label">
                {t('voiceclone.refTextLabel')}
                <textarea rows={5} value={refText} onChange={(e) => setRefText(e.currentTarget.value)} placeholder={t('voiceclone.refTextPlaceholder')} />
              </label>
              <div className="counter">{refText.trim().length} / 200</div>
              <p className="form-hint">{t('voiceclone.refTextHint')}</p>
              {!refValid && <p className="form-error" role="alert">{t('voiceclone.refTextInvalid')}</p>}
            </div>
          )}

          {step === 3 && (
            <div className="wizard-step">
              <label className="field-label">
                {t('voiceclone.nameLabel')}
                <input type="text" value={name} maxLength={20} onChange={(e) => setName(e.currentTarget.value)} />
              </label>
              <label className="field-label">
                {t('voiceclone.noteLabel')}
                <input type="text" value={note} maxLength={80} onChange={(e) => setNote(e.currentTarget.value)} placeholder={t('voiceclone.notePlaceholder')} />
              </label>
              <div className="consent-block">
                <label className="check-row">
                  <input type="checkbox" checked={consent1} onChange={(e) => setConsent1(e.currentTarget.checked)} />
                  <span><strong>{t('voiceclone.consent1')}</strong></span>
                </label>
                <label className="check-row">
                  <input type="checkbox" checked={consent2} onChange={(e) => setConsent2(e.currentTarget.checked)} />
                  <span>{t('voiceclone.consent2')}</span>
                </label>
              </div>
              <p className="form-hint">{t('voiceclone.quotaNote', { quota })}</p>
            </div>
          )}
        </div>

        {error && <p className="form-error wizard-error" role="alert">{error}</p>}

        <footer className="wizard-foot">
          <button type="button" className="button-ghost" onClick={onClose}>{t('common.cancel')}</button>
          <div className="row-actions">
            {step > 1 && <button type="button" onClick={() => setStep((step - 1) as WizardStep)}>{t('common.back')}</button>}
            <button type="button" className="button-primary" disabled={!canNext || busy} onClick={next}>
              {busy ? t('voiceclone.creating') : step === 3 ? t('voiceclone.startClone') : step === 2 ? t('voiceclone.nextName') : t('voiceclone.nextText')}
            </button>
          </div>
        </footer>
      </section>
    </div>
  );
}
