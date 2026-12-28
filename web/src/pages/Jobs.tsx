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

// worker 实际写入的步骤类型（app/ingest.go "pages"、app/scriptdraft.go "page"（逐页成稿）、
// app/narration.go "tts_segment"/"timeline"、app/export.go "export"）。step_type 在库内是自由文本，
// 未登记的取值在筛选里按原文出现，不猜测翻译。
const KNOWN_STEP_TYPES = ['pages', 'page', 'tts_segment', 'timeline', 'export'];

const SORT_KEYS: JobListSort[] = ['created', 'updated', 'phase', 'pages'];

// stateClass：'JOB_STATE_QUEUED' → 'queued'。
// CSS 变体是 .state-tag.queued / .retry_wait / .unknown_provider_result 等；
// 此前直接 `job.state.toLowerCase()` 会得到 'job_state_queued'，永远匹配不到任何规则，
// 于是状态标签一直只有默认外观、没有任何状态配色。
const stateClass = (state: JobState) => state.replace(/^JOB_STATE_/, '').toLowerCase();

// jobRevisionNo 从任务输入快照解析源版本号（不同 kind 的字段名不同）；解析失败返回 0。
function jobRevisionNo(snapshot: string): number {
  if (!snapshot) return 0;
  try {
    const s = JSON.parse(snapshot) as Record<string, unknown>;
    for (const k of ['revisionNo', 'revision_no', 'sourceRevisionNo', 'source_revision_no', 'inputRevision']) {
      const v = s[k];
      if (typeof v === 'number' && v > 0) return v;
      if (typeof v === 'string' && Number(v) > 0) return Number(v);
    }
  } catch {
    /* 非 JSON 快照，忽略 */
  }
  return 0;
}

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
  // B4-M6a/M6b：范围（批量 summary）与阶段（列表行的 phase）、详情（步骤/traceId）。
  // 失败一律显式报错 + 重试入口，不落成"没有数据"（A26）。
  const [extras, setExtras] = useState<Record<string, JobExtras>>({});
  const [extrasError, setExtrasError] = useState('');
  const [phaseCounts, setPhaseCounts] = useState<Record<string, number> | null>(null);
  const [phaseCountsError, setPhaseCountsError] = useState('');
  const [detail, setDetail] = useState<JobDetail | null>(null);
  const [detailError, setDetailError] = useState('');
  const [detailLoading, setDetailLoading] = useState(false);
  // 项目元信息（标题/当前版本）映射，用于列表显示“哪个 PPT / 版本”。
  const [projectMeta, setProjectMeta] = useState<Record<string, Project>>({});

  // 筛选/排序条件写在 URL（对齐设计方案 §206「筛选条件写 URL」），因此刷新/分享链接能保持视图。
  // 这里都收敛成原始字符串再使用：route.query 每次渲染都是新对象，直接作依赖会反复触发请求。
  const phaseFilter = route.query.get('phase') ?? '';
  const rawSort = route.query.get('sort') ?? '';
  const sortKey: JobListSort = (SORT_KEYS as string[]).includes(rawSort) ? (rawSort as JobListSort) : 'created';
  const rawDir = route.query.get('dir');
  // 方向缺省值随排序键而变：时间类「新→旧」(desc)，阶段/页数类「小→大」(asc) 更符合直觉。
  const sortDir: 'asc' | 'desc' =
    rawDir === 'asc' || rawDir === 'desc' ? rawDir : sortKey === 'phase' || sortKey === 'pages' ? 'asc' : 'desc';

  const currentPage = pages[pageIndex];
  const currentJobs = currentPage?.jobs ?? [];
  const allJobs = useMemo(() => pages.flatMap((page) => page.jobs), [pages]);
  // 依赖用「ID 串」而非数组：currentJobs 在无数据时是每渲染新建的空数组，直接作依赖会反复触发请求。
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

  const fetchPage = useCallback(
    (cursor?: string) =>
      getJobsPage(identity, {
        phase: phaseFilter || undefined,
        sort: sortKey,
        desc: sortDir === 'desc',
        pageSize,
        cursor
      }),
    [identity, phaseFilter, sortKey, sortDir, pageSize]
  );

  // 加载第一页（初始化 / 筛选、排序、每页数量变化时重置分页）。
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

  useEffect(() => {
    void loadFirst();
  }, [loadFirst]);

  // 按需加载当前页缺失项目的详情（仅用于 currentRevision 比对）；标题直接来自行内 projectName，
  // 不再分页拉取最多 500 个全量项目做映射。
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
        for (const entry of entries) {
          if (entry) next[entry[0]] = entry[1];
        }
        return next;
      });
    });
    return () => {
      cancelled = true;
    };
  }, [identity, currentProjectKey]);

  // 只重拉当前页（cursor 即上一页 nextCursor），不再按 0..pageIndex 串行重拉全部翻过的页。
  // silent=true（后台轮询）时不弹页面错误横幅，并把错误抛给 usePolling 触发指数退避。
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
      if (pageIndex >= prev.length) {
        if (pageIndex !== 0) return [data];
        return [data];
      }
      const next = prev.slice();
      next[pageIndex] = data;
      return next;
    });
    if (pageIndex >= pages.length && pageIndex !== 0) setPageIndex(0);
    setPhaseCounts(data.phaseCounts ?? null);
    setPhaseCountsError(data.phaseCountsError ? t('jobs.phaseCountsFailed') : '');
  }, [fetchPage, pageIndex, pages, t]);

  // 批量取当前页任务的范围（单次请求，避免逐任务查询）。
  const loadExtras = useCallback(async () => {
    if (!pageJobKey) {
      setExtras({});
      setExtrasError('');
      return;
    }
    const { data, error: loadError } = await settle(() => getJobsSummary(identity, pageJobKey.split(',')));
    if (!data) {
      // 两种状态必须可区分：加载失败（本分支，显式报错 + 重试）/ 范围缺失（单元格显示 —）。
      setExtras({});
      setExtrasError(describeApiError(loadError, t('jobs.extrasLoadFailed'), t));
      return;
    }
    setExtrasError('');
    setExtras(data.jobs ?? {});
  }, [identity, pageJobKey, t]);

  useEffect(() => {
    void loadExtras();
  }, [loadExtras]);

  // 将 WatchEvents 推送的单个任务更新合并进已加载的分页（按 jobId 定位），未在当前页的任务忽略（下次轮询会补齐）。
  const applyJobUpdate = useCallback((updated: Job) => {
    setPages((prev) =>
      prev.map((page) => {
        const idx = page.jobs.findIndex((j) => j.jobId === updated.jobId);
        if (idx === -1) return page;
        const jobs = page.jobs.slice();
        // 展开顺序很重要：流式消息来自 proto Job，**不含 phase**；若整行替换会把阶段列清空。
        jobs[idx] = { ...jobs[idx], ...updated };
        return { ...page, jobs };
      })
    );
  }, []);

  // 每 5 秒轮询活跃任务（后台压低频率由文档说明，这里统一 5s）。WatchEvents 流优先，此为断线兜底。
  // 统一轮询 hook：页面隐藏时暂停、失败指数退避；无活跃任务（enabled=false）时不持有定时器。
  const hasActiveJobs = currentJobs.some((job) => activeStates.includes(job.state));
  // 直接返回 refreshLoaded 的 Promise 以让 usePolling 捕获失败并退避；后台轮询静默失败不刷错误横幅。
  usePolling(() => refreshLoaded(true), { intervalMs: 5000, enabled: hasActiveJobs && !live });

  // 实时流收敛：仅当「当前页有活跃任务且只属于 1 个项目」时持有 1 条流（杜绝按项目开 N 条流占满
  // HTTP/1.1 的 6 条浏览器连接）。多项目页/无活跃任务时直接用 5s 轮询（流健康时轮询暂停）。
  const watchKey = useMemo(() => {
    if (!hasActiveJobs) return '';
    const pids = Array.from(new Set(currentJobs.map((j) => j.projectId))).filter(Boolean);
    return pids.length === 1 ? pids[0] : '';
  }, [currentJobs, hasActiveJobs]);
  useEffect(() => {
    const pid = watchKey;
    if (!pid) {
      setLive(false);
      return;
    }
    const ac = new AbortController();
    let retryTimer: number | undefined;
    let lastSeq = 0;
    const open = (afterSeq: number, attempt: number) => {
      if (ac.signal.aborted) return;
      watchJobEvents(
        identity,
        pid,
        afterSeq,
        {
          onEvent: (ev: JobEventMessage) => {
            lastSeq = ev.seq;
            setLive(true);
            applyJobUpdate(ev.job);
          },
          onError: (err: unknown) => {
            if (ac.signal.aborted) return;
            setLive(false); // 流断开后立即恢复轮询兜底
            const code = (err as { code?: string }).code;
            if (code === 'unimplemented' || attempt >= 3) return;
            const delay = Math.min(1000 * 2 ** attempt, 8000);
            retryTimer = window.setTimeout(() => open(lastSeq, attempt + 1), delay);
          }
        },
        ac.signal
      );
    };
    open(0, 0);
    return () => {
      if (retryTimer !== undefined) window.clearTimeout(retryTimer);
      ac.abort();
      setLive(false);
    };
  }, [identity, watchKey, applyJobUpdate]);

  // 深链接选中任务的详情（可能不在当前页）。
  useEffect(() => {
    if (!selectedJobId) {
      setSelected(null);
      return;
    }
    const found = allJobs.find((job) => job.jobId === selectedJobId);
    if (found) setSelected(found);
  }, [selectedJobId, allJobs]);

  // 详情扩展信息（步骤/traceId/范围）：选中任务时拉取；失败时保留基于 Job 的字段并显式报错（A26）。
  // 用请求序号丢弃过期响应：快速切换任务（或反复点重试）时，先发出的慢响应不得覆盖后发出的结果。
  const detailSeqRef = useRef(0);
  const loadDetail = useCallback(
    async (jobId: string) => {
      const seq = (detailSeqRef.current += 1);
      setDetailLoading(true);
      setDetailError('');
      const { data, error: loadError } = await settle(() => getJobDetail(identity, jobId));
      if (seq !== detailSeqRef.current) return; // 已有更新的请求在途 → 丢弃本次结果
      setDetailLoading(false);
      if (!data) {
        setDetail(null);
        setDetailError(describeApiError(loadError, t('jobs.detailLoadFailed'), t));
        return;
      }
      setDetail(data);
    },
    [identity, t]
  );

  useEffect(() => {
    if (!selectedJobId) {
      detailSeqRef.current += 1; // 取消在途请求的写入权
      setDetail(null);
      setDetailError('');
      setDetailLoading(false);
      return;
    }
    void loadDetail(selectedJobId);
  }, [selectedJobId, loadDetail]);

  const goNext = async () => {
    if (!currentPage?.nextCursor || loading) return;
    const nextIndex = pageIndex + 1;
    if (nextIndex < pages.length) {
      setPageIndex(nextIndex);
      return;
    }
    setLoading(true);
    setError('');
    const { data, error: loadError } = await settle(() => fetchPage(currentPage.nextCursor));
    setLoading(false);
    if (!data) {
      setError(describeApiError(loadError, t('jobs.loadFailed'), t));
      return;
    }
    setPages((prev) => [...prev, data]);
    setPageIndex(nextIndex);
  };

  const goPrev = () => {
    if (pageIndex > 0) setPageIndex(pageIndex - 1);
  };

  const onCancel = async (job: Job) => {
    const { error: cancelError } = await settle(() => cancelJob(identity, job.jobId));
    if (cancelError) {
      setError(describeApiError(cancelError, t('jobs.cancelFailed'), t));
      return;
    }
    setError('');
    void refreshLoaded();
  };

  const onRetry = async (job: Job) => {
    const { error: retryError } = await settle(() => retryFailedJob(identity, job.jobId));
    if (retryError) {
      setError(describeApiError(retryError, t('jobs.retryFailed'), t));
      return;
    }
    void refreshLoaded();
  };

  const activeCount = allJobs.filter((job) => activeStates.includes(job.state)).length;
  const selectedJob = selectedJobId ? (selected ?? allJobs.find((job) => job.jobId === selectedJobId) ?? null) : null;

  // 步骤类型是库内自由文本：未登记的类型显示原文（不做猜测性翻译）。
  const stepTypeLabel = (stepType: string) => (jobStepTypeKey[stepType] ? t(jobStepTypeKey[stepType]) : stepType);

  // 阶段筛选项 = 已知取值 ∪ 后端实际统计到的取值（含空阶段），未登记的按原文出现。
  const phaseOptions = (() => {
    const values = new Set<string>(Object.keys(phaseCounts ?? {}));
    KNOWN_STEP_TYPES.forEach((value) => values.add(value));
    return Array.from(values).map((value) => ({
      value,
      label: value === '' ? t('jobs.phaseNone') : stepTypeLabel(value),
      count: phaseCounts?.[value]
    }));
  })();

  // 范围摘要：以「性质 + 页数」表达，不把内部对象键或未识别的枚举当正常取值渲染。
  const scopeText = (scope: JobScope | undefined): string => {
    if (!scope) return t('common.none');
    switch (scope.kind) {
      case 'project':
        return t('enum.jobScope.project');
      case 'pages':
      case 'segments':
        return `${t(jobScopeKindKey[scope.kind])} · ${t('jobs.scopePages', { count: scope.pageCount })}`;
      case 'export':
        return scope.format ? t('jobs.scopeExport', { format: scope.format }) : t('enum.jobScope.export');
      default:
        return t('enum.jobScope.unknown');
    }
  };

  return (
    <div className="page-stack">
      <section className="page-header-row">
        <div>
          <span className="eyebrow">{t('jobs.eyebrow')}</span>
          <h1>{t('jobs.title')}</h1>
          <small className="page-sub">
            {activeCount > 0 ? t('jobs.active', { count: activeCount }) : t('jobs.idle')}
            {live && <span className="live-dot" title={t('jobs.live')} />}
          </small>
        </div>
        <div className="page-actions">
          <button type="button" className="button-ghost" onClick={() => void refreshLoaded()}>
            {t('common.refresh')}
          </button>
        </div>
      </section>

      {error && <p className="form-error" role="alert">{error}</p>}

      {selectedJob ? (
        <JobDetailPanel
          key={selectedJob.jobId}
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
          projectTitle={projectMeta[selectedJob.projectId]?.title}
          projectRevision={jobRevisionNo(selectedJob.inputSnapshot)}
          projectIsCurrent={projectMeta[selectedJob.projectId]?.currentRevision === jobRevisionNo(selectedJob.inputSnapshot)}
        />
      ) : null}

      <section className="panel">
        <header className="table-head">
          <h2>{t('jobs.listTitle')}</h2>
          <div className="pagination">
            <label className="page-size">
              {t('jobs.pageSize')}
              <select value={pageSize} onChange={(e) => setPageSize(Number(e.target.value))}>
                {PAGE_SIZES.map((size) => (
                  <option key={size} value={size}>
                    {size}
                  </option>
                ))}
              </select>
            </label>
            <button type="button" disabled={pageIndex === 0 || loading} onClick={goPrev}>
              {t('jobs.prevPage')}
            </button>
            <span className="page-indicator">{t('jobs.pageOf', { page: pageIndex + 1 })}</span>
            <button type="button" disabled={!currentPage?.nextCursor || loading} onClick={() => void goNext()}>
              {t('jobs.nextPage')}
            </button>
          </div>
        </header>

        {/* B4-M6b：阶段筛选 + 排序。条件写入 URL，刷新/分享后视图一致。 */}
        <div className="jobs-filters">
          <label className="filter-field">
            <span>{t('jobs.filterPhase')}</span>
            <select value={phaseFilter} onChange={(e) => updateQuery({ phase: e.target.value })}>
              <option value="">{t('jobs.filterAllPhases')}</option>
              {phaseOptions.map((option) => (
                <option key={option.value || '__none__'} value={option.value}>
                  {option.count === undefined ? option.label : `${option.label} (${option.count})`}
                </option>
              ))}
            </select>
          </label>
          <label className="filter-field">
            <span>{t('jobs.sortBy')}</span>
            <select value={sortKey} onChange={(e) => updateQuery({ sort: e.target.value, dir: '' })}>
              <option value="created">{t('jobs.sortCreated')}</option>
              <option value="updated">{t('jobs.sortUpdated')}</option>
              <option value="phase">{t('jobs.sortPhase')}</option>
              <option value="pages">{t('jobs.sortPages')}</option>
            </select>
          </label>
          <button
            type="button"
            className="filter-toggle"
            title={t('jobs.sortDirHint')}
            onClick={() => updateQuery({ dir: sortDir === 'desc' ? 'asc' : 'desc' })}
          >
            {sortDir === 'desc' ? t('jobs.sortDesc') : t('jobs.sortAsc')}
          </button>
          {/* 阶段计数读取失败不拖垮列表，但要明确说明（A26）。 */}
          {phaseCountsError && <small className="warn-note">{phaseCountsError}</small>}
        </div>

        {/* 范围读取失败：显式报错 + 重试，不把失败渲染成空白单元格（A26）。 */}
        {extrasError && (
          <LoadFailure error={extrasError} onRetry={() => void loadExtras()} retryLabel={t('common.retry')} />
        )}

        {loading && currentJobs.length === 0 ? (
          <p className="empty-state">{t('common.loading')}</p>
        ) : currentJobs.length === 0 ? (
          <p className="empty-state">{jobsEmptyText(t, phaseFilter)}</p>
        ) : (
          <div className="table-scroll">
          <table className="data-table">
            <thead>
              <tr>
                <th>{t('jobs.colProject')}</th>
                <th>{t('jobs.colType')}</th>
                <th>{t('jobs.colScope')}</th>
                <th title={t('jobs.colPhaseHint')}>{t('jobs.colPhase')}</th>
                <th>{t('jobs.colState')}</th>
                <th>{t('jobs.colProgress')}</th>
                <th>{t('jobs.colSubmitted')}</th>
                <th className="col-actions">{t('jobs.colActions')}</th>
              </tr>
            </thead>
            <tbody>
              {currentJobs.map((job) => {
                const extra = extras[job.jobId];
                return (
                  <tr key={job.jobId} className={job.state === 'JOB_STATE_SUCCEEDED' ? 'row-muted' : ''}>
                    <td>
                      {(() => {
                        const meta = projectMeta[job.projectId];
                        const revNo = jobRevisionNo(job.inputSnapshot);
                        const isCurrent = !!meta && revNo === meta.currentRevision;
                        const to = `/projects/${job.projectId}/editor${revNo > 0 && !isCurrent ? `?rev=${revNo}` : ''}`;
                        return (
                          <>
                            <Link to={to} className="cell-project" title={job.projectId}>
                              {meta?.title ?? job.projectName ?? job.projectId.slice(0, 12)}
                            </Link>
                            <small className="cell-sub block-sub">
                              {revNo > 0 ? `v${revNo}` : t('common.none')}
                              {isCurrent ? ` · ${t('jobs.currentVersion')}` : ''}
                            </small>
                          </>
                        );
                      })()}
                    </td>
                    <td>
                      <strong className="nowrap-ellipsis">{jobKindKey[job.kind] ? t(jobKindKey[job.kind]) : job.kind}</strong>
                      <small className="cell-sub block-sub">{job.jobId.slice(0, 12)}</small>
                    </td>
                    <td>
                      {scopeText(extra?.scope)}
                      {extra?.scope && extra.scope.pageCount > extra.scope.affectedPages.length && (
                        <small className="cell-sub block-sub">
                          {t('jobs.pagesTruncated', { count: extra.scope.affectedPages.length, total: extra.scope.pageCount })}
                        </small>
                      )}
                    </td>
                    <td title={t('jobs.colPhaseHint')}>
                      {/* 阶段来自 jobs.phase（与后端排序/筛选同一来源）；尚无步骤时为空（显示 —，不伪造阶段）。 */}
                      {job.phase ? stepTypeLabel(job.phase) : t('common.none')}
                    </td>
                    <td>
                      <span className={`state-tag ${stateClass(job.state)}`}>{t(jobStateKey[job.state])}</span>
                      {job.attempt > 1 && <small className="cell-sub block-sub">{`${t('jobs.colAttempt')} ${job.attempt}`}</small>}
                      {job.lastError && (
                        <small className="cell-sub block-sub">
                          {t('jobs.failureReason', { msg: formatNarrationPageFailure(job.lastError.message, [], t) })}
                        </small>
                      )}
                    </td>
                    <td>{job.progressPercent >= 0 ? `${job.progressPercent}%` : '—'}</td>
                    <td>{new Date(job.createdAtUnix * 1000).toLocaleString()}</td>
                    <td className="col-actions">
                      <div className="row-actions">
                        <Link to={`/jobs?job=${job.jobId}`} className="button-ghost" title={t('jobs.detail')}>
                          {t('common.details')}
                        </Link>
                        {canCancel.includes(job.state) && (
                          <button type="button" onClick={() => void onCancel(job)} title={t('jobs.cancelJob')}>
                            {t('jobs.cancel')}
                          </button>
                        )}
                        {canRetry.includes(job.state) && (
                          <button type="button" onClick={() => void onRetry(job)} title={t('jobs.retryJob')}>
                            {t('jobs.retry')}
                          </button>
                        )}
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
          </div>
        )}
      </section>
    </div>
  );
}

// jobsEmptyText：区分「没有任务」与「筛选后没有结果」——后者必须提示是筛选造成的，
// 否则用户会以为任务丢了。
function jobsEmptyText(t: (key: string) => string, phaseFilter: string): string {
  return phaseFilter ? t('jobs.emptyFiltered') : t('jobs.empty');
}

// JobDetailPanel 渲染单个任务详情（B4-M6a 扩充：范围/受影响页/输入版本/traceId/执行步骤）。
function JobDetailPanel({
  identity,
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
                  void downloadArtifactById(identity, detail.artifactId!, exportFormat)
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
