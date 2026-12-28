import { memo, useMemo } from 'react';
import { isHiddenPage } from '../../slideVisibility';
import type { SlideSummary } from '../../types';
import { useI18n } from '../../i18n';

type Props = {
  slides: SlideSummary[];
  thumbUrls: Record<string, string>;
  fullUrls: Record<string, string>;
  renderUnavailable: boolean;
  activeSlideId: string;
  batchMode: boolean;
  batchSelected: string[];
  onRowClick: (slideId: string) => void;
  onWarmSlide?: (slideId: string) => void;
};

// 左侧页面缩略图列表 memo 组件：只在页面集合/选中态/缩略图 URL 变化时重渲染，不受右侧讲稿或状态徽标更新影响。
export const EditorThumbList = memo(function EditorThumbList({
  slides,
  thumbUrls,
  fullUrls,
  renderUnavailable,
  activeSlideId,
  batchMode,
  batchSelected,
  onRowClick,
  onWarmSlide
}: Props) {
  const { t } = useI18n();
  const selectedSet = useMemo(() => new Set(batchSelected), [batchSelected]);

  return (
    <div className="thumb-list">
      {renderUnavailable && <p className="form-hint ws-render-warn">{t('editor.rendererUnavailable')}</p>}
      {slides.map((slide, index) => {
        const thumb = thumbUrls[slide.slideId] ?? fullUrls[slide.slideId];
        return (
          <button
            key={slide.slideId}
            type="button"
            className={`thumb-btn${slide.slideId === activeSlideId ? ' selected' : ''}${batchMode && selectedSet.has(slide.slideId) ? ' batch-selected' : ''}`}
            onClick={() => onRowClick(slide.slideId)}
            onPointerEnter={onWarmSlide ? () => onWarmSlide(slide.slideId) : undefined}
            onFocus={onWarmSlide ? () => onWarmSlide(slide.slideId) : undefined}
            aria-pressed={batchMode ? batchSelected.includes(slide.slideId) : undefined}
          >
            <span className="thumb-index">{String(index + 1).padStart(2, '0')}</span>
            <span className="thumb-main">
              <span className="thumb-visual">
                {thumb ? (
                  <img src={thumb} alt="" loading="lazy" style={{ width: '100%', height: '100%', objectFit: 'contain' }} />
                ) : (
                  <span className="thumb-num-fallback">{index + 1}</span>
                )}
              </span>
              <span className="thumb-title">
                {slide.title || slide.slideId}
                {isHiddenPage(slide) && <span className="hidden-badge">{t('editor.hiddenPageBadge')}</span>}
              </span>
            </span>
          </button>
        );
      })}
    </div>
  );
});
