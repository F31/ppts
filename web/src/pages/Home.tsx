import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  getQuota,
  getStorageUsage,
  getUsage,
  listJobs,
  listProjectsPage,
  retryFailedJob,
  type ClientIdentity
} from '../api';
import { describeApiError, settle } from '../apiError';
import { identityScopeKey, readSessionSnapshot, writeSessionSnapshot } from '../api/readCache';
import { downloadArtifactById } from '../artifactDownload';
import { useI18n } from '../i18n';
import { can } from '../permissions';
import { Link } from '../router';
import { useSession } from '../session';
import { jobKindKey, type Job, type Project, type Role } from '../types';
import { LoadFailure } from '../components/LoadFailure';
import { Icon } from '../components/Icon';
import { ProjectGalleryCard } from './projects/ProjectGalleryCard';
import { ACTIVE_JOB_STATES, buildPipeline, describeProjectCard } from './projects/projectStatus';
import { SUMMARY_WINDOW, useProjectSummaries } from './projects/useProjectSummaries';

const ProjectCreateModal = lazy(() => import('./projects/ProjectCreateModal').then((m) => ({ default: m.ProjectCreateModal })));

function formatBytes(n: number): string {
  const b = Number(n) || 0;
  if (b >= 1024 * 1024 * 1024) return `${(b / (1024 * 1024 * 1024)).toFixed(1)} GB`;
  if (b >= 1024 * 1024) return `${(b / (1024 * 1024)).toFixed(1)} MB`;
  if (b >= 1024) return `${Math.round(b / 1024)} KB`;
  return `${b} B`;
}

function formatDurationShort(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  const rem = s % 60;
  return rem > 0 ? `${m}m ${rem}s` : `${m}m`;
}

type PendingEntry = {
  key: string;
  title: string;
  sub: string;
  tone: 'green' | 'amber' | 'done';
  to?: string;
  onClick?: () => void;
  icon: 'arrow-right' | 'download' | 'refresh';
  busy?: boolean;
};

export function Home({ identity, role, roleReady }: { identity: ClientIdentity; role?: Role; roleReady: boolean }) {
  const { t, lang } = useI18n();
  const { capabilities } = useSession();
  const [initialProjectsSnap] = useState(() =>
    readSessionSnapshot<Project[]>(`home-projects:${identityScopeKey(identity)}`, 10 * 60 * 1000)
  );
  const [projects, setProjects] = useState<Project[]>(() => initialProjectsSnap?.data ?? []);
  const projectsCountRef = useRef(projects.length);
  projectsCountRef.current = projects.length;
  const [jobs, setJobs] = useState<Job[]>([]);
  const [loading, setLoading] = useState(() => !initialProjectsSnap);
  const [error, setError] = useState('');
  const [statsError, setStatsError] = useState('');
  const [usageSeconds, setUsageSeconds] = useState<number | null>(null);
  const [storageBytes, setStorageBytes] = useState<number | null>(null);
  const [storageCap, setStorageCap] = useState<number | null>(null);
  const [storageAt, setStorageAt] = useState<Date | null>(null);
  const [retryingJobId, setRetryingJobId] = useState('');
  const [actionNotice, setActionNotice] = useState('');
  const [createMode, setCreateMode] = useState<'new' | 'import' | null>(null);
  const [reloadKey, setReloadKey] = useState(0);

  const canCreateProject = roleReady && can(role, 'project.create', capabilities);
  const canJobControl = roleReady && can(role, 'job.control', capabilities);
  const loadSeqRef = useRef(0);

  const load = useCallback(async () => {
    const seq = ++loadSeqRef.current;
    // 已有 SWR 快照或卡片展示时后台静默刷新，不把指标数字闪成 '—'。
    setLoading(projectsCountRef.current === 0);
    setError('');
    setStatsError('');

    // 统计类请求与项目/任务列表同时发起，不再等列表完成后再串行打第二波；
    // loadSeqRef 防止旧请求晚返回覆盖新数据。
    const month = new Date().toISOString().slice(0, 7);
    const statsPromise = Promise.all([
      settle(() => getUsage(identity, month)),
      settle(() => getStorageUsage(identity)),
      settle(() => getQuota(identity))
    ]);

    try {
      const [projectPage, jobList] = await Promise.all([
        listProjectsPage(identity, { pageSize: SUMMARY_WINDOW }),
        listJobs(identity)
      ]);
      if (seq !== loadSeqRef.current) return;
      setProjects(projectPage.projects);
      setJobs(jobList);
      writeSessionSnapshot(`home-projects:${identityScopeKey(identity)}`, projectPage.projects);
    } catch (err) {
      if (seq !== loadSeqRef.current) return;
      setError(describeApiError(err, t('home.loadFailed'), t));
    } finally {
      if (seq === loadSeqRef.current) setLoading(false);
    }

    const [usage, storage, quota] = await statsPromise;
    if (seq !== loadSeqRef.current) return;
    setUsageSeconds(usage.data ? usage.data.secondsUsed : null);
    setStorageBytes(storage.data ? storage.data.totalBytes : null);
    setStorageCap(quota.data && quota.data.maxStorageBytes > 0 ? quota.data.maxStorageBytes : null);
    setStorageAt(new Date());
    if (usage.error || storage.error) {
      setStatsError(describeApiError(usage.error ?? storage.error, t('home.statsFailed'), t));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [identity?.tenantId, identity?.userId, identity?.accessToken, identity?.cookieSession, t]);

  useEffect(() => { void load(); }, [load, reloadKey]);

  const activeJobByProject = useMemo(() => {
    const map: Record<string, Job> = {};
    for (const job of jobs) {
      if (ACTIVE_JOB_STATES.has(job.state) && !map[job.projectId]) map[job.projectId] = job;
    }
    return map;
  }, [jobs]);

  const activeJobCount = Object.keys(activeJobByProject).length;
  const continueProject = projects.find((p) => activeJobByProject[p.id]) ?? projects[0];
  const { summaries, reload: reloadSummaries } = useProjectSummaries(identity, projects, {
    withTodos: true,
    pipelineProjectId: continueProject?.id
  });

  const windowItems = projects.slice(0, SUMMARY_WINDOW);
  const inProgressCount = windowItems.filter((p) => {
    const job = activeJobByProject[p.id];
    const kindText = job && jobKindKey[job.kind] ? t(jobKindKey[job.kind]) : undefined;
    return describeProjectCard(p, summaries[p.id], job, t, kindText).bucket === 'editing';
  }).length;
  const voicedCount = windowItems.filter((p) => summaries[p.id]?.voiceStatus === 'complete').length;

  const completedJobs = jobs.filter((j) => j.state === 'JOB_STATE_SUCCEEDED' && j.updatedAtUnix > j.createdAtUnix);
  const avgJobSeconds = completedJobs.length > 0
    ? completedJobs.reduce((sum, j) => sum + (j.updatedAtUnix - j.createdAtUnix), 0) / completedJobs.length
    : null;

  const pending: PendingEntry[] = [];
  for (const p of windowItems) {
    const s = summaries[p.id];
    if (s?.staleSegments) {
      pending.push({
        key: `stale-${p.id}`,
        title: t('home.todoStaleTitle', { count: s.staleSegments }),
        sub: p.title,
        tone: 'amber',
        to: `/projects/${p.id}/editor`,
        icon: 'arrow-right'
      });
    }
    if (s?.draftSegments) {
      pending.push({
        key: `draft-${p.id}`,
        title: t('home.todoConfirmTitle', { count: s.draftSegments }),
        sub: p.title,
        tone: 'green',
        to: `/projects/${p.id}/editor`,
        icon: 'arrow-right'
      });
    }
  }
  const downloadableProject = windowItems.find((p) => summaries[p.id]?.downloadable);
  if (downloadableProject) {
    const item = summaries[downloadableProject.id]?.downloadable;
    if (item) {
      pending.push({
        key: `dl-${item.id}`,
        title: t('home.todoDownloadTitle'),
        sub: `${downloadableProject.title} · ${item.format.toUpperCase()}`,
        tone: 'done',
        onClick: () => {
          void downloadArtifactById(identity, item.id, item.format, downloadableProject.title)
            .then(() => setActionNotice(t('home.downloadStarted', { title: downloadableProject.title })))
            .catch((err) => setActionNotice(describeApiError(err, t('library.downloadFailed'), t)));
        },
        icon: 'download'
      });
    }
  }
  jobs.filter((j) => j.state === 'JOB_STATE_FAILED' && canJobControl).slice(0, 2).forEach((job) => {
    pending.push({
      key: `retry-${job.jobId}`,
      title: t('home.todoRetryJobTitle', { kind: jobKindKey[job.kind] ? t(jobKindKey[job.kind]) : job.kind }),
      sub: t('home.todoRetryJobSub', { id: job.jobId.slice(0, 8) }),
      tone: 'amber',
      onClick: () => {
        setRetryingJobId(job.jobId);
        void retryFailedJob(identity, job.jobId)
          .then(() => { setReloadKey((k) => k + 1); reloadSummaries(); })
          .catch((err) => setActionNotice(describeApiError(err, t('jobs.retryFailed'), t)))
          .finally(() => setRetryingJobId(''));
      },
      icon: 'refresh',
      busy: retryingJobId === job.jobId
    });
  });
  const shownPending = pending.slice(0, 5);

  const pipeline = continueProject ? buildPipeline(continueProject, summaries[continueProject.id], t) : null;
  const continueSummary = continueProject ? summaries[continueProject.id] : undefined;
  const name = (identity.account || '').split('@')[0] || identity.userId || t('home.user');
  const now = new Date();
  const hour = now.getHours();
  const greetKey = hour < 12 ? 'home.greetMorning' : hour < 18 ? 'home.greetAfternoon' : 'home.greetEvening';
  const dateText = new Intl.DateTimeFormat(lang === 'zh' ? 'zh-CN' : 'en-US', { month: 'long', day: 'numeric', weekday: 'long' }).format(now);
  const continueCover = continueSummary?.coverUrl;

  return (
    <div className="home-dashboard" data-testid="home-dashboard">
      <section className="p-hero">
        <div>
          <div className="eyebrow">{dateText}</div>
          <h1>{t(greetKey, { name })}<em>。</em></h1>
          <p className="p-hero-sub">{t('home.heroTagline')}</p>
        </div>
        {canCreateProject && (
          <div className="p-hero-actions">
            <button type="button" className="p-btn p-btn-ghost" data-action="home-import-ppt" onClick={() => setCreateMode('import')}>
              <Icon name="upload" size={16} />{t('home.importPpt')}
            </button>
            <button type="button" className="p-btn p-btn-primary" data-action="home-new-project" onClick={() => setCreateMode('new')}>
              <Icon name="plus" size={16} />{t('home.newProjectLong')}
            </button>
          </div>
        )}
      </section>

      {error && <LoadFailure error={error} onRetry={() => void load()} retryLabel={t('common.retry')} />}
      {actionNotice && <p className="floating-notice" role="status">{actionNotice}</p>}

      <section className="p-metrics" aria-label={t('home.statsAria')}>
        <div className="p-metric">
          <div className="p-metric-label">{t('projects.statusInProgress')}</div>
          <div className="p-metric-value">{loading ? '—' : inProgressCount}</div>
          <div className="p-metric-note">{t('home.statScopeWindow', { n: Math.min(windowItems.length, SUMMARY_WINDOW) })}</div>
        </div>
        <div className="p-metric">
          <div className="p-metric-label">{t('home.stat.voiced')}</div>
          <div className="p-metric-value">{loading ? '—' : voicedCount}</div>
          <div className="p-metric-note">{t('home.statScopeWindow', { n: Math.min(windowItems.length, SUMMARY_WINDOW) })}</div>
        </div>
        <div className="p-metric">
          <div className="p-metric-label">{t('home.avgJobDuration')}</div>
          <div className="p-metric-value">{avgJobSeconds !== null ? formatDurationShort(avgJobSeconds) : '—'}</div>
          <div className="p-metric-note">{avgJobSeconds !== null ? t('home.avgJobDurationNote', { n: completedJobs.length }) : t('home.noCompletedJobsYet')}</div>
        </div>
        <div className="p-metric">
          <div className="p-metric-label">{t('home.metricStorage')}</div>
          <div className="p-metric-value">{storageBytes !== null ? formatBytes(storageBytes) : '—'}</div>
          <div className="p-metric-note">
            {storageCap !== null
              ? t('home.storageCapNote', { cap: formatBytes(storageCap) })
              : storageAt
                ? t('home.stat.storageNoteAt', { time: storageAt.toLocaleTimeString() })
                : (statsError || '—')}
          </div>
        </div>
      </section>

      {continueProject && pipeline ? (
        <div className="p-dash-grid">
          <article className="p-continue-card" data-testid="continue-card">
            <Link to={`/projects/${continueProject.id}/editor`} className="p-continue-cover">
              {continueCover ? (
                <img src={continueCover} alt="" className="p-cover-img" />
              ) : (
                <div className="p-cover-fallback" aria-hidden="true">
                  <small>PPTS · STUDIO</small>
                  <strong>{continueProject.title}</strong>
                </div>
              )}
              <span className="p-cover-chip"><i />{activeJobByProject[continueProject.id] ? t('projects.statusGenerating') : t('home.continueEdit')}</span>
            </Link>
            <div className="p-continue-body">
              <div className="p-continue-head">
                <div>
                  <h2>{continueProject.title}</h2>
                  <div className="p-continue-meta">
                    {continueSummary?.slideCount != null && <><span>{t('projects.pagesUnit', { n: continueSummary.slideCount })}</span><i /></>}
                    <span>rev {continueProject.currentRevision}</span>
                  </div>
                </div>
              </div>
              <div className="p-steps" aria-label={t('pipeline.label')}>
                {pipeline.steps.map((step, i) => (
                  <div key={step.label} className={`p-step ${step.state}`}>
                    <span className="p-step-dot">
                      {step.state === 'done' ? <Icon name="check" size={11} /> : i + 1}
                    </span>
                    <span>{step.label}</span>
                  </div>
                ))}
              </div>
              <div className="p-continue-foot">
                <div className="p-progress-inline">
                  <span className="p-bar"><i style={{ width: `${Math.max(pipeline.pct, 3)}%` }} /></span>
                  <strong>{pipeline.progressLabel}</strong>
                </div>
                <Link to={`/projects/${continueProject.id}/editor`} className="p-btn p-btn-primary p-btn-sm">
                  {t('home.continueEdit')}<Icon name="arrow-right" size={14} />
                </Link>
              </div>
            </div>
          </article>

          <aside className="p-pending-card">
            <div className="p-card-head">
              <h2>{t('home.todo')} <span className="count-pill">{pending.length}</span></h2>
              <span className="p-muted-small">{usageSeconds !== null ? formatDurationShort(usageSeconds) : ''}</span>
            </div>
            {shownPending.length === 0 ? (
              <p className="p-pending-empty">{loading ? t('common.loading') : t('home.todoAllClear')}</p>
            ) : (
              shownPending.map((item) => (
                <div className="p-todo-row" key={item.key}>
                  <span className={`p-todo-dot ${item.tone}`} aria-hidden="true" />
                  <div className="p-todo-text">
                    <span className="p-todo-title">{item.title}</span>
                    <span className="p-todo-sub">{item.sub}</span>
                  </div>
                  {item.to ? (
                    <Link to={item.to} className="p-todo-go" aria-label={item.title}><Icon name={item.icon} size={15} /></Link>
                  ) : (
                    <button type="button" className="p-todo-go" disabled={item.busy} onClick={item.onClick} aria-label={item.title} title={item.title}>
                      <Icon name={item.icon} size={15} />
                    </button>
                  )}
                </div>
              ))
            )}
            <div className="p-pending-foot">
              <span>{activeJobCount > 0 ? t('home.bgTasksRunning', { count: activeJobCount }) : t('home.noBgTasks')}</span>
              <Link to="/jobs" className="p-btn p-btn-text">{t('home.viewTasksArrow')}</Link>
            </div>
          </aside>
        </div>
      ) : (
        !loading && !error && (
          <div className="p-first-run-card">
            <h2>{t('home.noProjects')}</h2>
            {canCreateProject && (
              <div className="p-hero-actions">
                <button type="button" className="p-btn p-btn-ghost" onClick={() => setCreateMode('import')}>{t('home.importPpt')}</button>
                <button type="button" className="p-btn p-btn-primary" onClick={() => setCreateMode('new')}>{t('home.newNarration')}</button>
              </div>
            )}
          </div>
        )
      )}

      {projects.length > 0 && (
        <section>
          <div className="p-section-head">
            <h2>{t('home.recentProjects')}</h2>
            <Link to="/projects" className="p-btn p-btn-text">{t('home.viewAll')} →</Link>
          </div>
          <div className="p-project-grid home-recent-grid" data-testid="home-recent-grid">
            {projects.slice(0, 4).map((p) => (
              <ProjectGalleryCard key={p.id} project={p} summary={summaries[p.id]} activeJob={activeJobByProject[p.id]} />
            ))}
          </div>
        </section>
      )}

      {createMode && (
        <Suspense fallback={null}>
          <ProjectCreateModal
            identity={identity}
            mode={createMode}
            onClose={() => setCreateMode(null)}
            onChanged={() => { setReloadKey((k) => k + 1); reloadSummaries(); }}
          />
        </Suspense>
      )}
    </div>
  );
}
