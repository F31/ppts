import { useEffect, useMemo, useState } from 'react';
import {
  animationSpecsOf,
  getAnimationExportOptions,
  getRevisionNarration,
  type ClientIdentity
} from '../../api';
import { postJSON } from '../../api/http';
import { identityScopeKey, readSessionSnapshot, writeSessionSnapshot } from '../../api/readCache';
import { settle } from '../../apiError';
import type { Project } from '../../types';
import { EMPTY_SUMMARY, type ProjectSummary } from './projectStatus';

export const SUMMARY_WINDOW = 12;
// 快照最多复用 10 分钟（内嵌封面签名 URL 最短 15 分钟 TTL，留足安全余量），且每次挂载都会后台立即重拉最新值。
const SUMMARY_SNAPSHOT_MAX_AGE_MS = 10 * 60 * 1000;

type Options = {
  withTodos?: boolean;
  pipelineProjectId?: string;
};

// 卡片摘要一次批量请求完成（替代原 12×6≈72 个并发/串行探测接口）：
// F5 刷新先用 sessionStorage SWR 快照同步出卡片，后台批量请求立即重拉覆盖；
// 仅继续创作卡的动画步规格在后台补齐且不阻塞基础摘要。
export function useProjectSummaries(identity: ClientIdentity, projects: Project[], options: Options) {
  const { withTodos = false, pipelineProjectId } = options;
  const windowProjects = useMemo(() => projects.slice(0, SUMMARY_WINDOW), [projects]);
  const idsKey = windowProjects.map((p) => `${p.id}:${p.currentRevision}`).join('|');
  const snapshotKey = `proj-summaries:${identityScopeKey(identity)}:${withTodos ? 'todos' : 'plain'}:${idsKey}`;
  const [summaries, setSummaries] = useState<Record<string, ProjectSummary>>(
    () => (windowProjects.length > 0 ? readSessionSnapshot<Record<string, ProjectSummary>>(snapshotKey, SUMMARY_SNAPSHOT_MAX_AGE_MS)?.data ?? {} : {})
  );
  const [probing, setProbing] = useState(false);
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    let cancelled = false;
    const ctrl = new AbortController();
    if (windowProjects.length === 0) {
      setSummaries({});
      setProbing(false);
      return () => ctrl.abort();
    }

    const targetProjects = windowProjects;
    setProbing(true);
    void (async () => {
      try {
        const res = await postJSON<{ summaries?: Record<string, ProjectSummary> }>(
          identity,
          '/projects/summary',
          {
            projectIds: targetProjects.map((p) => p.id),
            includeTodos: withTodos
          },
          ctrl.signal
        );
        if (cancelled) return;
        const next: Record<string, ProjectSummary> = {};
        for (const p of targetProjects) {
          next[p.id] = { ...EMPTY_SUMMARY, ...(res.summaries?.[p.id] ?? {}) };
        }
        writeSessionSnapshot(snapshotKey, next);
        setSummaries(next);
        setProbing(false);

        // 动画规格只用于「继续创作」流程条第 4 步：单独异步补齐，失败保持 null（不伪造规格数）。
        if (pipelineProjectId && next[pipelineProjectId]?.voiceStatus === 'complete') {
          const pipelineProject = targetProjects.find((p) => p.id === pipelineProjectId);
          const revNo = pipelineProject?.currentRevision || 0;
          if (revNo <= 0) return;
          const nar = await settle(() => getRevisionNarration(identity, pipelineProjectId, revNo));
          const timelineKey = nar.data?.timelineKey;
          if (cancelled || !timelineKey) return;
          const opts = await settle(() => getAnimationExportOptions(identity, pipelineProjectId, timelineKey));
          if (cancelled || !opts.data) return;
          const animSpecs = animationSpecsOf(opts.data).length;
          setSummaries((prev) => {
            if (!prev[pipelineProjectId]) return prev;
            const merged = { ...prev, [pipelineProjectId]: { ...prev[pipelineProjectId], animSpecs } };
            writeSessionSnapshot(snapshotKey, merged);
            return merged;
          });
        }
      } catch {
        // 请求被取消（effect 重跑）时保持静默；真实失败保留 SWR 快照（若有），无快照则回退项目基础字段展示。
        if (!cancelled) setProbing(false);
      }
    })();

    return () => {
      cancelled = true;
      ctrl.abort();
    };
    // idsKey 已包含窗口内每个项目的 id 与 currentRevision，避免每次渲染重跑。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [identity, idsKey, withTodos, pipelineProjectId, reloadKey]);

  return { summaries, probing, reload: () => setReloadKey((k) => k + 1) };
}
