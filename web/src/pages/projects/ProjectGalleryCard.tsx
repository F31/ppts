import { useEffect, useRef, useState } from 'react';
import type { Job, Project } from '../../types';
import { Link } from '../../router';
import { useI18n } from '../../i18n';
import { preloadRouteChunk } from '../../pagePrefetch';
import { describeProjectCard, type ProjectSummary } from './projectStatus';

export type ProjectCardAction = {
  key: string;
  label: string;
  onClick: () => void;
  danger?: boolean;
};

function formatShortDate(unixSec: number): string {
  if (!unixSec) return '';
  const d = new Date(unixSec * 1000);
  return d.toLocaleDateString();
}

export function ProjectGalleryCard({
  project,
  summary,
  activeJob,
  actions
}: {
  project: Project;
  summary?: ProjectSummary;
  activeJob?: Job;
  actions?: ProjectCardAction[];
}) {
  const { t } = useI18n();
  const info = describeProjectCard(project, summary, activeJob, t);
  const [menuOpen, setMenuOpen] = useState(false);
  const menuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!menuOpen) return;
    const onDoc = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) setMenuOpen(false);
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setMenuOpen(false); };
    document.addEventListener('mousedown', onDoc);
    document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDoc); document.removeEventListener('keydown', onKey); };
  }, [menuOpen]);

  const editorTo = `/projects/${project.id}/editor`;
  const pageCount = summary?.slideCount;

  return (
    <article className="p-project-card" data-bucket={info.bucket} onMouseEnter={() => preloadRouteChunk('editor')} onFocus={() => preloadRouteChunk('editor')}>
      <div className="p-cover-wrap">
        <Link to={editorTo} className="p-cover-link" aria-label={`${t('projects.openProject')}: ${project.title}`}>
          {summary?.coverUrl ? (
            <img className="p-cover-img" src={summary.coverUrl} alt="" loading="lazy" />
          ) : (
            <div className="p-cover-fallback" aria-hidden="true">
              <small>PPTS · STUDIO</small>
              <strong>{project.title}</strong>
            </div>
          )}
        </Link>
        <span className={`p-cover-badge ${info.badgeTone}`}>{info.badgeLabel}</span>
        {actions && actions.length > 0 && (
          <div className="p-cover-more-wrap" ref={menuRef}>
            <button
              type="button"
              className="p-cover-more"
              aria-expanded={menuOpen}
              aria-label={t('gateway.moreActions')}
              title={t('gateway.moreActions')}
              onClick={() => setMenuOpen((v) => !v)}
            >
              ···
            </button>
            {menuOpen && (
              <div className="p-card-menu" role="menu">
                {actions.map((a) => (
                  <button
                    key={a.key}
                    type="button"
                    role="menuitem"
                    className={a.danger ? 'danger' : ''}
                    data-card-action={a.key}
                    onClick={() => { setMenuOpen(false); a.onClick(); }}
                  >
                    {a.label}
                  </button>
                ))}
              </div>
            )}
          </div>
        )}
      </div>

      <div className="p-project-info">
        <div className="p-project-info-main">
          <Link to={editorTo} className="p-project-title">{project.title}</Link>
          <div className="p-project-meta">
            {pageCount !== null && pageCount !== undefined && <><span>{t('projects.pagesUnit', { n: pageCount })}</span><i /></>}
            <span>rev {project.currentRevision}</span>
            {project.createdAtUnix > 0 && <><i /><span>{formatShortDate(project.createdAtUnix)}</span></>}
          </div>
          <div className="p-project-state">
            <span>{info.stateLabel}</span>
            {info.progressPct !== null && (
              <>
                <span className={`p-state-line ${info.badgeTone === 'amber' ? 'amber' : ''}`}>
                  <i style={{ width: `${Math.max(info.progressPct, 4)}%` }} />
                </span>
                <strong>{info.progressPct}%</strong>
              </>
            )}
          </div>
        </div>
      </div>
    </article>
  );
}
