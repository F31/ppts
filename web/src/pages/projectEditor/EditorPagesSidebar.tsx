import { EditorThumbList } from './EditorThumbList';
import { useI18n } from '../../i18n';
import type { SlidesState } from './model';

type Props = {
  pageCount: number;
  slidesState: SlidesState;
  activeSlideID: string;
  batchMode: boolean;
  batchSelected: string[];
  batchBusy: boolean;
  hasBatchUndo: boolean;
  batchError: string;
  batchMessage: string;
  batchSelectedCount: number;
  onToggleBatchMode: () => void;
  onApplyBatch: () => void;
  onUndoBatch: () => void;
  onRetrySlides: () => void;
  thumbUrls: Record<string, string>;
  fullUrls: Record<string, string>;
  renderUnavailable: boolean;
  onRowClick: (slideId: string) => void;
  onWarmSlide: (slideId: string) => void;
};

// 左侧页轨：页数标题、动效批量套用面板、页面缩略图（或加载/失败/空态）。
export function EditorPagesSidebar({
  pageCount,
  slidesState,
  activeSlideID,
  batchMode,
  batchSelected,
  batchBusy,
  hasBatchUndo,
  batchError,
  batchMessage,
  batchSelectedCount,
  onToggleBatchMode,
  onApplyBatch,
  onUndoBatch,
  onRetrySlides,
  thumbUrls,
  fullUrls,
  renderUnavailable,
  onRowClick,
  onWarmSlide
}: Props) {
  const { t } = useI18n();
  const isReady = slidesState.mode === 'real';
  return (
    <aside className="ws-pages" aria-label={t('editor.pageList')}>
      <div className="ws-pages-head">
        <strong>{t('editor.pages')} <span>{pageCount || ''}</span></strong>
        {isReady && (
          <button
            type="button"
            className="p-btn p-btn-text"
            onClick={onToggleBatchMode}
            aria-pressed={batchMode}
            title={batchMode ? t('editor.animationBatchExit') : t('editor.animationBatchMode')}
          >
            {batchMode ? t('editor.animationBatchExit') : t('editor.animationBatchMode')}
          </button>
        )}
      </div>
      {batchMode && isReady && (
        <div className="batch-panel ws-batch-panel">
          <p className="form-hint">{t('editor.animationBatchSelected', { count: batchSelectedCount })}</p>
          <div className="batch-actions">
            <button type="button" disabled={!activeSlideID || batchBusy} onClick={onApplyBatch}>
              {batchBusy ? t('editor.animationBatchApplying') : t('editor.animationBatchApply')}
            </button>
            <button type="button" disabled={!hasBatchUndo || batchBusy} onClick={onUndoBatch}>
              {batchBusy ? t('editor.animationBatchUndoing') : t('editor.animationBatchUndo')}
            </button>
          </div>
          {batchError && <p className="form-error" role="alert">{batchError}</p>}
          {batchMessage && <p className="form-hint" role="status">{batchMessage}</p>}
        </div>
      )}
      {slidesState.mode === 'real' ? (
        <EditorThumbList
          slides={slidesState.slides}
          thumbUrls={thumbUrls}
          fullUrls={fullUrls}
          renderUnavailable={renderUnavailable}
          activeSlideId={activeSlideID}
          batchMode={batchMode}
          batchSelected={batchSelected}
          onRowClick={onRowClick}
          onWarmSlide={onWarmSlide}
        />
      ) : slidesState.mode === 'failed' ? (
        <div className="load-failure load-failure-stack" role="alert">
          <p className="form-error">{slidesState.message}</p>
          <button type="button" onClick={onRetrySlides}>{t('common.retry')}</button>
        </div>
      ) : (
        <p className="empty-state">
          {slidesState.mode === 'loading' ? t('editor.loading') : slidesState.mode === 'empty' && slidesState.message ? slidesState.message : t('editor.noSlides')}
        </p>
      )}
    </aside>
  );
}
