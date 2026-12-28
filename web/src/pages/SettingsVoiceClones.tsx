import { useCallback, useEffect, useRef, useState } from 'react';
import {
  createVoiceClone,
  deleteVoiceClone,
  listVoiceClones,
  previewVoiceClone,
  renameVoiceClone,
  transcribeVoiceSample,
  type ClientIdentity,
  type VoiceClone,
  type VoiceCloneCapability
} from '../api';
import { ConnectError } from '../api';
import { describeApiError } from '../apiError';
import { useConfirmDialog } from '../components/ConfirmDialog';
import { useI18n } from '../i18n';
import { Icon } from '../components/Icon';
import { navigate } from '../router';
import { prepareCloneSample } from '../voiceSampleAudio';
import type { Translate } from './projectEditor/model';

const SAMPLE_MIN_SEC = 3;
const SAMPLE_MAX_SEC = 30;
const SAMPLE_MAX_BYTES = 10 << 20;
// 录音波形的柱子数量与静息高度：录音时用真实的麦克风频谱驱动每根柱子的高度。
const WAVE_BAR_COUNT = 24;
const waveRestHeight = (i: number) => 8 + ((i * 7) % 18);
const DEFAULT_QUOTA = 5;
const PREVIEW_TEXT_ZH = '你好，这是用我的声音生成的讲解语音。';
const PREVIEW_TEXT_EN = 'Hello, this is a sample narration in my own voice.';

type WizardStep = 1 | 2;

/**
 * 我的音色（声音克隆）设置页。
 *
 * 与原型一致的四步向导：样本 → 参考文本 → 命名授权 → 生成试听。
 * 授权勾选不可默认、不可跳过；样本先做本地校验（时长/大小/格式），
 * 再以 multipart 上传；试听用一次性 Blob，URL 由本组件创建与释放。
 */
export function SettingsVoiceClones({ identity, embedded = false }: { identity: ClientIdentity; embedded?: boolean }) {
  const { t, lang } = useI18n();
  const confirmDialog = useConfirmDialog();
  const [clones, setClones] = useState<VoiceClone[]>([]);
  const [quota, setQuota] = useState(DEFAULT_QUOTA);
  const [capability, setCapability] = useState<VoiceCloneCapability | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [wizardOpen, setWizardOpen] = useState(false);
  const [previewLoadingId, setPreviewLoadingId] = useState('');
  const [playingId, setPlayingId] = useState('');
  const previewURLs = useRef<string[]>([]);
  const previewAudioRef = useRef<HTMLAudioElement | null>(null);
  const previewSeqRef = useRef(0);

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      const data = await listVoiceClones(identity);
      setClones(data.clones ?? []);
      setQuota(data.quota ?? DEFAULT_QUOTA);
      setCapability(data.capability ?? null);
    } catch (err) {
      setError(describeApiError(err, t('voiceclone.loadFailed'), t));
    } finally {
      setLoading(false);
    }
  }, [identity, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const stopPreviewAudio = useCallback(() => {
    const audio = previewAudioRef.current;
    if (audio) {
      audio.onended = null;
      audio.onerror = null;
      audio.pause();
      try {
        audio.currentTime = 0;
      } catch {
        // 某些浏览器在音频未就绪时设置 currentTime 会抛错，忽略即可。
      }
      previewAudioRef.current = null;
    }
    setPlayingId('');
  }, []);

  // 组件卸载时停掉试听并释放所有 Blob URL，避免音频继续播放或内存泄漏。
  useEffect(() => {
    return () => {
      previewSeqRef.current += 1;
      stopPreviewAudio();
      previewURLs.current.forEach((url) => URL.revokeObjectURL(url));
      previewURLs.current = [];
    };
  }, [stopPreviewAudio]);

  // playPreview 生成试听样音并播放：播放期间卡片按钮显示「播放中」状态图标，
  // 播放结束（onended / 出错）或再次点击时恢复初始状态。
  const playPreview = async (clone: VoiceClone) => {
    if (playingId === clone.id) {
      previewSeqRef.current += 1;
      stopPreviewAudio();
      return;
    }
    stopPreviewAudio();
    const seq = ++previewSeqRef.current;
    setPreviewLoadingId(clone.id);
    setError('');
    try {
      const result = await previewVoiceClone(identity, clone.id, {
        text: lang === 'zh' ? PREVIEW_TEXT_ZH : PREVIEW_TEXT_EN,
        language: lang === 'zh' ? 'zh-CN' : 'en-US'
      });
      if (seq !== previewSeqRef.current) return;
      const url = URL.createObjectURL(result.blob);
      previewURLs.current.push(url);
      const audio = new Audio(url);
      previewAudioRef.current = audio;
      const finish = () => {
        if (previewAudioRef.current === audio) {
          previewAudioRef.current = null;
          setPlayingId('');
        }
      };
      audio.onended = finish;
      audio.onerror = finish;
      setPlayingId(clone.id);
      try {
        await audio.play();
      } catch {
        if (previewAudioRef.current === audio) {
          previewAudioRef.current = null;
          setPlayingId('');
          setNotice(t('voiceclone.previewPlayBlocked'));
        }
      }
    } catch (err) {
      if (seq === previewSeqRef.current) {
        const code = err instanceof ConnectError ? err.code : '';
        setError(code === 'clone_gateway_unavailable'
          ? t('voiceclone.cloneGatewayUnavailable')
          : describeApiError(err, t('voiceclone.previewFailed'), t));
      }
    } finally {
      if (seq === previewSeqRef.current) setPreviewLoadingId('');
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

  if (wizardOpen) {
    return (
      <div className="page-stack">
        <CloneWizard
          identity={identity}
          t={t}
          quota={quota}
          capability={capability}
          onClose={() => setWizardOpen(false)}
          onCreated={() => {
            setWizardOpen(false);
            setNotice(t('voiceclone.created'));
            void load();
          }}
        />
        {confirmDialog.dialog}
      </div>
    );
  }

  return (
    <div className="page-stack">
      <section className={`page-header-row${embedded ? ' voice-embedded-bar' : ''}`}>
        {embedded ? (
          <div>
            <strong>{t('voiceclone.title')}</strong>
            <p>{t('voiceclone.subtitle')}</p>
          </div>
        ) : (
          <div>
            <span className="eyebrow">{t('voiceclone.eyebrow')}</span>
            <h1>{t('voiceclone.title')}</h1>
            <small className="page-sub">{t('voiceclone.subtitle')}</small>
          </div>
        )}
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
          <button type="button" className="button-ghost" onClick={() => void load()}>{t('common.refresh')}</button>
        </div>
      </section>

      {error && <p className="form-error" role="alert">{error}</p>}
      {notice && <p className="floating-notice" role="status" aria-live="polite">{notice}</p>}

      {capability && !capability.supported && (
        <div className="service-banner unavailable" role="alert">
          <strong>{t('voiceclone.unsupportedTitle')}</strong>
          <span>{t('voiceclone.unsupportedHint')}</span>
          <button type="button" className="voice-manage-link" onClick={() => navigate('/settings/models')}>
            {t('voiceclone.goModelServices')}
          </button>
        </div>
      )}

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
          {clones.map((clone) => {
            const previewing = previewLoadingId === clone.id;
            const playing = playingId === clone.id;
            return (
            <article key={clone.id} className="vcard">
              <div className="vcard-top">
                <div className="vcard-avatar vcard-avatar-letter">{clone.name.trim().slice(0, 1) || 'V'}</div>
                <div className="vcard-id">
                  <div className="vcard-name">{clone.name} <span className="clone-tag">{t('voiceclone.cloneTag')}</span></div>
                  <small className="cell-sub">{clone.note || t('voiceclone.noNote')} · {formatDate(clone.createdAt)}</small>
                </div>
                <span className={`clone-status ${clone.status}`}>{t(`voiceclone.status.${clone.status}`)}</span>
              </div>
              <div className="vcard-meta-row">
                <span>{t('voiceclone.model')}: {clone.model || t('voiceclone.defaultModel')}</span>
                {clone.gatewayName && <span>{t('voiceclone.gatewayMeta', { name: clone.gatewayName })}</span>}
                <span>{t('voiceclone.usage', { count: clone.usageCount })}</span>
              </div>
              <div className="vcard-quote" title={clone.refText}>“{clone.refText || clone.note || t('voiceclone.noNote')}”</div>
              <div className="row-actions vcard-foot-actions">
                <button
                  type="button"
                  className={`voiceclone-preview${playing ? ' playing' : ''}${previewing ? ' loading' : ''}`}
                  disabled={previewing}
                  aria-busy={previewing}
                  aria-label={previewing ? t('voiceclone.previewing') : playing ? t('voiceclone.stopPreview') : t('voiceclone.preview')}
                  title={playing ? t('voiceclone.stopPreview') : t('voiceclone.preview')}
                  onClick={() => void playPreview(clone)}
                >
                  {previewing ? (
                    <span className="voiceclone-preview-spinner" aria-hidden="true" />
                  ) : playing ? (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="currentColor" aria-hidden="true"><rect x="6" y="5" width="4" height="14" rx="1.2" /><rect x="14" y="5" width="4" height="14" rx="1.2" /></svg>
                  ) : (
                    <svg viewBox="0 0 24 24" width="14" height="14" fill="currentColor" aria-hidden="true"><path d="M8 5.5v13a.8.8 0 0 0 1.22.68l10.4-6.5a.8.8 0 0 0 0-1.36L9.22 4.82A.8.8 0 0 0 8 5.5Z" /></svg>
                  )}
                  <span>{previewing ? t('voiceclone.previewing') : playing ? t('voiceclone.playing') : t('voiceclone.preview')}</span>
                </button>
                <div className="vcard-secondary-actions">
                  <button type="button" className="button-ghost" onClick={() => void onRename(clone)}>{t('common.edit')}</button>
                  <button type="button" className="button-ghost vcard-delete" onClick={() => void onDelete(clone)}>{t('common.delete')}</button>
                </div>
              </div>
            </article>
            );
          })}
        </div>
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
  quota: number;
  capability: VoiceCloneCapability | null;
  onClose: () => void;
  onCreated: () => void;
};

function CloneWizard({ identity, t, quota, capability, onClose, onCreated }: WizardProps) {
  const cloneSupported = capability?.supported !== false;
  // 克隆网关由管理面按协议能力下发；旧后端没有 gateways 字段时沿用默认网关解析。
  const gatewayChoices = capability?.gateways ?? [];
  const [gatewayName, setGatewayName] = useState(
    () => gatewayChoices.find((gw) => gw.isDefault)?.name ?? gatewayChoices[0]?.name ?? ''
  );
  useEffect(() => {
    if (gatewayChoices.length === 0) return;
    setGatewayName((current) => (current && gatewayChoices.some((gw) => gw.name === current)
      ? current
      : gatewayChoices.find((gw) => gw.isDefault)?.name ?? gatewayChoices[0].name));
  }, [capability]);
  const gatewayReady = gatewayChoices.length === 0 || gatewayName.length > 0;
  const [step, setStep] = useState<WizardStep>(1);
  const [method, setMethod] = useState<'record' | 'upload'>('record');
  const [sample, setSample] = useState<File | null>(null);
  const [sampleSec, setSampleSec] = useState(0);
  const [sampleError, setSampleError] = useState('');
  // 自动语音识别（ASR）：样本就绪后自动转写参考文本，失败时保留手动编辑。
  const [transcribing, setTranscribing] = useState(false);
  const [asrError, setAsrError] = useState('');
  const [asrDone, setAsrDone] = useState(false);
  // asrNeedsConfig 标记失败原因是否为「ASR 网关未配置 / 鉴权未通过」，
  // 此时在错误旁边额外给出直达模型服务的入口。
  const [asrNeedsConfig, setAsrNeedsConfig] = useState(false);
  const asrSeqRef = useRef(0);
  // 参考文本只由语音识别结果或用户手动输入填充，不再预置示例句，避免被误认为识别结果。
  const [refText, setRefText] = useState('');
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

  // 录完后的样本回放：Blob URL 在样本替换/组件卸载时释放。
  const [sampleUrl, setSampleUrl] = useState('');
  const sampleUrlRef = useRef('');
  const setSamplePreview = (file: File | null) => {
    if (sampleUrlRef.current) URL.revokeObjectURL(sampleUrlRef.current);
    if (!file) {
      sampleUrlRef.current = '';
      setSampleUrl('');
      return;
    }
    const url = URL.createObjectURL(file);
    sampleUrlRef.current = url;
    setSampleUrl(url);
  };

  // 实时波形：Web Audio 分析麦克风频谱，逐帧直接写 DOM 高度（不经 React 重渲染）。
  const waveRef = useRef<HTMLDivElement | null>(null);
  const streamRef = useRef<MediaStream | null>(null);
  const audioCtxRef = useRef<AudioContext | null>(null);
  const rafRef = useRef<number | null>(null);

  const stopWaveLoop = () => {
    if (rafRef.current != null) {
      window.cancelAnimationFrame(rafRef.current);
      rafRef.current = null;
    }
    const ctx = audioCtxRef.current;
    audioCtxRef.current = null;
    if (ctx) {
      try {
        void ctx.close();
      } catch {
        // 某些旧浏览器 close 可能抛错，忽略即可。
      }
    }
  };

  const resetWaveBars = () => {
    const bars = waveRef.current?.children;
    if (!bars) return;
    for (let i = 0; i < bars.length; i++) {
      const el = bars[i] as HTMLElement;
      el.style.height = `${waveRestHeight(i)}px`;
      el.style.opacity = '';
    }
  };

  const startWaveLoop = (stream: MediaStream) => {
    const AudioCtor =
      window.AudioContext ??
      (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
    if (!AudioCtor) return;
    try {
      const ctx = new AudioCtor();
      if (ctx.state === 'suspended') void ctx.resume();
      const source = ctx.createMediaStreamSource(stream);
      const analyser = ctx.createAnalyser();
      analyser.fftSize = 512;
      analyser.smoothingTimeConstant = 0.7;
      analyser.minDecibels = -85;
      analyser.maxDecibels = -20;
      source.connect(analyser);
      audioCtxRef.current = ctx;

      const data = new Uint8Array(analyser.frequencyBinCount);
      const levels = Array.from({ length: WAVE_BAR_COUNT }, () => 0);
      // 人声能量主要在约 4 kHz 以下；fftSize=512 时映射前 60 个频点（约 0–5.5 kHz）。
      const binSpan = 60;
      const tick = () => {
        const bars = waveRef.current?.children;
        if (!bars || bars.length === 0) {
          rafRef.current = window.requestAnimationFrame(tick);
          return;
        }
        analyser.getByteFrequencyData(data);
        for (let i = 0; i < bars.length; i++) {
          const start = Math.min(data.length - 1, 1 + Math.floor((i / bars.length) * binSpan));
          const end = Math.min(
            data.length,
            Math.max(start + 1, 1 + Math.floor(((i + 1) / bars.length) * binSpan))
          );
          let sum = 0;
          for (let b = start; b < end; b++) sum += data[b];
          const raw = Math.min(1, sum / (end - start) / 190);
          // 轻噪声门：接近静音时落到基线，避免底噪让柱子乱跳。
          const target = raw < 0.06 ? 0 : Math.min(1, Math.pow(raw, 0.8));
          levels[i] += (target - levels[i]) * 0.4;
          const el = bars[i] as HTMLElement;
          el.style.height = `${8 + Math.round(levels[i] * 52)}px`;
          el.style.opacity = String(0.4 + levels[i] * 0.6);
        }
        rafRef.current = window.requestAnimationFrame(tick);
      };
      rafRef.current = window.requestAnimationFrame(tick);
    } catch {
      // Web Audio 不可用时退化为静态波形，不影响录音与回放。
    }
  };

  useEffect(() => {
    return () => {
      if (recTimer.current) window.clearInterval(recTimer.current);
      if (mediaRecorder.current) {
        mediaRecorder.current.onstop = null;
        if (mediaRecorder.current.state !== 'inactive') mediaRecorder.current.stop();
      }
      streamRef.current?.getTracks().forEach((track) => track.stop());
      if (rafRef.current != null) window.cancelAnimationFrame(rafRef.current);
      const ctx = audioCtxRef.current;
      if (ctx) {
        try {
          void ctx.close();
        } catch {
          // ignore
        }
      }
      if (sampleUrlRef.current) URL.revokeObjectURL(sampleUrlRef.current);
    };
  }, []);

  const invalidateAsr = () => {
    asrSeqRef.current += 1;
    setTranscribing(false);
    setAsrError('');
    setAsrDone(false);
    setAsrNeedsConfig(false);
    setRefText('');
  };

  // runTranscribe 调后端自动语音识别填参考文本；seq 防止旧请求覆盖新样本的结果。
  const runTranscribe = async (file: File) => {
    const seq = ++asrSeqRef.current;
    setTranscribing(true);
    setAsrError('');
    setAsrDone(false);
    setAsrNeedsConfig(false);
    try {
      const text = await transcribeVoiceSample(identity, file);
      if (seq !== asrSeqRef.current) return;
      if (text) {
        setRefText(text);
        setAsrDone(true);
      } else {
        setAsrError(t('voiceclone.asrEmpty'));
      }
    } catch (err) {
      if (seq !== asrSeqRef.current) return;
      // 按错误码给出可操作提示，不暴露技术细节：
      //   asr_auth_failed    上游 401/403，ASR 网关 API Key 失效 → 去模型服务更新密钥；
      //   asr_not_configured 没有可用 ASR 网关 → 去模型服务配置；
      //   asr_failed         其它上游/识别失败 → 手动填写或重试。
      const code = err instanceof ConnectError ? err.code : '';
      if (code === 'asr_auth_failed' || code === 'asr_not_configured') {
        setAsrNeedsConfig(true);
        setAsrError(t(code === 'asr_auth_failed' ? 'voiceclone.asrAuthFailed' : 'voiceclone.asrNotConfigured'));
      } else if (code === 'asr_failed') {
        setAsrError(t('voiceclone.asrFailed'));
      } else {
        setAsrError(describeApiError(err, t('voiceclone.asrFailed'), t));
      }
    } finally {
      if (seq === asrSeqRef.current) setTranscribing(false);
    }
  };

  const acceptSample = (file: File, seconds?: number) => {
    setSampleError('');
    if (file.size > SAMPLE_MAX_BYTES) {
      setSampleError(t('voiceclone.sampleTooLarge'));
      setSample(null);
      setSamplePreview(null);
      invalidateAsr();
      return;
    }
    const ext = (file.name.split('.').pop() ?? '').toLowerCase();
    if (!['wav', 'mp3', 'm4a', 'webm', 'ogg'].includes(ext)) {
      setSampleError(t('voiceclone.sampleFormat'));
      setSample(null);
      setSamplePreview(null);
      invalidateAsr();
      return;
    }
    setSample(file);
    setSamplePreview(file);
    setSampleSec(seconds ?? 0);
    setRefText('');
    void runTranscribe(file);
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
      streamRef.current = stream;
      // 重新录制时清掉上一段样本与回放地址，避免旧样本残留。
      setSample(null);
      setSamplePreview(null);
      invalidateAsr();
      resetWaveBars();
      // 各浏览器支持容器不同（Chrome/Firefox: webm/ogg，Safari: mp4），
      // 不传 mimeType 让浏览器选默认，文件名按实际类型决定。
      const recorder = new MediaRecorder(stream);
      chunks.current = [];
      recorder.ondataavailable = (e) => {
        if (e.data.size > 0) chunks.current.push(e.data);
      };
      recorder.onstop = () => {
        stream.getTracks().forEach((track) => track.stop());
        streamRef.current = null;
        stopWaveLoop();
        const seconds = elapsedRef.current;
        if (seconds < SAMPLE_MIN_SEC) {
          setSample(null);
          setSamplePreview(null);
          invalidateAsr();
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
      startWaveLoop(stream);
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
    stopWaveLoop();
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
    step === 1 ? sampleValid && refValid && !transcribing :
    step === 2 ? cloneSupported && gatewayReady && consent1 && consent2 && name.trim().length > 0 : true;

  const submit = async () => {
    if (!sample) return;
    setBusy(true);
    setError('');
    try {
      // 浏览器录制产物多为 webm/ogg/m4a，上游克隆接口只收 wav/mp3/pcm/opus：
      // 提交前统一转成 16 kHz 单声道 WAV，避免 400 "Only wav/mp3/pcm/opus are supported."。
      let uploadSample: File;
      try {
        uploadSample = await prepareCloneSample(sample);
      } catch {
        setError(t('voiceclone.sampleConvertFailed'));
        setBusy(false);
        return;
      }
      await createVoiceClone(identity, {
        name: name.trim(),
        note: note.trim(),
        refText: refText.trim(),
        gateway: gatewayName || undefined,
        sample: uploadSample
      });
      onCreated();
    } catch (err) {
      const code = err instanceof ConnectError ? err.code : '';
      if (code === 'clone_unsupported') {
        setError(t('voiceclone.unsupported'));
      } else if (code === 'clone_gateway_unavailable') {
        setError(t('voiceclone.cloneGatewayUnavailable'));
      } else if (code === 'clone_upload_failed') {
        const detail = err instanceof Error ? err.message : '';
        setError(detail ? t('voiceclone.uploadFailed', { message: detail }) : t('voiceclone.uploadFailedGeneric'));
      } else {
        setError(describeApiError(err, t('voiceclone.createFailed'), t));
      }
      setBusy(false);
    }
  };

  const next = () => {
    if (step === 2) {
      // 创建音色；成功后向导直接关闭回到列表。
      void submit();
      return;
    }
    setStep(2);
  };

  const stepsAndFooter = (
    <>
        <ol className="wizard-steps" aria-label={t('voiceclone.steps')}>
          {[1, 2].map((n) => (
            <li key={n} className={n < step ? 'done' : n === step ? 'current' : ''}>
              <span>{n}</span>
              {t(`voiceclone.step${n}`)}
            </li>
          ))}
        </ol>

        <div className="wizard-body">
          {!cloneSupported && (
            <div className="service-banner unavailable" role="alert">
              <strong>{t('voiceclone.unsupportedTitle')}</strong>
              <span>{t('voiceclone.unsupportedHint')}</span>
              <button type="button" className="voice-manage-link" onClick={() => navigate('/settings/models')}>
                {t('voiceclone.goModelServices')}
              </button>
            </div>
          )}
          {step === 1 && (
            <div className="wizard-step">
              <div className="segmented">
                <button type="button" className={method === 'record' ? 'active' : ''} onClick={() => setMethod('record')}>{t('voiceclone.record')}</button>
                <button type="button" className={method === 'upload' ? 'active' : ''} onClick={() => { stopRecording(); setMethod('upload'); }}>{t('voiceclone.upload')}</button>
              </div>
              {method === 'record' ? (
                <div className="recorder">
                  <div ref={waveRef} className={`recorder-wave ${recording ? 'active' : ''}`} aria-hidden="true">
                    {Array.from({ length: WAVE_BAR_COUNT }, (_, i) => <i key={i} style={{ height: `${waveRestHeight(i)}px` }} />)}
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
                  {sample && !recording && (
                    <>
                      <p className="form-success" role="status">{t('voiceclone.sampleReady', { sec: sampleSec })}</p>
                      {sampleUrl && (
                        <div className="sample-playback">
                          <span className="sample-playback-label">{t('voiceclone.playbackLabel')}</span>
                          <audio controls preload="metadata" src={sampleUrl} />
                        </div>
                      )}
                    </>
                  )}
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
                  {sample && (
                    <>
                      <p className="form-success" role="status">{sample.name} · {(sample.size / 1024).toFixed(0)} KB</p>
                      {sampleUrl && (
                        <div className="sample-playback">
                          <span className="sample-playback-label">{t('voiceclone.playbackLabel')}</span>
                          <audio controls preload="metadata" src={sampleUrl} />
                        </div>
                      )}
                    </>
                  )}
                  {sampleError && <p className="form-error" role="alert">{sampleError}</p>}
                </div>
              )}
              <div className="clone-ref-field">
                <label className="field-label">
                  {t('voiceclone.refTextLabel')}
                  <textarea rows={3} value={refText} onChange={(e) => setRefText(e.currentTarget.value)} placeholder={t('voiceclone.refTextPlaceholder')} />
                </label>
                <div className="clone-ref-meta">
                  {transcribing ? (
                    <span className="form-hint asr-pending" role="status">{t('voiceclone.asrTranscribing')}</span>
                  ) : asrError ? (
                    <span className="form-error" role="alert">
                      {asrError}
                      {sample && (
                        <button type="button" className="voice-manage-link asr-retry" onClick={() => void runTranscribe(sample)}>
                          {t('voiceclone.asrRetry')}
                        </button>
                      )}
                      {asrNeedsConfig && (
                        <button type="button" className="voice-manage-link asr-config" onClick={() => navigate('/settings/models')}>
                          {t('voiceclone.goModelServices')}
                        </button>
                      )}
                    </span>
                  ) : asrDone ? (
                    <span className="form-hint asr-ok" role="status">{t('voiceclone.asrDone')}</span>
                  ) : (
                    <span className="form-hint">{t('voiceclone.refTextHint')}</span>
                  )}
                  <span className="counter">{refText.trim().length} / 200</span>
                </div>
                {sample && !refValid && <p className="form-error" role="alert">{t('voiceclone.refTextInvalid')}</p>}
              </div>
            </div>
          )}

          {step === 2 && (
            <div className="wizard-step">
              {cloneSupported && gatewayChoices.length > 0 && (
                <label className="field-label">
                  {t('voiceclone.cloneGatewayLabel')}
                  <select value={gatewayName} onChange={(e) => setGatewayName(e.currentTarget.value)}>
                    {gatewayChoices.map((gw) => (
                      <option key={gw.name} value={gw.name}>
                        {gw.name}
                        {gw.isDefault ? ` · ${t('gateway.default')}` : ''}
                      </option>
                    ))}
                  </select>
                  <span className="form-hint">{t('voiceclone.cloneGatewayHint')}</span>
                </label>
              )}
              {cloneSupported && capability?.gateways && gatewayChoices.length === 0 && (
                <p className="form-hint">{t('voiceclone.cloneGatewayEmpty')}</p>
              )}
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
              {busy ? t('voiceclone.creating') : step === 2 ? t('voiceclone.startClone') : t('voiceclone.nextName')}
            </button>
          </div>
        </footer>
    </>
  );

  return (
    <div className="clone-wizard-page page-stack">
        <div className="clone-inline-top">
          <button type="button" className="mg-back-btn" onClick={onClose} aria-label={t('common.cancel')}>
            <Icon name="arrow-left" size={18} />
          </button>
          <div>
            <div className="mg-breadcrumb">
              <button type="button" onClick={onClose}>{t('voiceclone.title')}</button>
              <span>/</span>
              <strong>{t('voiceclone.wizardTitle')}</strong>
            </div>
            <h2>{t('voiceclone.wizardTitle')}</h2>
            <p>{t('voiceclone.subtitle')}</p>
          </div>
        </div>

        <div className="clone-inline-grid">
          <section className="panel clone-wizard clone-wizard-inline">
            {stepsAndFooter}
          </section>

          <aside className="clone-live-card" aria-label={t('voiceclone.livePreview')}>
            <span className="clone-live-label">{t('voiceclone.livePreview')}</span>
            <div className="clone-live-avatar">{name.trim().slice(0, 1) || 'V'}</div>
            <h3>{name || t('voiceclone.defaultName')}</h3>
            <p className="clone-live-note">{note || (gatewayName ? gatewayName : t('voiceclone.noNote'))}</p>
            <div className="clone-live-tags">
              <span>{method === 'record' ? t('voiceclone.record') : t('voiceclone.upload')}</span>
              <span>{sampleSec}s</span>
              {gatewayName && <span>{gatewayName}</span>}
            </div>
            <div className={`clone-live-wave${recording || transcribing ? ' active' : ''}`} aria-hidden="true">
              {Array.from({ length: 28 }, (_, i) => <i key={i} style={{ height: `${10 + ((i * 17) % 26)}px` }} />)}
            </div>
            {sampleUrl ? (
              <audio className="clone-live-audio" controls preload="metadata" src={sampleUrl} />
            ) : (
              <div className="clone-live-waiting">{t('voiceclone.liveWaiting')}</div>
            )}
            <div className="clone-live-quote" title={refText}>“{refText || t('voiceclone.refTextPlaceholder')}”</div>
            <ul className="clone-live-checks">
              <li className={sampleValid ? 'done' : ''}><Icon name={sampleValid ? 'check' : 'clock'} size={13} />{t('voiceclone.checkSample')}</li>
              <li className={refValid ? 'done' : ''}><Icon name={refValid ? 'check' : 'clock'} size={13} />{t('voiceclone.checkRef')}</li>
              <li className={consent1 && consent2 ? 'done' : ''}><Icon name={consent1 && consent2 ? 'check' : 'clock'} size={13} />{t('voiceclone.checkConsent')}</li>
            </ul>
          </aside>
        </div>
    </div>
  );
}

