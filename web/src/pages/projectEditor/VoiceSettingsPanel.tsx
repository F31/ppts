import type { VoiceClone, VoiceModel } from '../../api';
import type { ProbeId, Translate } from './model';
import { Icon } from '../../components/Icon';
import './voiceSettingsPanel.css';

// 语速档位：与后端 narration 允许的区间一致，改动要同步服务端校验。
const VOICE_RATE_OPTIONS = [75, 90, 100, 110, 125, 150];

/** 试听态：只描述"界面要显示什么"，生命周期仍由 useVoicePreview 负责。 */
export type VoicePreviewState = {
  loading: boolean;
  url: string;
  error: string;
  /** 实际合成所用模型（可能被网关改写），用于"你听到的是哪个模型"。 */
  model: string;
  durationMs: number;
};

export type VoiceSettingsPanelProps = {
  t: Translate;
  models: VoiceModel[];
  /** 当前用户的克隆音色；在音色下拉里以「我的音色」分组展示。 */
  clones?: VoiceClone[];
  /** 点击「管理我的音色」跳转设置页。 */
  onManageClones?: () => void;
  /** 草稿值：改完点「配音」才保存，试听也用这一档。 */
  draftModel: string;
  draftVoice: string;
  draftRate: number;
  genMode: 'incremental' | 'full';
  includeHiddenPages: boolean;
  /** 隐藏页总数与"隐藏页里已有讲稿的页数"（决定提示文案）。 */
  hiddenPageCount: number;
  hiddenScriptCount: number;
  scriptReadyCount: number;
  staleCount: number;
  staleLoading: boolean;
  preview: VoicePreviewState;
  probeErrors: Partial<Record<ProbeId, string>>;
  saveError: string;
  saving: boolean;
  canEdit: boolean;
  onClose: () => void;
  onSelectModel: (name: string) => void;
  onVoiceChange: (voice: string) => void;
  onRateChange: (ratePercent: number) => void;
  onGenModeChange: (mode: 'incremental' | 'full') => void;
  onToggleHiddenPages: (checked: boolean) => void;
  onPreview: () => void;
  onRetryStale: () => void;
  onRetryProbes: () => void;
  onSubmit: () => void;
};

/** 音色显示名：网关返回的是 `provider:voice` 形式，用户只需要后段。 */
export function voiceDisplayName(voice: string): string {
  const raw = voice.trim();
  const suffix = raw.includes(':') ? raw.split(':').pop() || raw : raw;
  return suffix || raw;
}

/**
 * 语音属性面板（内嵌于讲稿栏「配音」Tab）：纯展示组件。
 *
 * 草稿值与"保存语音配置"在 useVoiceDraft，试听在 useVoicePreview，
 * 配音流水线留在编辑器——本组件只负责把这几份状态画出来并发事件。
 */
export function VoiceSettingsPanel(props: VoiceSettingsPanelProps) {
  const { t, models, draftModel, draftVoice, draftRate, preview, probeErrors } = props;
  const voices = models.find((model) => model.name === draftModel)?.voices ?? [];
  // 声音克隆：系统音色与我的音色分组展示；开关模型时草稿音色若失效由调用方回落。
  const clones = props.clones ?? [];
  const cloneMap = new Map(clones.map((c) => [c.id, c.name]));
  const systemVoices = voices.filter((v) => !v.startsWith('clone:'));
  const cloneVoices = voices.filter((v) => v.startsWith('clone:'));

  return (
    <section className="properties-drawer inline voice-inline" aria-label={t('editor.properties')}>
        <div className="voice-props-body">
          <div className="voice-summary-strip">
            <span className="voice-avatar" aria-hidden="true">{voiceDisplayName(draftVoice || draftModel || 'V').slice(0, 1).toUpperCase()}</span>
            <div className="voice-summary-text">
              <strong>{voiceDisplayName(draftVoice) || t('editor.voice')}</strong>
              <span>{models.find((m) => m.name === draftModel)?.model || draftModel || '—'}</span>
            </div>
            <span className="voice-rate-pill">{draftRate}%</span>
          </div>

          <section className="panel nested voice-card">
            <div className="voice-card-head"><Icon name="mic" size={15} /><strong>{t('editor.tabVoice')}</strong></div>
            <div className="voice-grid-2">
              <label className="field-label">
                {t('editor.voiceModel')}
                <select value={draftModel} onChange={(e) => props.onSelectModel(e.currentTarget.value)} disabled={models.length === 0}>
                  {models.length === 0 && (
                    <option value="">{probeErrors.voiceModels ? t('err.unavailable') : t('editor.voiceModelEmpty')}</option>
                  )}
                  {models.map((model) => (
                    <option key={model.name} value={model.name}>
                      {model.model || model.name}
                      {model.isDefault ? ` · ${t('editor.voiceModelDefault')}` : ''}
                    </option>
                  ))}
                </select>
              </label>

              <label className="field-label">
                {t('editor.voice')}
                <select value={draftVoice} onChange={(e) => props.onVoiceChange(e.currentTarget.value)} disabled={voices.length === 0}>
                  {systemVoices.map((voice) => (
                    <option key={voice} value={voice}>
                      {voiceDisplayName(voice)}
                    </option>
                  ))}
                  {cloneVoices.length > 0 && (
                    <optgroup label={t('editor.voiceGroupClones')}>
                      {cloneVoices.map((voice) => (
                        <option key={voice} value={voice}>
                          {cloneMap.get(voice) ?? voiceDisplayName(voice)}
                        </option>
                      ))}
                    </optgroup>
                  )}
                </select>
                {props.onManageClones && (
                  <button type="button" className="voice-manage-link" onClick={props.onManageClones}>
                    {t('editor.voiceManageClones')}
                  </button>
                )}
              </label>
            </div>
            {!probeErrors.voiceModels && models.length === 0 && <p className="narration-note">{t('editor.voiceModelEmpty')}</p>}
            {models.length > 0 && <p className="narration-note">{t('editor.voiceModelNote')}</p>}
          </section>

          <section className="panel nested voice-card">
            <div className="voice-card-head"><Icon name="play" size={13} /><strong>{t('editor.voicePreview')}</strong></div>
            <div className="voice-preview">
              <button
                type="button"
                className="button-ghost voice-preview-btn"
                disabled={!draftVoice || preview.loading || !props.canEdit}
                onClick={props.onPreview}
              >
                <Icon name="play" size={12} />
                {preview.loading ? t('editor.voicePreviewLoading') : t('editor.voicePreview')}
              </button>
              {preview.url && <audio controls autoPlay src={preview.url} aria-label={t('editor.voicePreview')} />}
              {preview.model && <p className="narration-note">{t('editor.voicePreviewModel', { model: preview.model })}</p>}
              {preview.durationMs > 0 && (
                <p className="narration-note">
                  {t('editor.voicePreviewDuration', { seconds: (preview.durationMs / 1000).toFixed(1) })}
                </p>
              )}
              {preview.error && <p className="form-error" role="alert">{preview.error}</p>}
            </div>
          </section>

          <section className="panel nested voice-card">
            <div className="voice-card-head"><Icon name="sliders" size={15} /><strong>{t('editor.properties')}</strong></div>
            <div className="voice-grid-2">
              <label className="field-label">
                {t('editor.rate', { percent: draftRate })}
                <select value={draftRate} onChange={(e) => props.onRateChange(Number(e.currentTarget.value))}>
                  {VOICE_RATE_OPTIONS.map((rate) => (
                    <option key={rate} value={rate}>
                      {rate === 100 ? t('editor.rateStandard') : `${rate}%`}
                    </option>
                  ))}
                </select>
              </label>
              <label className="field-label">
                {t('editor.voiceGenerateMode')}
                <select
                  value={props.genMode}
                  onChange={(e) => props.onGenModeChange(e.currentTarget.value as 'incremental' | 'full')}
                >
                  <option value="incremental">{t('editor.voiceModeIncremental')}</option>
                  <option value="full">{t('editor.voiceModeFull')}</option>
                </select>
              </label>
            </div>

            <label className="field-check voice-hidden-check">
              <input
                type="checkbox"
                checked={props.includeHiddenPages}
                onChange={(e) => props.onToggleHiddenPages(e.currentTarget.checked)}
              />
              {t('editor.includeHiddenPages', { count: props.hiddenPageCount })}
            </label>

            <div className="voice-status-note">
              {probeErrors.voiceStale ? (
                <div className="load-failure" role="alert">
                  <p className="form-error">{probeErrors.voiceStale}</p>
                  <button type="button" className="button-ghost" onClick={props.onRetryStale}>
                    {t('common.retry')}
                  </button>
                </div>
              ) : (
                <p className="narration-note">
                  {props.staleLoading
                    ? t('editor.voiceStaleLoading')
                    : props.genMode === 'full'
                      ? t('editor.voiceFullHint', { total: props.scriptReadyCount })
                      : t('editor.voiceStaleHint', { stale: props.staleCount, total: props.scriptReadyCount })}
                </p>
              )}
              {!props.includeHiddenPages && props.hiddenScriptCount > 0 && (
                <p className="narration-note">{t('editor.hiddenPagesSkipped', { count: props.hiddenScriptCount })}</p>
              )}
            </div>

            {(probeErrors.voiceModels || probeErrors.voiceSettings) && (
              <div className="load-failure load-failure-stack" role="alert">
                {probeErrors.voiceModels && <p className="form-error">{probeErrors.voiceModels}</p>}
                {probeErrors.voiceSettings && <p className="form-error">{probeErrors.voiceSettings}</p>}
                <button type="button" className="button-ghost" onClick={props.onRetryProbes}>
                  {t('common.retry')}
                </button>
              </div>
            )}
            {props.saveError && <p className="form-error" role="alert">{props.saveError}</p>}
          </section>

          <div className="draft-actions voice-actions">
            <button type="button" className="primary button-primary" disabled={props.saving || !props.canEdit} onClick={props.onSubmit}>
              {props.saving ? t('editor.saving') : t('editor.voiceSubmit')}
            </button>
            <button type="button" className="button-ghost" onClick={props.onClose}>
              {t('common.cancel')}
            </button>
          </div>
          {!props.canEdit && <p className="perm-hint">{t('perm.needEditorExport')}</p>}
        </div>
    </section>
  );
}
