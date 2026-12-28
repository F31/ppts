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

/**
 * 编辑器活跃生成任务（配音/讲稿）感知：
 * - 有活跃任务 5s 轮询，无活跃任务降为 20s；页面隐藏暂停、失败指数退避、单飞保护由 usePolling 保证；
 * - 配音任务由活跃转为结束时触发 onNarrationEnded（重建播放清单）；
 * - 轮询失败交给 usePolling 退避，不升级为页面错误（保持上一次结果）。
 */
export function useEditorGenerationJobs(
  identity: ClientIdentity,
  projectId: string,
  onNarrationEnded: () => void,
): EditorGenerationJobsState {
  const [activeGenJobs, setActiveGenJobs] = useState<Job[]>([]);
  const narrationActiveRef = useRef(false);
  const onEndRef = useRef(onNarrationEnded);
  onEndRef.current = onNarrationEnded;

  const fetchActiveGenJobs = useCallback(async () => {
    const page = await listJobsPage(identity, { projectId, pageSize: 20 });
    const active = page.jobs.filter((job) => genJobKinds.includes(job.kind) && genActiveStates.includes(job.state));
    const hadActiveNarration = narrationActiveRef.current;
    const hasActiveNarration = active.some((job) => job.kind === 'narration');
    narrationActiveRef.current = hasActiveNarration;
    setActiveGenJobs(active);
    if (hadActiveNarration && !hasActiveNarration) {
      onEndRef.current();
    }
  }, [identity, projectId]);

  usePolling(fetchActiveGenJobs, { intervalMs: activeGenJobs.length > 0 ? 5000 : 20000 });
  const refreshNow = useCallback(() => {
    void fetchActiveGenJobs().catch(() => {});
  }, [fetchActiveGenJobs]);
  return { activeGenJobs, refreshNow };
}
