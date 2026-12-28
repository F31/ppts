import { useCallback, useState } from 'react';
import { getJobDetail, type ClientIdentity } from '../../api';
import { usePolling } from '../../hooks/usePolling';

export type TrackedExportJob = {
  jobId: string;
  format: string;
  state: 'running' | 'succeeded' | 'failed';
  artifactId?: string;
};

// useExportCompletion 跟踪最多最近 4 个导出任务：运行中每 3s 查一次任务详情（拿到 state 与
// 成功时步骤写入的 artifactId），全部到达终态后停止轮询。让导出完成后直接在编辑器内下载/预览，
// 不必再手动跑去任务中心碰运气。
export function useExportCompletion(identity: ClientIdentity) {
  const [jobs, setJobs] = useState<TrackedExportJob[]>([]);

  const track = useCallback((jobId: string, format: string) => {
    if (!jobId) return;
    setJobs((prev) => {
      if (prev.some((j) => j.jobId === jobId)) return prev;
      return [...prev.slice(-3), { jobId, format, state: 'running' }];
    });
  }, []);

  const dismiss = useCallback((jobId: string) => {
    setJobs((prev) => prev.filter((j) => j.jobId !== jobId));
  }, []);

  const pollRunning = useCallback(async () => {
    const running = jobs.filter((j) => j.state === 'running');
    if (running.length === 0) return;
    const updates = await Promise.all(running.map(async (j) => {
      try {
        const d = await getJobDetail(identity, j.jobId);
        const st = d.state || '';
        if (st === 'JOB_STATE_SUCCEEDED') {
          return { jobId: j.jobId, state: 'succeeded' as const, artifactId: d.artifactId };
        }
        if (st === 'JOB_STATE_FAILED' || st === 'JOB_STATE_CANCELED') {
          return { jobId: j.jobId, state: 'failed' as const, artifactId: undefined };
        }
      } catch {
        // 单次查询失败交给下一轮重试，不提前判死。
      }
      return null;
    }));
    setJobs((prev) => prev.map((j) => {
      const u = updates.find((x) => x !== null && x.jobId === j.jobId);
      if (!u) return j;
      return { ...j, state: u.state, artifactId: u.artifactId ?? j.artifactId };
    }));
  }, [identity, jobs]);

  const hasRunning = jobs.some((j) => j.state === 'running');
  usePolling(pollRunning, { intervalMs: 3000, enabled: hasRunning, immediate: true });

  return { exportJobs: jobs, trackExport: track, dismissExport: dismiss };
}
