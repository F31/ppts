import { Player } from '../../Player';
import { StagePlayback } from '../../StagePlayback';
import type { AnimationStagePreview } from '../../animationPreview';
import type { PlaybackManifest } from '../../types';
import { useI18n } from '../../i18n';
import type { SlidesState } from './model';

type Props = {
  activeIndex: number;
  pageCount: number;
  activeSlideID: string;
  slidesMode: SlidesState['mode'];
  slidesMessage?: string;
  notesOpen: boolean;
  onToggleNotes: () => void;
  stageZoom: number;
  onZoomStep: (delta: number) => void;
  stagePreview: AnimationStagePreview | null;
  stageError: string;
  onClearStagePreview: () => void;
  realManifest: PlaybackManifest | null;
  activeStageImageURL?: string;
  activeSlideTitle?: string;
  measuredSeconds?: number;
  onSlideSelect: (slideId: string) => void;
  renderUnavailable: boolean;
  notesSlideID: string;
  slideNotesText: string;
  onNotesChange: (value: string) => void;
  onSaveNotes: () => void;
  notesSaving: boolean;
  notesError: string;
};

// 编辑器主舞台：页眉（页码/备注开关/缩放）+ 画面区（动效预览/播放器/静态页图/空态）+ 备注面板。
// 将舞台渲染从 ProjectEditor 拆出，主文件只保留状态编排与左右栏组合。
export function EditorStagePanel({
  activeIndex,
  pageCount,
  activeSlideID,
  slidesMode,
  slidesMessage,
  notesOpen,
  onToggleNotes,
  stageZoom,
  onZoomStep,
  stagePreview,
  stageError,
  onClearStagePreview,
  realManifest,
  activeStageImageURL,
  activeSlideTitle,
  measuredSeconds,
  onSlideSelect,
  renderUnavailable,
  notesSlideID,
  slideNotesText,
  onNotesChange,
  onSaveNotes,
  notesSaving,
  notesError
}: Props) {
  const { t } = useI18n();
  return (
    <section className="ws-stage" aria-label={t('editor.slidePreview')}>
      <div className="stage-top">
        <span>
          {t('editor.pageOfLabel', { current: activeIndex >= 0 ? activeIndex + 1 : 0, total: pageCount })}
          {measuredSeconds !== undefined && (
            <> · {t('editor.measuredDuration', { seconds: measuredSeconds.toFixed(1) })}</>
          )}
        </span>
        <div className="stage-top-controls">
          {slidesMode === 'real' && activeSlideID && (
            <button type="button" className="ws-notes-toggle" onClick={onToggleNotes} aria-pressed={notesOpen}>
              {t('editor.notesEyebrow')}
            </button>
          )}
          <div className="stage-zoom">
            <button type="button" onClick={() => onZoomStep(-10)} aria-label={t('editor.zoomOut')}>−</button>
            <span>{stageZoom}%</span>
            <button type="button" onClick={() => onZoomStep(10)} aria-label={t('editor.zoomIn')}>+</button>
          </div>
        </div>
      </div>

      <div className="ws-stage-canvas-box">
        <div className="ws-stage-scale" style={{ width: `${stageZoom}%` }}>
          {stagePreview ? (
            <div className="slide-stage-preview">
              <StagePlayback scene={stagePreview.scene} />
              {stageError && <p className="form-error" role="alert">{stageError}</p>}
              <div className="slide-stage-bar">
                <span className="form-hint nowrap-ellipsis">
                  {stagePreview.layers > 0
                    ? t('editor.animationPreviewLayers', { count: stagePreview.layers })
                    : stagePreview.focusNotices.length > 0
                      ? t('editor.animationPreviewGaze')
                      : t('editor.animationPreviewStatic')}
                </span>
                <button type="button" className="button-ghost" onClick={onClearStagePreview}>{t('editor.animationPreviewClose')}</button>
              </div>
            </div>
          ) : realManifest ? (
            <Player
              key={realManifest.timelineKey}
              manifest={realManifest}
              activeSlideId={activeSlideID || undefined}
              activeImageUrl={activeStageImageURL}
              activeImageLabel={activeSlideTitle}
              embedded
              onSlideChange={onSlideSelect}
            />
          ) : activeStageImageURL ? (
            <div className="ws-static-slide-card">
              <img className="ws-slide-img" src={activeStageImageURL} alt={activeSlideTitle ?? activeSlideID} fetchPriority="high" />
            </div>
          ) : renderUnavailable ? (
            <div className="slide-preview-empty">{t('editor.rendererUnavailable')}</div>
          ) : slidesMode === 'failed' ? (
            <div className="slide-preview-empty">{slidesMessage}</div>
          ) : (
            <div className="slide-preview-empty">{t('editor.renderPending')}</div>
          )}
        </div>
      </div>

      {notesOpen && slidesMode === 'real' && activeSlideID && (
        <section className="ws-notes-panel" aria-label={t('editor.notesAria')}>
          <header className="ws-notes-panel-head">
            <span className="ws-notes-panel-title">
              {t('editor.notesEyebrow')}
              <small>{t('editor.pageOfLabel', { current: activeIndex >= 0 ? activeIndex + 1 : 0, total: pageCount })}</small>
            </span>
            <span className="ws-notes-panel-status">{notesSaving ? t('common.saving') : ''}</span>
          </header>
          <textarea
            className="notes-textarea"
            value={notesSlideID === activeSlideID ? slideNotesText : ''}
            readOnly={notesSlideID !== activeSlideID}
            onChange={(e) => onNotesChange(e.currentTarget.value)}
            onBlur={() => {
              if (notesSlideID === activeSlideID) onSaveNotes();
            }}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.nativeEvent.isComposing && notesSlideID === activeSlideID) {
                e.preventDefault();
                onSaveNotes();
              }
            }}
            placeholder={t('editor.notesPlaceholder')}
            rows={3}
          />
          {notesError && <p className="form-error" role="alert">{notesError}</p>}
        </section>
      )}
    </section>
  );
}
