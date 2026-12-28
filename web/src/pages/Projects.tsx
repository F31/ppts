import { lazy, Suspense, useCallback, useEffect, useMemo, useState } from 'react';
import { archiveProject, listProjectsPage, type ClientIdentity } from '../api';
import { describeApiError } from '../apiError';
import { useI18n } from '../i18n';
import { can } from '../permissions';
import { Link, navigate } from '../router';
import { useSession } from '../session';
import { jobKindKey, type Job, type Project, type Role } from '../types';
import { describeProjectCard } from './projects/projectStatus';
import { useConfirmDialog } from '../components/ConfirmDialog';
import { Icon } from '../components/Icon';
import { ProjectGalleryCard, type ProjectCardAction } from './projects/ProjectGalleryCard';
import { ACTIVE_JOB_STATES } from './projects/projectStatus';
import { useProjectSummaries } from './projects/useProjectSummaries';
import { listJobs } from '../api';

const ProjectCreateModal = lazy(() => import('./projects/ProjectCreateModal').then((m) => ({ default: m.ProjectCreateModal })));
const ImportDialog = lazy(() => import('../components/ImportDialog').then((m) => ({ default: m.ImportDialog })));
const ArchivedProjectsDrawer = lazy(() => import('./projects/ArchivedProjectsDrawer').then((m) => ({ default: m.ArchivedProjectsDrawer })));

const PAGE_SIZE = 12;

type BucketFilter = 'all' | 'editing' | 'ready' | 'draft';

export function Projects({ identity, role, roleReady }: { identity: ClientIdentity; role?: Role; roleReady: boolean }) {
  const { t } = useI18n();
  const { capabilities } = useSession();
  const { ask: confirmAsk, dialog: confirmDialogEl } = useConfirmDialog();

  const [pages, setPages] = useState<Array<{ items: Project[]; nextCursor: string }>>([]);
  const [pageIndex, setPageIndex] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [filter, setFilter] = useState<BucketFilter>('all');
  const [query, setQuery] = useState('');
  const [sort, setSort] = useState<'created_desc' | 'created_asc' | 'name_asc'>('created_desc');
  const [createMode, setCreateMode] = useState<'new' | 'import' | null>(null);
  const [importProject, setImportProject] = useState<Project | null>(null);
  const [archivedOpen, setArchivedOpen] = useState(false);
  const [activeJobs, setActiveJobs] = useState<Record<string, Job>>({});

  const canCreateProject = roleReady && can(role, 'project.create', capabilities);
  const canArchive = roleReady && can(role, 'project.archive', capabilities);
  const canExport = roleReady && can(role, 'export.create', capabilities);
  const canOrganize = roleReady && can(role, 'project.organize', capabilities);

  const fetchPage = useCallback(async (cursor: string) => {
    setLoading(true);
    setError('');
    try {
      const res = await listProjectsPage(identity, { pageSize: PAGE_SIZE, cursor: cursor || undefined });
      return res;
    } catch (err) {
      setError(describeApiError(err, t('projects.loadFailed'), t));
      return null;
    } finally {
      setLoading(false);
    }
  }, [identity, t]);

  const loadFirst = useCallback(async () => {
    const first = await fetchPage('');
    if (!first) return;
    setPages([{ items: first.projects, nextCursor: first.nextCursor }]);
    setPageIndex(0);
  }, [fetchPage]);

  useEffect(() => { void loadFirst(); }, [loadFirst]);

  const refreshJobs = useCallback(() => {
    void listJobs(identity).then((jobs) => {
      const map: Record<string, Job> = {};
      for (const j of jobs) if (ACTIVE_JOB_STATES.has(j.state) && !map[j.projectId]) map[j.projectId] = j;
      setActiveJobs(map);
    }).catch(() => undefined);
  }, [identity]);
  useEffect(() => { refreshJobs(); }, [refreshJobs, pages.length]);

  const currentPage = pages[pageIndex];
  const projects = currentPage?.items ?? [];
  const { summaries, reload: reloadSummaries } = useProjectSummaries(identity, projects, {});

  const cards = useMemo(() => projects.map((p) => {
    const job = activeJobs[p.id];
    const kindText = job && jobKindKey[job.kind] ? t(jobKindKey[job.kind]) : undefined;
    return { project: p, bucket: describeProjectCard(p, summaries[p.id], job, t, kindText).bucket };
  }), [projects, summaries, activeJobs, t]);

  const counts = {
    all: cards.length,
    editing: cards.filter((c) => c.bucket === 'editing').length,
    ready: cards.filter((c) => c.bucket === 'ready').length,
    draft: cards.filter((c) => c.bucket === 'draft').length
  };

  const q = query.trim().toLowerCase();
  const visible = cards
    .filter((c) => filter === 'all' || c.bucket === filter)
    .filter((c) => !q || c.project.title.toLowerCase().includes(q))
    .map((c) => c.project)
    .sort((a, b) => {
      if (sort === 'name_asc') return a.title.localeCompare(b.title);
      if (sort === 'created_asc') return a.createdAtUnix - b.createdAtUnix;
      return b.createdAtUnix - a.createdAtUnix;
    });

  const goNext = async () => {
    if (!currentPage?.nextCursor || loading) return;
    const nextIndex = pageIndex + 1;
    if (pages[nextIndex]) { setPageIndex(nextIndex); return; }
    const res = await fetchPage(currentPage.nextCursor);
    if (!res) return;
    setPages((prev) => [...prev, { items: res.projects, nextCursor: res.nextCursor }]);
    setPageIndex(nextIndex);
  };

  const onArchive = async (project: Project) => {
    const ok = await confirmAsk({ kind: 'confirm', titleKey: 'projects.archiveTitle', messageKey: 'projects.archiveConfirm', messageValues: { title: project.title }, confirmKey: 'projects.archive', danger: true });
    if (!ok) return;
    try {
      await archiveProject(identity, project.id);
      setNotice(t('projects.archived', { title: project.title }));
      await loadFirst();
    } catch (err) {
      setError(describeApiError(err, t('projects.archiveFailed'), t));
    }
  };

  const actionsFor = (project: Project): ProjectCardAction[] => {
    const acts: ProjectCardAction[] = [];
    const s = summaries[project.id];
    if (canExport && s?.voiceStatus === 'complete') {
      acts.push({ key: 'export', label: t('projects.export'), onClick: () => navigate(`/projects/${project.id}/editor?export=1`) });
    }
    if (canCreateProject) {
      acts.push({ key: 'import', label: t('projects.import'), onClick: () => setImportProject(project) });
    }
    if (canArchive) {
      acts.push({ key: 'archive', label: t('projects.archive'), onClick: () => void onArchive(project), danger: true });
    }
    return acts;
  };

  const chips: Array<{ key: BucketFilter; label: string; count: number }> = [
    { key: 'all', label: t('projects.filterAll'), count: counts.all },
    { key: 'editing', label: t('projects.statusInProgress'), count: counts.editing },
    { key: 'ready', label: t('projects.statusExported'), count: counts.ready },
    { key: 'draft', label: t('projects.statusDraft'), count: counts.draft }
  ];

  return (
    <div className="projects-gallery-page" data-testid="projects-gallery">
      <header className="page-head">
        <div>
          <span className="eyebrow">Project Library</span>
          <h1 className="page-title">{t('projects.galleryTitle')}</h1>
          <p className="page-sub">{t('projects.gallerySub')}</p>
        </div>
        {canCreateProject && (
          <div className="page-actions">
            <button type="button" className="p-btn p-btn-ghost" data-action="projects-import" onClick={() => setCreateMode('import')}>
              <Icon name="upload" size={16} />{t('home.importPpt')}
            </button>
            <button type="button" className="p-btn p-btn-primary" data-action="projects-new" onClick={() => setCreateMode('new')}>
              <Icon name="plus" size={16} />{t('projects.newProject')}
            </button>
          </div>
        )}
      </header>

      {notice && <p className="floating-notice" role="status">{notice}</p>}
      {error && <p className="form-error" role="alert">{error}</p>}

      <div className="p-toolbar">
        <div className="p-filters" role="group" aria-label={t('projects.filterLabel')}>
          {chips.map((c) => (
            <button
              key={c.key}
              type="button"
              className={`p-chip${filter === c.key ? ' active' : ''}`}
              data-filter={c.key}
              aria-pressed={filter === c.key}
              onClick={() => setFilter(c.key)}
            >
              {c.label} <span>{c.count}</span>
            </button>
          ))}
        </div>
        <div className="p-toolbar-right">
          <label className="p-search-box">
            <Icon name="search" size={15} />
            <input type="search" value={query} placeholder={t('projects.searchGallery')} aria-label={t('projects.searchGallery')} onChange={(e) => setQuery(e.target.value)} />
          </label>
          <select className="p-select" value={sort} aria-label={t('projects.sortLabel')} onChange={(e) => setSort(e.target.value as typeof sort)}>
            <option value="created_desc">{t('projects.sortCreatedDesc')}</option>
            <option value="created_asc">{t('projects.sortCreatedAsc')}</option>
            <option value="name_asc">{t('projects.sortNameAsc')}</option>
          </select>
        </div>
      </div>

      <div className="p-result-note">
        <span>{loading && !projects.length ? t('common.loading') : t('projects.pageScopeNote', { shown: visible.length, loaded: projects.length, page: pageIndex + 1 })}</span>
        <div className="p-result-tools">
          {canOrganize && <Link to="/settings/tags" className="p-btn p-btn-text">{t('nav.settingsTags')}</Link>}
          <button type="button" className="p-btn p-btn-text" data-action="open-archived" onClick={() => setArchivedOpen(true)}>{t('projects.archivedToggle')}</button>
          <button type="button" className="p-btn p-btn-text" onClick={() => { void loadFirst(); refreshJobs(); }}>{t('common.refresh')}</button>
        </div>
      </div>

      {!loading && visible.length === 0 ? (
        <div className="p-empty-gallery">
          <strong>{projects.length === 0 ? t('projects.empty') : t('projects.noResults')}</strong>
          {filter !== 'all' || query ? (
            <button type="button" className="p-btn p-btn-ghost p-btn-sm" onClick={() => { setFilter('all'); setQuery(''); }}>{t('projects.clearFilters')}</button>
          ) : canCreateProject ? (
            <button type="button" className="p-btn p-btn-primary p-btn-sm" onClick={() => setCreateMode('new')}>{t('projects.createFirst')}</button>
          ) : null}
        </div>
      ) : (
        <div className="p-project-grid" data-testid="project-gallery-grid">
          {visible.map((p) => (
            <ProjectGalleryCard key={p.id} project={p} summary={summaries[p.id]} activeJob={activeJobs[p.id]} actions={actionsFor(p)} />
          ))}
        </div>
      )}

      {(pageIndex > 0 || currentPage?.nextCursor) && (
        <div className="p-pager">
          <button type="button" className="p-btn p-btn-ghost p-btn-sm" disabled={pageIndex === 0 || loading} onClick={() => setPageIndex((i) => Math.max(0, i - 1))}>{t('jobs.prevPage')}</button>
          <span>{t('jobs.pageOf', { page: pageIndex + 1 })}</span>
          <button type="button" className="p-btn p-btn-ghost p-btn-sm" disabled={!currentPage?.nextCursor || loading} onClick={() => void goNext()}>{t('jobs.nextPage')}</button>
        </div>
      )}

      {createMode && (
        <Suspense fallback={null}>
          <ProjectCreateModal
            identity={identity}
            mode={createMode}
            onClose={() => setCreateMode(null)}
            onChanged={() => { void loadFirst(); reloadSummaries(); }}
          />
        </Suspense>
      )}
      {importProject && (
        <Suspense fallback={null}>
          <ImportDialog
            identity={identity}
            project={importProject}
            onClose={() => setImportProject(null)}
            onCompleted={() => { void loadFirst(); }}
          />
        </Suspense>
      )}
      {archivedOpen && (
        <Suspense fallback={null}>
          <ArchivedProjectsDrawer
            open={archivedOpen}
            onClose={() => setArchivedOpen(false)}
            identity={identity}
            onRestored={(title) => { setNotice(t('projects.restored', { title })); void loadFirst(); }}
          />
        </Suspense>
      )}
      {confirmDialogEl}
    </div>
  );
}
