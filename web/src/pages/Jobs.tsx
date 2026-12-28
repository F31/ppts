import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { usePolling } from '../hooks/usePolling';
import {
  cancelJob,
  getJobDetail,
  getJobsPage,
  getJobsSummary,
  getProject,
  retryFailedJob,
  watchJobEvents,
  type ClientIdentity,
  type JobDetail,
  type JobEventMessage,
  type JobExtras,
  type JobListRow,
  type JobListSort,
  type JobScope,
  type JobsPageResult
} from '../api';
import { describeApiError, settle } from '../apiError';
import { useI18n } from '../i18n';
import { Link, navigate, useRoute } from '../router';
import { LoadFailure } from '../components/LoadFailure';
import { ArtifactPreviewModal } from '../components/ArtifactPreviewModal';
import { downloadArtifactById } from '../artifactDownload';
import { Icon } from '../components/Icon';
import { jobKindKey, jobScopeKindKey, jobStateKey, jobStepStateKey, jobStepTypeKey, type Job, type JobState, type Project } from '../types';
import { formatNarrationPageFailure } from '../narrationFailure';
import { affectedPageText, stepSubjectHeading } from '../jobStepLabel';

const activeStates: JobState[] = [
  'JOB_STATE_QUEUED',
  'JOB_STATE_RUNNING',
  'JOB_STATE_RETRY_WAIT',
  'JOB_STATE_CANCEL_REQUESTED',
  'JOB_STATE_UNKNOWN_PROVIDER_RESULT'
];
const canCancel: JobState[] = [...activeStates];
const canRetry: JobState[] = ['JOB_STATE_FAILED', 'JOB_STATE_UNKNOWN_PROVIDER_RESULT', 'JOB_STATE_CANCELED'];
const PAGE_SIZES = [10, 20, 30];
const KNOWN_STEP_TYPES = ['pages', 'page', 'tts_segment', 'timeline', 'export'];
const SORT_KEYS: JobListSort[] = ['created', 'updated', 'phase', 'pages'];

const stateClass = (state: JobState) => state.replace(/^JOB_STATE_/, '').toLowerCase();

function jobRevisionNo(snapshot: string): number {
  if (!snapshot) return 0;
  try {
    const s = JSON.parse(snapshot) as Record<string, unknown>;
    for (const k of ['revisionNo', 'revision_no', 'sourceRevisionNo', 'source_revision_no', 'inputRevision']) {
      const v = s[k];
      if (typeof v === 'number' && v > 0) return v;
      if (typeof v === 'string' && Number(v) > 0) return Number(v);
    }
  } catch { /* ignore */ }
  return 0;
}

function clockDuration(seconds: number): string {
  const s = Math.max(0, Math.round(seconds));
  const m = Math.floor(s / 60);
  return `${String(m).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`;
}

function kindIcon(kind: string): 'download' | 'mic' | 'sparkles' | 'file' | 'edit' {
  if (kind === 'export') return 'download';
  if (kind === 'narration') return 'mic';
  if (kind === 'script_draft' || kind === 'animation_prefill') return 'sparkles';
  return 'file';
}

type StageChip = { key: string; label: string; state: 'done' | 'now' | 'todo' };

function stageChain(detail: JobDetail | undefined, progress: number, labelType: (t: string) => string): StageChip[] {
  if (detail && detail.steps.length > 0) {
    const groups = new Map<string, { total: number; done: number }>();
    for (const st of detail.steps) {
      const g = groups.get(st.stepType) ?? { total: 0, done: 0 };
      g.total += 1;
      if (st.state === 'success' || st.state === 'skipped') g.done += 1;
      groups.set(st.stepType, g);
    }
    const entries = Array.from(groups.entries()).slice(0, 4);
    let markedCurrent = false;
    return entries.map(([type, g]) => {
      const lt = labelType(type);
      if (g.done >= g.total) return { key: type, label: `${lt} ✓`, state: 'done' as const };
      if (!markedCurrent) {
        markedCurrent = true;
        return { key: type, label: progress >= 0 ? `${lt} ${progress}%` : lt, state: 'now' as const };
      }
      return { key: type, label: lt, state: 'todo' as const };
    });
  }
  
  return [];
}

type StatusFilter = 'all' | 'success' | 'failed';

export function Jobs({ identity }: { identity: ClientIdentity }) {
  const route = useRoute();
  const { t } = useI18n();
  const selectedJobId = route.query.get('job');
  const [pages, setPages] = useState<JobsPageResult[]>([]);
  const [pageIndex, setPageIndex] = useState(0);
  const [pageSize, setPageSize] = useState(10);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [selected, setSelected] = useState<JobListRow | null>(null);
  const [live, setLive] = useState(false);
  const [extras, setExtras] = useState<Record<string, JobExtras>>({});
  const [extrasError, setExtrasError] = useState('');
  const [phaseCounts, setPhaseCounts] = useState<Record<string, number> | null>(null);
  const [phaseCountsError, setPhaseCountsError] = useState('');
  const [detail, setDetail] = useState<JobDetail | null>(null);
  const [detailError, setDetailError] = useState('');
  const [detailLoading, setDetailLoading] = useState(false);
  const [projectMeta, setProjectMeta] = useState<Record<string, Project>>({});
  const [activeDetails, setActiveDetails] = useState<Record<string, JobDetail>>({});
  const [rowBusyId, setRowBusyId] = useState('');
  const [rowActionError, setRowActionError] = useState('');
  const [previewArtifact, setPreviewArtifact] = useState<{ artifactId: string; format: string; title?: string } | null>(null);
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));

  const phaseFilter = route.query.get('phase') ?? '';
  const rawSort = route.query.get('sort') ?? '';
  const sortKey: JobListSort = (SORT_KEYS as string[]).includes(rawSort) ? (rawSort as JobListSort) : 'created';
  const rawDir = route.query.get('dir');
  const sortDir: 'asc' | 'desc' = rawDir === 'asc' || rawDir === 'desc' ? rawDir : sortKey === 'phase' || sortKey === 'pages' ? 'asc' : 'desc';
  const statusFilter = (route.query.get('status') ?? 'all') as StatusFilter;

  const currentPage = pages[pageIndex];
  const currentJobs = currentPage?.jobs ?? [];
  const allJobs = useMemo(() => pages.flatMap((page) => page.jobs), [pages]);
  const pageJobKey = useMemo(() => currentJobs.map((job) => job.jobId).join(','), [currentJobs]);

  const updateQuery = (patch: Record<string, string>) => {
    const query = new URLSearchParams(route.query);
    Object.entries(patch).forEach(([key, value]) => {
      if (value) query.set(key, value);
      else query.delete(key);
    });
    const qs = query.toString();
    navigate(qs ? `/jobs?${qs}` : '/jobs');
  };

  const jobDetailLink = (jobId: string) => {
    const query = new URLSearchParams(route.query);
    query.set('job', jobId);
    return `/jobs?${query.toString()}`;
  };

  const fetchPage = useCallback(
    (cursor?: string) => getJobsPage(identity, { phase: phaseFilter || undefined, sort: sortKey, desc: sortDir === 'desc', pageSize, cursor }),
    [identity, phaseFilter, sortKey, sortDir, pageSize]
  );

  const loadFirst = useCallback(async () => {
    setLoading(true);
    setError('');
    const { data, error: loadError } = await settle(() => fetchPage());
    setLoading(false);
    if (!data) {
      setPages([]);
      setError(describeApiError(loadError, t('jobs.loadFailed'), t));
      return;
    }
    setPages([data]);
    setPageIndex(0);
    setPhaseCounts(data.phaseCounts ?? null);
    setPhaseCountsError(data.phaseCountsError ? t('jobs.phaseCountsFailed') : '');
  }, [fetchPage, t]);

  useEffect(() => { void loadFirst(); }, [loadFirst]);

  const currentProjectKey = useMemo(
    () => Array.from(new Set(currentJobs.map((j) => j.projectId))).filter(Boolean).sort().join(','),
    [currentJobs]
  );
  const metaRef = useRef(projectMeta);
  metaRef.current = projectMeta;
  useEffect(() => {
    const missing = currentProjectKey ? currentProjectKey.split(',').filter((id) => !metaRef.current[id]) : [];
    if (missing.length === 0) return;
    let cancelled = false;
    void Promise.all(missing.map((id) => getProject(identity, id).then((p) => [id, p] as const).catch(() => null))).then((entries) => {
      if (cancelled) return;
      setProjectMeta((prev) => {
        const next = { ...prev };
        for (const entry of entries) if (entry) next[entry[0]] = entry[1];
        return next;
      });
    });
    return () => { cancelled = true; };
  }, [identity, currentProjectKey]);

  const refreshLoaded = useCallback(async (silent = false) => {
    if (!silent) setError('');
    const cursor = pageIndex > 0 ? pages[pageIndex - 1]?.nextCursor : undefined;
    const { data, error: loadError } = await settle(() => fetchPage(cursor));
    if (!data) {
      if (silent && loadError) throw loadError;
      setError(describeApiError(loadError, t('jobs.loadFailed'), t));
      return;
    }
    setPages((prev) => {
      const next = prev.slice();
      if (pageIndex >= prev.length) return [data];
      next[pageIndex] = data;
      return next;
    });
    setPhaseCounts(data.phaseCounts ?? null);
    setPhaseCountsError(data.phaseCountsError ? t('jobs.phaseCountsFailed') : '');
  }, [fetchPage, pageIndex, pages.length, t]);

  const loadExtras = useCallback(async () => {
    if (!pageJobKey) { setExtras({}); setExtrasError(''); return; }
    const { data, error: loadError } = await settle(() => getJobsSummary(identity, pageJobKey.split(',')));
    if (!data) {
      setExtras({});
      setExtrasError(describeApiError(loadError, t('jobs.extrasLoadFailed'), t));
      return;
    }
    setExtrasError('');
    setExtras(data.jobs ?? {});
  }, [identity, pageJobKey, t]);

  useEffect(() => { void loadExtras(); }, [loadExtras]);

  const applyJobUpdate = useCallback((updated: Job) => {
    setPages((prev) => prev.map((page) => {
      const idx = page.jobs.findIndex((j) => j.jobId === updated.jobId);
      if (idx === -1) return page;
      const jobs = page.jobs.slice();
      jobs[idx] = { ...jobs[idx], ...updated };
      return { ...page, jobs };
    }));
  }, []);

  const activeJobs = useMemo(() => currentJobs.filter((j) => activeStates.includes(j.state)).slice(0, 4), [currentJobs]);
  const activeIdsKey = activeJobs.map((j) => j.jobId).join(',');

  const refreshActiveDetails = useCallback(async () => {
    if (!activeIdsKey) { setActiveDetails({}); return; }
    const ids = activeIdsKey.split(',');
    const results = await Promise.all(ids.map((id) => settle(() => getJobDetail(identity, id))));
    const map: Record<string, JobDetail> = {};
    results.forEach((r, i) => { if (r.data) map[ids[i]] = r.data; });
    setActiveDetails(map);
  }, [identity, activeIdsKey]);

  useEffect(() => { void refreshActiveDetails(); }, [refreshActiveDetails]);

  const hasActiveJobs = currentJobs.some((job) => activeStates.includes(job.state));
  useEffect(() => {
    if (!hasActiveJobs) return;
    setNowSec(Math.floor(Date.now() / 1000));
    const timer = window.setInterval(() => setNowSec(Math.floor(Date.now() / 1000)), 1000);
    return () => window.clearInterval(timer);
  }, [hasActiveJobs]);

  usePolling(
    async () => { await Promise.all([refreshLoaded(true), refreshActiveDetails()]); },
    { intervalMs: 5000, enabled: hasActiveJobs && !live }
  );

  const watchKey = useMemo(() => {
    if (!hasActiveJobs) return '';
    const pids = Array.from(new Set(currentJobs.map((j) => j.projectId))).filter(Boolean);
    return pids.length === 1 ? pids[0] : '';
  }, [currentJobs, hasActiveJobs]);

  useEffect(() => {
    const pid = watchKey;
    if (!pid) { setLive(false); return; }
    const ac = new AbortController();
    let retryTimer: number | undefined;
    let lastSeq = 0;
    const open = (afterSeq: number, attempt: number) => {
      if (ac.signal.aborted) return;
      watchJobEvents(identity, pid, afterSeq, {
        onEvent: (ev: JobEventMessage) => { lastSeq = ev.seq; setLive(true); applyJobUpdate(ev.job); },
        onError: (err: unknown) => {
          if (ac.signal.aborted) return;
          setLive(false);
          const code = (err as { code?: string }).code;
          if (code === 'unimplemented' || attempt >= 3) return;
          const delay = Math.min(1000 * 2 ** attempt, 8000);
          retryTimer = window.setTimeout(() => open(lastSeq, attempt + 1), delay);
        }
      }, ac.signal);
    };
    open(0, 0);
    return () => { if (retryTimer !== undefined) window.clearTimeout(retryTimer); ac.abort(); setLive(false); };
  }, [identity, watchKey, applyJobUpdate]);

  useEffect(() => {
    if (!selectedJobId) { setSelected(null); return; }
    const found = allJobs.find((job) => job.jobId === selectedJobId);
    if (found) setSelected(found);
  }, [selectedJobId, allJobs]);

  const detailSeqRef = useRef(0);
  const loadDetail = useCallback(async (jobId: string) => {
    const seq = (detailSeqRef.current += 1);
    setDetailLoading(true);
    setDetailError('');
    const { data, error: loadError } = await settle(() => getJobDetail(identity, jobId));
    if (seq !== detailSeqRef.current) return;
    setDetailLoading(false);
    if (!data) { setDetail(null); setDetailError(describeApiError(loadError, t('jobs.detailLoadFailed'), t)); return; }
    setDetail(data);
  }, [identity, t]);

  useEffect(() => {
    if (!selectedJobId) {
      detailSeqRef.current += 1;
      setDetail(null); setDetailError(''); setDetailLoading(false);
      return;
    }
    void loadDetail(selectedJobId);
  }, [selectedJobId, loadDetail]);

  useEffect(() => {
    if (!selectedJobId) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') updateQuery({ job: '' }); };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedJobId]);

  const goNext = async () => {
    if (!currentPage?.nextCursor || loading) return;
    const nextIndex = pageIndex + 1;
    if (nextIndex < pages.length) { setPageIndex(nextIndex); return; }
    setLoading(true); setError('');
    const { data, error: loadError } = await settle(() => fetchPage(currentPage.nextCursor));
    setLoading(false);
    if (!data) { setError(describeApiError(loadError, t('jobs.loadFailed'), t)); return; }
    setPages((prev) => [...prev, data]);
    setPageIndex(nextIndex);
  };

  const onCancel = async (job: Job) => {
    const { error: cancelError } = await settle(() => cancelJob(identity, job.jobId));
    if (cancelError) { setError(describeApiError(cancelError, t('jobs.cancelFailed'), t)); return; }
    setError('');
    void refreshLoaded();
  };

  const onRetry = async (job: Job) => {
    const { error: retryError } = await settle(() => retryFailedJob(identity, job.jobId));
    if (retryError) { setError(describeApiError(retryError, t('jobs.retryFailed'), t)); return; }
    void refreshLoaded();
  };

  const exportFormatOf = (job: Job): string => {
    try { return JSON.parse(job.inputSnapshot || '{}').format || 'mp4'; } catch { return 'mp4'; }
  };

  const inlineDownload = async (job: JobListRow) => {
    setRowBusyId(job.jobId);
    setRowActionError('');
    try {
      const d = await getJobDetail(identity, job.jobId);
      if (!d.artifactId) throw new Error(t('jobs.artifactNotReady'));
      await downloadArtifactById(identity, d.artifactId, exportFormatOf(job), job.projectName || projectMeta[job.projectId]?.title);
    } catch (err) {
      setRowActionError(describeApiError(err, t('library.downloadFailed'), t));
    } finally {
      setRowBusyId('');
    }
  };

  const inlinePreview = async (job: JobListRow) => {
    setRowBusyId(job.jobId);
    setRowActionError('');
    try {
      const d = await getJobDetail(identity, job.jobId);
      if (!d.artifactId) throw new Error(t('jobs.artifactNotReady'));
      setPreviewArtifact({ artifactId: d.artifactId, format: exportFormatOf(job), title: job.projectName });
    } catch (err) {
      setRowActionError(describeApiError(err, t('library.loadFailed'), t));
    } finally {
      setRowBusyId('');
    }
  };

  const activeCount = currentJobs.filter((job) => activeStates.includes(job.state)).length;
  const selectedJob = selectedJobId ? (selected ?? allJobs.find((job) => job.jobId === selectedJobId) ?? null) : null;
  const stepTypeLabel = (stepType: string) => (jobStepTypeKey[stepType] ? t(jobStepTypeKey[stepType]) : stepType);
  const scopeText = (scope: JobScope | undefined): string => {
    if (!scope) return t('common.none');
    switch (scope.kind) {
      case 'project': return t('enum.jobScope.project');
      case 'pages':
      case 'segments': return `${t(jobScopeKindKey[scope.kind])} · ${t('jobs.scopePages', { count: scope.pageCount })}`;
      case 'export': return scope.format ? t('jobs.scopeExport', { format: scope.format }) : t('enum.jobScope.export');
      default: return t('enum.jobScope.unknown');
    }
  };

  const phaseOptions = (() => {
    const values = new Set<string>(Object.keys(phaseCounts ?? {}));
    KNOWN_STEP_TYPES.forEach((v) => values.add(v));
    return Array.from(values).map((value) => ({ value, label: value === '' ? t('jobs.phaseNone') : stepTypeLabel(value), count: phaseCounts?.[value] }));
  })();

  const statusCount = (f: StatusFilter) => {
    if (f === 'all') return currentJobs.length;
    if (f === 'success') return currentJobs.filter((j) => j.state === 'JOB_STATE_SUCCEEDED').length;
    return currentJobs.filter((j) => canRetry.includes(j.state)).length;
  };
  const filteredJobs = currentJobs.filter((j) => {
    if (statusFilter === 'success') return j.state === 'JOB_STATE_SUCCEEDED';
    if (statusFilter === 'failed') return canRetry.includes(j.state);
    return true;
  });

  return (
    <div className="jobs-center-page" data-testid="jobs-center">
      <header className="page-head">
        <div>
          <span className="eyebrow">Task Center</span>
          <h1 className="page-title">{t('jobs.centerTitle')}</h1>
          <p className="page-sub">{activeCount > 0 ? t('jobs.active', { count: activeCount }) : t('jobs.centerSub')}{live ? ` · ${t('jobs.live')}` : ''}</p>
        </div>
        <div className="page-actions">
          <button type="button" className="p-btn p-btn-ghost" onClick={() => { void refreshLoaded(); void refreshActiveDetails(); void loadExtras(); }}>
            <Icon name="refresh" size={15} />{t('jobs.refreshState')}
          </button>
        </div>
      </header>

      {error && <p className="form-error" role="alert">{error}</p>}
      {rowActionError && <p className="form-error" role="alert">{rowActionError}</p>}
      {extrasError && <LoadFailure error={extrasError} onRetry={() => void loadExtras()} retryLabel={t('common.retry')} />}
      {phaseCountsError && <small className="warn-note">{phaseCountsError}</small>}

      {activeJobs.length > 0 && (
        <div className="p-active-jobs" aria-label={t('jobs.activeCardsAria')}>
          {activeJobs.map((job) => {
            const chain = stageChain(activeDetails[job.jobId], job.progressPercent, stepTypeLabel);
            const pct = job.progressPercent >= 0 ? Math.max(0, Math.min(100, Math.round(job.progressPercent))) : null;
            const kindText = jobKindKey[job.kind] ? t(jobKindKey[job.kind]) : job.kind;
            const title = `${job.projectName || projectMeta[job.projectId]?.title || t('enum.jobScope.project')} · ${kindText}`;
            return (
              <article className="p-job-card" key={job.jobId} data-job-id={job.jobId}>
                <div className="p-job-card-top">
                  <span className="p-job-kind-icon amber"><Icon name={kindIcon(job.kind)} size={18} /></span>
                  <div className="p-job-card-info">
                    <div className="p-job-card-title">
                      <span title={title}>{title}</span>
                      <span className="p-badge amber">{t(jobStateKey[job.state])}</span>
                    </div>
                    <div className="p-job-card-sub">{job.phase ? `${t('jobs.colPhase')}: ${stepTypeLabel(job.phase)}` : scopeText(extras[job.jobId]?.scope)}</div>
                  </div>
                  <div className="p-job-percent">{pct !== null ? <>{pct}<small>%</small></> : '—'}</div>
                </div>
                <div className={`p-job-progress${job.kind !== 'export' ? ' amber' : ''}`}><i style={{ width: `${pct ?? 0}%` }} /></div>
                {chain.length > 0 && (
                  <div className="p-job-steps">
                    {chain.map((c, i) => (
                      <span key={c.key} style={{ display: 'contents' }}>
                        {i > 0 && <i aria-hidden="true">→</i>}
                        <span className={c.state === 'done' ? 'done' : c.state === 'now' ? 'now' : ''}>{c.label}</span>
                      </span>
                    ))}
                  </div>
                )}
                <div className="p-job-card-foot">
                  <span>{t('jobs.elapsedLabel', { time: clockDuration(nowSec - job.createdAtUnix) })}{extras[job.jobId]?.scope?.pageCount ? ` · ${t('jobs.scopePages', { count: extras[job.jobId].scope.pageCount })}` : ''}</span>
                  <div className="p-job-card-actions">
                    <Link to={jobDetailLink(job.jobId)} className="p-btn p-btn-text">{t('jobs.viewLog')}</Link>
                    {canCancel.includes(job.state) && (
                      <button type="button" className="p-btn p-btn-text" onClick={() => void onCancel(job)}>{t('jobs.cancel')}</button>
                    )}
                  </div>
                </div>
              </article>
            );
          })}
        </div>
      )}

      <section className="p-history-card">
        <div className="p-history-head">
          <h2>{t('jobs.historyTitle')}</h2>
          <div className="p-filters" role="group" aria-label={t('jobs.filterAria')}>
            {([
              { key: 'all', label: t('projects.filterAll') },
              { key: 'success', label: t(jobStateKey.JOB_STATE_SUCCEEDED) },
              { key: 'failed', label: t(jobStateKey.JOB_STATE_FAILED) }
            ] as Array<{ key: StatusFilter; label: string }>).map((c) => (
              <button
                key={c.key}
                type="button"
                className={`p-chip${statusFilter === c.key ? ' active' : ''}`}
                data-job-filter={c.key}
                onClick={() => updateQuery({ status: c.key === 'all' ? '' : c.key })}
              >
                {c.label} <span>{statusCount(c.key)}</span>
              </button>
            ))}
          </div>
        </div>

        <div className="p-history-subbar">
          <div className="p-subbar-filters">
            <label>
              <span>{t('jobs.filterPhase')}</span>
              <select value={phaseFilter} onChange={(e) => updateQuery({ phase: e.target.value })}>
                <option value="">{t('jobs.filterAllPhases')}</option>
                {phaseOptions.map((o) => <option key={o.value || '__none__'} value={o.value}>{o.count === undefined ? o.label : `${o.label} (${o.count})`}</option>)}
              </select>
            </label>
            <select aria-label={t('jobs.sortBy')} value={sortKey} onChange={(e) => updateQuery({ sort: e.target.value, dir: '' })}>
              <option value="created">{t('jobs.sortCreated')}</option>
              <option value="updated">{t('jobs.sortUpdated')}</option>
              <option value="phase">{t('jobs.sortPhase')}</option>
              <option value="pages">{t('jobs.sortPages')}</option>
            </select>
          </div>
          <div className="p-subbar-pager">
            <select aria-label={t('jobs.pageSize')} value={pageSize} onChange={(e) => setPageSize(Number(e.target.value))}>
              {PAGE_SIZES.map((n) => <option key={n} value={n}>{n}</option>)}
            </select>
            <button type="button" className="p-btn p-btn-text" disabled={pageIndex === 0 || loading} onClick={() => setPageIndex((i) => Math.max(0, i - 1))}>{t('jobs.prevPage')}</button>
            <span>{t('jobs.pageOf', { page: pageIndex + 1 })}</span>
            <button type="button" className="p-btn p-btn-text" disabled={!currentPage?.nextCursor || loading} onClick={() => void goNext()}>{t('jobs.nextPage')}</button>
          </div>
        </div>

        <div className="p-job-grid-head" aria-hidden="true">
          <span>{t('jobs.colProject')}</span><span>{t('jobs.colType')}</span><span>{t('jobs.durationCol')}</span><span>{t('jobs.doneTimeCol')}</span><span style={{ textAlign: 'right' }}>{t('jobs.colActions')}</span>
        </div>

        {loading && currentJobs.length === 0 ? (
          <p className="empty-state">{t('common.loading')}</p>
        ) : filteredJobs.length === 0 ? (
          <p className="p-job-empty">{statusFilter !== 'all' || phaseFilter ? t('jobs.emptyFiltered') : t('jobs.empty')}</p>
        ) : (
          filteredJobs.map((job) => {
            const kindText = jobKindKey[job.kind] ? t(jobKindKey[job.kind]) : job.kind;
            const projTitle = job.projectName || projectMeta[job.projectId]?.title || job.projectId.slice(0, 10);
            const duration = job.updatedAtUnix > job.createdAtUnix ? clockDuration(job.updatedAtUnix - job.createdAtUnix) : '—';
            const tone = job.state === 'JOB_STATE_SUCCEEDED' ? 'green' : canRetry.includes(job.state) ? 'danger' : 'amber';
            const busy = rowBusyId === job.jobId;
            return (
              <div className="p-job-history-row" key={job.jobId} data-job-state={job.state}>
                <div className="p-job-name">
                  <span className={`p-job-kind-icon small${canRetry.includes(job.state) ? ' amber' : ''}`}><Icon name={kindIcon(job.kind)} size={15} /></span>
                  <div>
                    <strong><Link to={jobDetailLink(job.jobId)} className="p-job-title-link">{projTitle} · {kindText}</Link></strong>
                    <span>{job.lastError && canRetry.includes(job.state) ? formatNarrationPageFailure(job.lastError.message, [], t).slice(0, 60) : scopeText(extras[job.jobId]?.scope)}</span>
                  </div>
                </div>
                <div className="p-job-cell sub">{job.phase ? stepTypeLabel(job.phase) : kindText}</div>
                <div className="p-job-cell">{duration}</div>
                <div className="p-job-cell sub">{job.state === 'JOB_STATE_SUCCEEDED' ? new Date(job.updatedAtUnix * 1000).toLocaleString() : '—'}</div>
                <div className="p-job-row-actions">
                  <span className={`p-badge ${tone}`}>{t(jobStateKey[job.state])}</span>
                  {job.state === 'JOB_STATE_SUCCEEDED' && job.kind === 'export' && (
                    <>
                      <button type="button" className="p-btn p-btn-ghost p-btn-sm" data-action="job-inline-download" disabled={busy} onClick={() => void inlineDownload(job)}>
                        {busy ? t('common.loading') : t('projects.downloadPpt')}
                      </button>
                      <button type="button" className="p-btn p-btn-text" disabled={busy} onClick={() => void inlinePreview(job)}>{t('library.preview')}</button>
                    </>
                  )}
                  {job.state === 'JOB_STATE_SUCCEEDED' && job.kind !== 'export' && (
                    <Link to={`/projects/${job.projectId}/editor`} className="p-btn p-btn-ghost p-btn-sm">{t('projects.view')}</Link>
                  )}
                  {canRetry.includes(job.state) && (
                    <button type="button" className="p-btn p-btn-primary p-btn-sm" data-action="job-inline-retry" onClick={() => void onRetry(job)}>{t('jobs.retry')}</button>
                  )}
                  {canCancel.includes(job.state) && (
                    <button type="button" className="p-btn p-btn-ghost p-btn-sm" onClick={() => void onCancel(job)}>{t('jobs.cancel')}</button>
                  )}
                </div>
              </div>
            );
          })
        )}
      </section>

      {selectedJob && (
        <div className="drawer-backdrop" role="presentation" onClick={() => updateQuery({ job: '' })}>
          <aside className="drawer-card job-detail-drawer" role="dialog" aria-modal="true" aria-label={t('jobs.detail')} onClick={(e) => e.stopPropagation()}>
            <JobDetailPanel
              onClose={() => updateQuery({ job: '' })}
              identity={identity}
              job={selectedJob}
              detail={detail}
              loading={detailLoading}
              loadError={detailError}
              scope={detail?.scope ?? extras[selectedJob.jobId]?.scope}
              stepTypeLabel={stepTypeLabel}
              scopeText={scopeText}
              onRetryLoad={() => void loadDetail(selectedJob.jobId)}
              onCancel={() => void onCancel(selectedJob)}
              onRetry={() => void onRetry(selectedJob)}
              canCancelJob={canCancel.includes(selectedJob.state)}
              canRetryJob={canRetry.includes(selectedJob.state)}
              projectTitle={projectMeta[selectedJob.projectId]?.title || selectedJob.projectName}
              projectRevision={jobRevisionNo(selectedJob.inputSnapshot)}
              projectIsCurrent={projectMeta[selectedJob.projectId]?.currentRevision === jobRevisionNo(selectedJob.inputSnapshot)}
            />
          </aside>
        </div>
      )}

      {previewArtifact && (
        <ArtifactPreviewModal
          identity={identity}
          artifactId={previewArtifact.artifactId}
          format={previewArtifact.format}
          title={previewArtifact.title}
          onClose={() => setPreviewArtifact(null)}
        />
      )}
    </div>
  );
}

// JobDetailPanel 渲染单个任务详情（B4-M6a 扩充：范围/受影响页/输入版本/traceId/执行步骤）。
function JobDetailPanel({
  identity,
  onClose,
  job,
  detail,
  loading,
  loadError,
  scope,
  stepTypeLabel,
  scopeText,
  onRetryLoad,
  onCancel,
  onRetry,
  canCancelJob,
  canRetryJob,
  projectTitle,
  projectRevision,
  projectIsCurrent
}: {
  onClose?: () => void;
  identity: ClientIdentity;
  job: Job;
  detail: JobDetail | null;
  loading: boolean;
  loadError: string;
  scope: JobScope | undefined;
  stepTypeLabel: (stepType: string) => string;
  scopeText: (scope: JobScope | undefined) => string;
  onRetryLoad: () => void;
  onCancel: () => void;
  onRetry: () => void;
  canCancelJob: boolean;
  canRetryJob: boolean;
  projectTitle?: string;
  projectRevision: number;
  projectIsCurrent: boolean;
}) {
  const { t } = useI18n();
  const [downloadingArtifact, setDownloadingArtifact] = useState(false);
  const [artifactPreviewOpen, setArtifactPreviewOpen] = useState(false);
  const [artifactActionError, setArtifactActionError] = useState('');
  const pages = scope?.affectedPages ?? [];
  const exportFormat = (() => {
    try {
      const parsed = JSON.parse(job.inputSnapshot || '{}') as { format?: string };
      return parsed.format || 'mp4';
    } catch {
      return 'mp4';
    }
  })();
  const truncated = !!scope && scope.pageCount > pages.length;
  return (
    <section className="panel job-detail">
      <header className="table-head">
        <div>
          <span className="eyebrow">{t('jobs.detailEyebrow')}</span>
          <h2>{(jobKindKey[job.kind] ? t(jobKindKey[job.kind]) : job.kind) + ' · ' + job.jobId}</h2>
        </div>
        <div className="row-actions">
          {detail?.artifactId && (
            <>
              <button
                type="button"
                className="button-primary"
                data-action="job-download-artifact"
                disabled={downloadingArtifact}
                onClick={() => {
                  setDownloadingArtifact(true);
                  setArtifactActionError('');
                  void downloadArtifactById(identity, detail.artifactId!, exportFormat, projectTitle)
                    .catch((err) => setArtifactActionError(describeApiError(err, t('library.downloadFailed'), t)))
                    .finally(() => setDownloadingArtifact(false));
                }}
              >
                {downloadingArtifact ? t('common.loading') : t('artifacts.download')}
              </button>
              <button type="button" className="button-ghost" data-action="job-preview-artifact" onClick={() => setArtifactPreviewOpen(true)}>
                {t('library.preview')}
              </button>
            </>
          )}
          <Link to={`/projects/${job.projectId}/editor`} className="button-ghost">
            {t('jobs.backToProject')}
          </Link>
          {onClose && (
            <button type="button" className="button-ghost" data-action="close-job-detail" onClick={onClose}>
              {t('common.close')}
            </button>
          )}
          {canCancelJob && (
            <button type="button" onClick={onCancel}>
              {t('jobs.cancelJob')}
            </button>
          )}
          {canRetryJob && (
            <button type="button" onClick={onRetry}>
              {t('jobs.retryJob')}
            </button>
          )}
        </div>
      </header>

      {loadError && (
        <LoadFailure error={loadError} onRetry={onRetryLoad} retryLabel={t('common.retry')} />
      )}
      {artifactActionError && <p className="form-error" role="alert">{artifactActionError}</p>}

      <dl className="detail-grid">
        <div>
          <dt>{t('jobs.fieldState')}</dt>
          <dd>
            <span className={`state-tag ${stateClass(job.state)}`}>{t(jobStateKey[job.state])}</span>
          </dd>
        </div>
        <div>
          <dt>{t('jobs.fieldProgress')}</dt>
          <dd>{job.progressPercent >= 0 ? `${job.progressPercent}%` : t('jobs.phaseUnknown')}</dd>
        </div>
        <div>
          <dt>{t('jobs.fieldProject')}</dt>
          <dd>{projectTitle ?? job.projectId}{projectRevision > 0 ? ` · v${projectRevision}${projectIsCurrent ? `（${t('jobs.currentVersion')}）` : ''}` : ''}</dd>
        </div>
        <div>
          <dt>{t('jobs.fieldScope')}</dt>
          <dd>{loading && !detail ? t('common.loading') : scopeText(scope)}</dd>
        </div>
        <div>
          <dt>{t('jobs.fieldPages')}</dt>
          <dd>
            {pages.length === 0
              ? t('common.none')
              : `${affectedPageText(pages, detail?.slideLabels, t)}${truncated ? ` ${t('jobs.pagesTruncated', { count: pages.length, total: scope?.pageCount ?? 0 })}` : ''}`}
          </dd>
        </div>
        <div>
          <dt>{t('jobs.fieldInputRevision')}</dt>
          {/* 快照未记录输入版本时为 0：显示 — 而不是伪造版本号。 */}
          <dd>{scope && scope.inputRevision > 0 ? scope.inputRevision : t('common.none')}</dd>
        </div>
        <div>
          <dt>{t('jobs.fieldTrace')}</dt>
          <dd>{detail?.traceId || t('common.none')}</dd>
        </div>
        <div>
          <dt>{t('jobs.fieldAttempt')}</dt>
          <dd>{job.attempt}</dd>
        </div>
        <div>
          <dt>{t('jobs.fieldCreated')}</dt>
          <dd>{new Date(job.createdAtUnix * 1000).toLocaleString()}</dd>
        </div>
        <div>
          <dt>{t('jobs.fieldUpdated')}</dt>
          <dd>{new Date(job.updatedAtUnix * 1000).toLocaleString()}</dd>
        </div>
        {job.lastError && (
          <div className="full-row">
            <dt>{t('jobs.fieldLastError')}</dt>
            <dd className="error-text">
              ({job.lastError.code}) {formatNarrationPageFailure(job.lastError.message, [], t)}
              {job.lastError.traceId && <small className="cell-sub block-sub">trace: {job.lastError.traceId}</small>}
            </dd>
          </div>
        )}
        {/* 原始快照折叠保留：详情页以可读摘要为主，原始 JSON 仍可追溯（不再作为主字段直接铺开）。 */}
        {job.inputSnapshot && (
          <div className="full-row">
            <dt>{t('jobs.fieldSnapshotRaw')}</dt>
            <dd>
              <details>
                <summary>{t('common.view')}</summary>
                <pre className="snapshot-raw">{job.inputSnapshot}</pre>
              </details>
            </dd>
          </div>
        )}
      </dl>

      <section className="steps-section">
        <header className="table-head">
          <h2>{t('jobs.stepsTitle')}</h2>
          <small className="page-sub">
            {detail && detail.stepTotal > 0 ? t('jobs.stepsTotal', { total: detail.stepTotal }) : ''}
            {detail?.stepsTruncated
              ? ` · ${t('jobs.stepsTruncated', { count: detail.steps.length, total: detail.stepTotal })}`
              : ''}
          </small>
        </header>

        {loading && !detail ? (
          <p className="empty-state">{t('common.loading')}</p>
        ) : detail?.stepsError ? (
          // 步骤不可用：「后端未提供该能力」与「读取失败」必须可区分，且都给重试入口。
          <div className="load-failure load-failure-stack" role="alert">
            <p className="form-error">
              {detail.stepsError === 'unsupported' ? t('jobs.stepsUnsupported') : t('jobs.stepsLoadFailed', { msg: t('err.unavailable') })}
            </p>
            {detail.stepsError !== 'unsupported' && (
              <button type="button" onClick={onRetryLoad}>
                {t('common.retry')}
              </button>
            )}
          </div>
        ) : !detail || detail.steps.length === 0 ? (
          <p className="empty-state">{t('jobs.stepsEmpty')}</p>
        ) : (
          <div className="steps-scroll">
            <table className="data-table">
              <thead>
                <tr>
                  <th>{t('jobs.stepsColSubject')}</th>
                  <th>{t('jobs.stepsColType')}</th>
                  <th>{t('jobs.stepsColState')}</th>
                  <th>{t('jobs.stepsColUpdated')}</th>
                  <th>{t('jobs.stepsColResult')}</th>
                </tr>
              </thead>
              <tbody>
                {detail.steps.map((step, index) => {
                  const heading = stepSubjectHeading(step, t);
                  return (
                  <tr key={`${step.stepType}-${step.updatedAtUnix}-${index}`}>
                    <td className="step-subject">
                      {heading ? <strong>{heading}</strong> : t('common.none')}
                      {step.summary ? <small className="cell-sub block-sub">{step.summary}</small> : null}
                      {step.reason ? <small className="cell-sub block-sub">{step.reason}</small> : null}
                    </td>
                    <td>{stepTypeLabel(step.stepType)}</td>
                    <td>
                      <span className={`state-tag step-${step.state}`}>
                        {jobStepStateKey[step.state] ? t(jobStepStateKey[step.state]) : step.state}
                      </span>
                    </td>
                    <td>{new Date(step.updatedAtUnix * 1000).toLocaleString()}</td>
                    {/* result_ref 是内部对象键，后端只回是否已产出。 */}
                    <td>{step.hasResult ? t('jobs.stepsHasResult') : t('common.none')}</td>
                  </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {artifactPreviewOpen && detail?.artifactId && (
        <ArtifactPreviewModal
          identity={identity}
          artifactId={detail.artifactId}
          format={exportFormat}
          onClose={() => setArtifactPreviewOpen(false)}
        />
      )}
    </section>
  );
}
