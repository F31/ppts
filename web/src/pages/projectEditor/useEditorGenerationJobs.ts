import { useCallback, useRef, useState } from 'react';
import { listJobsPage, type ClientIdentity } from '../../api';
import { usePolling } from '../../hooks/usePolling';
import type { Job } from '../../types';
import { genActiveStates, genJobKinds } from './model';

export type EditorGenerationJobsState = {
  activeGenJobs: Job[];
  /** 任务入队后立即触发一次刷新（后台失败静默忽略，不影响入队流程）。 */
  refreshNow: () => void;
};

// 比较影响徽章展示的关键字段：未变化时复用原数组引用，避免每次轮询都触发整个编辑器重渲染。
function sameJobList(prev: Job[], next: Job[]): boolean {
  if (prev.length !== next.length) return false;
  for (let i = 0; i < prev.length; i++) {
    const a = prev[i], b = next[i];
    if (a.jobId !== b.jobId || a.state !== b.state || a.progressPercent !== b.progressPercent || a.kind !== b.kind) {
      return false;
    }
  }
  return true;
}

/**
 * 编辑器活跃生成任务（配音/讲稿）感知：
 * - 挂载先探测一次；仅在存在活跃生成任务时保持 5s 轮询，无活跃任务即停止定时轮询（不空挂 20s 后台请求）；
 * - intervalMs 固定为常量，避免活跃数变化时改变 intervalMs 触发 usePolling 立即重发一次请求；
 * - 配音任务由活跃转为结束时触发 onNarrationEnded（重建播放清单）；
 * - 轮询失败交给 usePolling 退避，不升级为页面错误（保持上一次结果）。
 */
export function useEditorGenerationJobs(
  identity: ClientIdentity,
  projectId: string,
  onNarrationEnded: () => void,
): EditorGenerationJobsState {
  const [activeGenJobs, setActiveGenJobs] = useState<Job[]>([]);
  const [checkedOnce, setCheckedOnce] = useState(false);
  const narrationActiveRef = useRef(false);
  const onEndRef = useRef(onNarrationEnded);
  onEndRef.current = onNarrationEnded;

  const fetchActiveGenJobs = useCallback(async () => {
    const page = await listJobsPage(identity, { projectId, pageSize: 20 });
    const active = page.jobs.filter((job) => genJobKinds.includes(job.kind) && genActiveStates.includes(job.state));
    const hadActiveNarration = narrationActiveRef.current;
    const hasActiveNarration = active.some((job) => job.kind === 'narration');
    narrationActiveRef.current = hasActiveNarration;
    setActiveGenJobs((prev) => (sameJobList(prev, active) ? prev : active));
    setCheckedOnce(true);
    if (hadActiveNarration && !hasActiveNarration) {
      onEndRef.current();
    }
  }, [identity, projectId]);

  // enabled=false 时 usePolling 不建定时器；refreshNow 发现新活跃任务后 activeGenJobs 变非空会自动重新开启轮询。
  usePolling(fetchActiveGenJobs, { intervalMs: 5000, enabled: !checkedOnce || activeGenJobs.length > 0 });
  const refreshNow = useCallback(() => {
    void fetchActiveGenJobs().catch(() => {});
  }, [fetchActiveGenJobs]);
  return { activeGenJobs, refreshNow };
}
