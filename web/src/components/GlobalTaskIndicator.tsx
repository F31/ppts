import { useCallback, useEffect, useRef, useState } from 'react';
import { listJobs } from '../api';
import type { Job } from '../types';
import { useSession } from '../session';
import { useI18n } from '../i18n';
import { usePolling } from '../hooks/usePolling';
import { Link } from '../router';
import { jobKindKey, jobStateKey, type JobState } from '../types';
import { Icon } from './Icon';

const ACTIVE_STATES = new Set<string>([
  'JOB_STATE_QUEUED',
  'JOB_STATE_RUNNING',
  'JOB_STATE_RETRY_WAIT',
  'JOB_STATE_CANCEL_REQUESTED',
  'JOB_STATE_UNKNOWN_PROVIDER_RESULT'
]);

function stateClass(state: JobState): string {
  return state.replace(/^JOB_STATE_/, '').toLowerCase();
}

export function GlobalTaskIndicator({ compact = false, onActiveCountChange }: { compact?: boolean; onActiveCountChange?: (count: number) => void } = {}) {
  const { identity } = useSession();
  const { t } = useI18n();
  const [jobs, setJobs] = useState<Job[]>([]);
  const [open, setOpen] = useState(false);
  const wrapRef = useRef<HTMLDivElement>(null);

  const refresh = useCallback(async () => {
    if (!identity) return;
    // 与首页 listJobs 共用短 TTL 缓存（相同 key 合并为一次请求），本组件自行截断展示条数。
    const list = await listJobs(identity);
    setJobs(list);
  }, [identity]);

  useEffect(() => {
    setJobs([]);
    setOpen(false);
    if (!identity) return;
    void refresh().catch(() => undefined);
  }, [identity, refresh]);

  const activeCount = jobs.filter((j) => ACTIVE_STATES.has(j.state)).length;
  useEffect(() => { onActiveCountChange?.(activeCount); }, [activeCount, onActiveCountChange]);
  usePolling(() => refresh(), { intervalMs: 8000, enabled: activeCount > 0, immediate: false });

  useEffect(() => {
    if (!open) return;
    const onDocClick = (e: MouseEvent) => {
      if (wrapRef.current && !wrapRef.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', onDocClick);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDocClick);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);

  const toggleOpen = () => {
    const next = !open;
    setOpen(next);
    if (next) void refresh().catch(() => undefined);
  };

  return (
    <div className="task-indicator" ref={wrapRef}>
      <button
        type="button"
        className={`task-indicator-trigger button-ghost${activeCount > 0 ? ' has-active' : ''}`}
        data-action="toggle-global-tasks"
        aria-haspopup="true"
        aria-expanded={open}
        aria-label={t('taskIndicator.label')}
        title={t('taskIndicator.label')}
        onClick={toggleOpen}
      >
        <Icon name="tasks" size={15} />
        {activeCount > 0 && !compact && <span className="task-indicator-badge">{activeCount > 99 ? '99+' : activeCount}</span>}
      </button>
      {open && (
        <div className="task-indicator-menu" role="dialog" aria-label={t('taskIndicator.label')}>
          <div className="task-indicator-head">
            <strong>{t('taskIndicator.label')}</strong>
            {activeCount > 0 && <span className="count-pill">{activeCount}</span>}
          </div>
          {jobs.length === 0 ? (
            <p className="cell-sub task-indicator-empty">{t('taskIndicator.empty')}</p>
          ) : (
            <ul className="task-indicator-list">
              {jobs.slice(0, 8).map((job) => (
                <li key={job.jobId}>
                  <Link to={`/jobs?job=${encodeURIComponent(job.jobId)}`} onClick={() => setOpen(false)}>
                    <div className="task-indicator-row-top">
                      <strong>{jobKindKey[job.kind] ? t(jobKindKey[job.kind]) : job.kind}</strong>
                      <span className={`state-tag ${stateClass(job.state)}`}>{t(jobStateKey[job.state] ?? jobStateKey.JOB_STATE_UNKNOWN_PROVIDER_RESULT)}</span>
                    </div>
                    {ACTIVE_STATES.has(job.state) ? (
                      <div className="task-indicator-progress">
                        <div className="one-draft-progress-bar"><span style={{ width: `${Math.max(0, Math.min(100, job.progressPercent || 0))}%` }} /></div>
                        <small>{Math.round(job.progressPercent || 0)}%</small>
                      </div>
                    ) : (
                      <small className="cell-sub">
                        {job.state === 'JOB_STATE_FAILED' && job.lastError?.message
                          ? job.lastError.message.slice(0, 80)
                          : new Date(job.updatedAtUnix * 1000).toLocaleTimeString()}
                      </small>
                    )}
                  </Link>
                </li>
              ))}
            </ul>
          )}
          <div className="task-indicator-foot">
            <Link to="/jobs" className="button-ghost" onClick={() => setOpen(false)}>{t('taskIndicator.viewAll')}</Link>
          </div>
        </div>
      )}
    </div>
  );
}
