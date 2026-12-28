import type { ReactNode } from 'react';
import { Icon } from '../../components/Icon';
import { Player } from '../../Player';
import { useI18n } from '../../i18n';
import { useTheme } from '../../ThemeContext';
import type { PlaybackManifest } from '../../types';

type Props = {
  projectTitle: string;
  projectId: string;
  activeIndex: number;
  pageCount: number;
  activeSlideID: string;
  activeStageImageURL?: string;
  activeSlideTitle?: string;
  realManifest: PlaybackManifest | null;
  isReady: boolean;
  canExport: boolean;
  exporting: boolean;
  alerts?: ReactNode;
  onSlideSelect: (slideId: string) => void;
  onBackToEdit: () => void;
  onShare: () => void;
  onOpenExport: () => void;
  onOneClick: () => void;
  children?: ReactNode;
};

// 预览页外壳：顶栏（面包屑/主题/语言/返回/分享/导出）+ 预览播放器或空态。
// 各类抽屉/弹窗由主组件通过 children 传入，避免把业务状态塞进纯展示组件。
export function EditorPreviewView({
  projectTitle,
  projectId,
  activeIndex,
  pageCount,
  activeSlideID,
  activeStageImageURL,
  activeSlideTitle,
  realManifest,
  isReady,
  canExport,
  exporting,
  alerts,
  onSlideSelect,
  onBackToEdit,
  onShare,
  onOpenExport,
  onOneClick,
  children
}: Props) {
  const { t, lang, toggle: toggleLang } = useI18n();
  const { theme, toggle: toggleTheme } = useTheme();

  return (
    <div className="p-play-root" data-testid="project-preview-view">
      <header className="p-play-top">
        <div className="p-play-top-left">
          <span className="p-play-brand" aria-hidden="true">
            <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinejoin="round">
              <path d="M4.5 7.5A2.5 2.5 0 0 1 7 5h10a2.5 2.5 0 0 1 2.5 2.5v9A2.5 2.5 0 0 1 17 19H7a2.5 2.5 0 0 1-2.5-2.5z" />
              <path d="m10 9.2 4.6 2.8L10 14.8z" fill="currentColor" stroke="none" />
            </svg>
          </span>
          <div className="p-play-crumb">
            <span>{t('editor.playPreviewLabel')}</span><i />
            <strong>{projectTitle || projectId}</strong><i />
            <span>{t('editor.pageOfLabel', { current: activeIndex >= 0 ? activeIndex + 1 : 1, total: pageCount || 0 })}</span>
          </div>
        </div>
        <div className="p-play-top-right">
          <div className="utility-group utility-inline">
            <button type="button" className="util-btn" data-action="toggle-theme" onClick={toggleTheme} title={t('shell.themeToggle')} aria-label={t('shell.themeToggle')}>
              <Icon name={theme === 'dark' ? 'moon' : 'sun'} size={15} />
            </button>
            <span className="util-divider" aria-hidden="true" />
            <button type="button" className="util-btn" data-action="toggle-lang" onClick={toggleLang} title={t('shell.languageToggle')} aria-label={t('shell.languageToggle')}>
              <span>{lang === 'zh' ? 'EN' : '中文'}</span>
            </button>
          </div>
          <button type="button" className="p-btn p-btn-ghost p-btn-sm" data-action="back-to-edit" onClick={onBackToEdit}>
            <Icon name="arrow-left" size={14} />{t('editor.backToEdit')}
          </button>
          <button type="button" className="p-btn p-btn-ghost p-btn-sm" data-action="preview-share" onClick={onShare}>
            {t('projectShareAction')}
          </button>
          {canExport && realManifest && (
            <button type="button" className="p-btn p-btn-primary p-btn-sm" data-action="open-export" disabled={exporting} onClick={onOpenExport}>
              {t('editor.exportMp4')}
            </button>
          )}
        </div>
      </header>
      {alerts}
      <div className="p-play-body">
        {realManifest ? (
          <Player
            layout="stage"
            manifest={realManifest}
            activeSlideId={activeSlideID || undefined}
            activeImageUrl={activeStageImageURL}
            activeImageLabel={activeSlideTitle}
            onSlideChange={onSlideSelect}
            headerSlot={(
              <div className="play-heading">
                <div><small>{t('editor.autoNarrationHint')}</small><h2>{activeSlideTitle || projectTitle || projectId}</h2></div>
                <span className="play-res">16:9</span>
              </div>
            )}
          />
        ) : (
          <div className="p-play-empty">
            <h2>{projectTitle || projectId}</h2>
            <p>{t('editor.noVoicePreviewHint')}</p>
            <div className="p-hero-actions">
              <button type="button" className="p-btn p-btn-ghost" onClick={onBackToEdit}>{t('editor.backToEdit')}</button>
              <button type="button" className="p-btn p-btn-primary" disabled={!isReady} onClick={onOneClick}>{t('editor.oneClick')}</button>
            </div>
          </div>
        )}
      </div>
      {children}
    </div>
  );
}
