import { useEffect, useRef } from 'react';
import type { SourceRevisionSummary } from '../../api';
import './editorTopBar.css';
import { Icon } from '../../components/Icon';
import { useI18n } from '../../i18n';
import { Link } from '../../router';
import { useTheme } from '../../ThemeContext';

type Props = {
  projectTitle: string;
  projectId: string;
  pageCount: number;
  revisions: SourceRevisionSummary[];
  currentRevision: number;
  initRevisionNo?: number;
  onSelectRevision: (revisionNo: number) => void;
  unsaved: boolean;
  isReady: boolean;
  statusMarker: string;
  draftGenerating: boolean;
  onOpenOneDraft: () => void;
  onOpenArtifacts: () => void;
  onOpenCollab: () => void;
  onOpenShortcuts: () => void;
  canExport: boolean;
  canExportScript: boolean;
  onExportScript: (format: 'md' | 'json') => void;
  hasExportManifest: boolean;
  exporting: boolean;
  onOpenExport: () => void;
  oneClickRunning: boolean;
  onOpenOneClick: () => void;
  onPreview: () => void;
};

// 编辑器顶栏：项目标题/版本切换、编辑-预览切换、主题/语言、保存状态与快捷操作。
export function EditorTopBar({
  projectTitle,
  projectId,
  pageCount,
  revisions,
  currentRevision,
  initRevisionNo,
  onSelectRevision,
  unsaved,
  isReady,
  statusMarker,
  draftGenerating,
  onOpenOneDraft,
  onOpenArtifacts,
  onOpenCollab,
  onOpenShortcuts,
  canExport,
  canExportScript,
  onExportScript,
  hasExportManifest,
  exporting,
  onOpenExport,
  oneClickRunning,
  onOpenOneClick,
  onPreview
}: Props) {
  const { t, lang, toggle: toggleLang } = useI18n();
  const { theme, toggle: toggleTheme } = useTheme();
  const exportMenuRef = useRef<HTMLDetailsElement>(null);

  useEffect(() => {
    const onPointerDown = (event: PointerEvent) => {
      const menu = exportMenuRef.current;
      if (menu?.open && event.target instanceof Node && !menu.contains(event.target)) menu.open = false;
    };
    const onKeyDown = (event: KeyboardEvent) => {
      const menu = exportMenuRef.current;
      if (event.key !== 'Escape' || !menu?.open) return;
      menu.open = false;
      menu.querySelector('summary')?.focus();
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, []);

  return (
    <header className="ws-top">
      <div className="ws-top-left">
        <Link to="/projects" className="icon-btn plain ws-back" title={t('editor.backToProjectsTitle')} aria-label={t('editor.backToProjects')}>
          <Icon name="arrow-left" size={17} />
        </Link>
        <div className="ws-title-wrap">
          <div className="ws-title" title={projectTitle || projectId}>{projectTitle || projectId}</div>
          <div className="ws-sub">
            {pageCount > 0 && <><span>{t('projects.pagesUnit', { n: pageCount })}</span><i /></>}
            {revisions.length > 0 ? (
              <select
                className="ws-version-select"
                value={initRevisionNo ?? currentRevision}
                onChange={(e) => onSelectRevision(Number(e.currentTarget.value))}
                title={t('versions.openTitle')}
                aria-label={t('versions.openTitle')}
              >
                {revisions.map((rv) => (
                  <option key={rv.revisionNo} value={rv.revisionNo} disabled={rv.isCurrent}>
                    v{rv.revisionNo} · {rv.displayName}{rv.isCurrent ? ` (${t('versions.current')})` : ''}
                  </option>
                ))}
              </select>
            ) : (
              <span className="version-chip">rev {currentRevision || 1}</span>
            )}
          </div>
        </div>
      </div>

      <div className="ws-segment" role="tablist" aria-label={t('editor.modeSwitchLabel')}>
        <button type="button" role="tab" aria-selected="true" className="active" data-mode-switch="edit">
          <Icon name="edit" size={14} />{t('common.edit')}
        </button>
        <button type="button" role="tab" aria-selected="false" className="" data-mode-switch="preview" onClick={onPreview}>
          <Icon name="play" size={14} />{t('library.preview')}
        </button>
      </div>

      <div className="ws-top-right">
        <div className="utility-group utility-inline">
          <button type="button" className="util-btn" data-action="toggle-theme" onClick={toggleTheme} title={t('shell.themeToggle')} aria-label={t('shell.themeToggle')}>
            <Icon name={theme === 'dark' ? 'moon' : 'sun'} size={15} />
          </button>
          <span className="util-divider" aria-hidden="true" />
          <button type="button" className="util-btn" data-action="toggle-lang" onClick={toggleLang} title={t('shell.languageToggle')} aria-label={t('shell.languageToggle')}>
            <span>{lang === 'zh' ? 'EN' : '中文'}</span>
          </button>
        </div>
        <span className={`status-marker save-state ${unsaved ? 'unsaved' : ''} ${isReady ? '' : 'muted'}`} role="status" aria-live="polite">
          {unsaved ? t('editor.unsaved') : statusMarker}
        </span>
        <div className="ws-tool-icons">
          <button type="button" className="icon-btn plain" onClick={onOpenOneDraft} disabled={!isReady || draftGenerating} title={t('editor.oneDraft')} aria-label={t('editor.oneDraft')} data-action="open-one-draft">
            <Icon name="edit" size={16} />
          </button>
          <button type="button" className="icon-btn plain" onClick={onOpenArtifacts} title={t('projectArtifacts.open')} aria-label={t('projectArtifacts.open')} data-action="open-project-artifacts">
            <Icon name="file" size={16} />
          </button>
          <button type="button" className="icon-btn plain" onClick={onOpenCollab} title={t('collab.open')} aria-label={t('collab.open')} data-action="open-project-collaboration">
            <Icon name="users" size={16} />
          </button>
          <details className="ws-export-menu" ref={exportMenuRef}>
            <summary
              className="icon-btn plain"
              title={t('editor.exportScriptTitle')}
              aria-label={t('editor.exportScriptTitle')}
              aria-disabled={!canExportScript}
              data-action="export-script"
            >
              <Icon name="download" size={16} />
            </summary>
            <div className="ws-export-menu-list" role="menu">
              <button
                type="button"
                role="menuitem"
                disabled={!canExportScript}
                onClick={(e) => {
                  onExportScript('md');
                  e.currentTarget.closest('details')?.removeAttribute('open');
                }}
              >
                {t('editor.exportScriptMarkdown')}
              </button>
              <button
                type="button"
                role="menuitem"
                disabled={!canExportScript}
                onClick={(e) => {
                  onExportScript('json');
                  e.currentTarget.closest('details')?.removeAttribute('open');
                }}
              >
                {t('editor.exportScriptJson')}
              </button>
            </div>
          </details>
          <button type="button" className="icon-btn plain" onClick={onOpenShortcuts} title={t('editor.shortcutsTitle')} aria-label={t('editor.shortcutsHelp')} data-action="open-shortcuts">
            ?
          </button>
        </div>
        {canExport && hasExportManifest && (
          <button
            type="button"
            className="button-ghost ws-top-btn"
            data-action="open-export"
            disabled={exporting}
            onClick={onOpenExport}
          >
            {t('editor.export')}
          </button>
        )}
        <button
          type="button"
          className="p-btn p-btn-accent ws-top-btn"
          data-action="open-one-click"
          disabled={!isReady}
          onClick={onOpenOneClick}
        >
          {oneClickRunning ? t('editor.oneClickRunning') : t('editor.oneClickShort')}
        </button>
      </div>
    </header>
  );
}
