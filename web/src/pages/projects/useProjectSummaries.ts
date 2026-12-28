import { useEffect, useMemo, useState } from 'react';
import {
  animationSpecsOf,
  getAnimationExportOptions,
  getNarrationDraftCount,
  getNarrationStale,
  getProjectArtifacts,
  getRevisionNarration,
  getRevisionVoiceStatus,
  getSlideRenderURLs,
  listProjectScripts,
  type ClientIdentity
} from '../../api';
import { settle } from '../../apiError';
import type { Project } from '../../types';
import { EMPTY_SUMMARY, type ProjectSummary } from './projectStatus';

export const SUMMARY_WINDOW = 12;

type Options = {
  voiceRead: boolean;
  withTodos?: boolean;
  pipelineProjectId?: string;
};

export function useProjectSummaries(identity: ClientIdentity, projects: Project[], options: Options) {
  const { voiceRead, withTodos = false, pipelineProjectId } = options;
  const windowProjects = useMemo(() => projects.slice(0, SUMMARY_WINDOW), [projects]);
  const idsKey = windowProjects.map((p) => `${p.id}:${p.currentRevision}`).join('|');
  const [summaries, setSummaries] = useState<Record<string, ProjectSummary>>({});
  const [probing, setProbing] = useState(false);
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    let cancelled = false;
    setProbing(true);
    void Promise.all(
      windowProjects.map(async (project) => {
        const [renders, voice, scripts, artifacts] = await Promise.all([
          settle(() => getSlideRenderURLs(identity, project.id, project.currentRevision || undefined)),
          voiceRead ? settle(() => getRevisionVoiceStatus(identity, project.id)) : Promise.resolve({ data: null, error: null }),
          settle(() => listProjectScripts(identity, project.id)),
          settle(() => getProjectArtifacts(identity, project.id))
        ]);

        const vItem = voice.data?.revisions.find((r) => r.revisionNo === project.currentRevision) ?? voice.data?.revisions[0];
        const renderCount = renders.data?.slides.length ?? 0;
        const slideCount = (vItem && vItem.pageCount > 0 ? vItem.pageCount : 0) || renderCount || null;
        const scriptSlides = scripts.data
          ? scripts.data.scripts.filter((s) => (s.segments?.length ?? 0) > 0).length
          : null;
        const artList = artifacts.data?.artifacts ?? [];
        const downloadableItem = artList.find((a) => a.format === 'mp4' && a.downloadable) ?? artList.find((a) => a.downloadable) ?? null;

        const [draft, stale] = withTodos && voiceRead
          ? await Promise.all([
              settle(() => getNarrationDraftCount(identity, project.id)),
              settle(() => getNarrationStale(identity, project.id))
            ])
          : [{ data: null, error: null }, { data: null, error: null }];

        let animSpecs: number | null = null;
        if (project.id === pipelineProjectId && vItem?.status === 'complete') {
          const nar = await settle(() => getRevisionNarration(identity, project.id, project.currentRevision || vItem.revisionNo));
          const timelineKey = nar.data?.timelineKey;
          if (timelineKey) {
            const opts = await settle(() => getAnimationExportOptions(identity, project.id, timelineKey));
            if (opts.data) animSpecs = animationSpecsOf(opts.data).length;
          }
        }

        const summary: ProjectSummary = {
          ...EMPTY_SUMMARY,
          voiceKnown: Boolean(voice.data),
          voiceStatus: vItem?.status ?? (voiceRead ? 'unknown' : 'unknown'),
          slideCount,
          voicedPages: vItem ? vItem.voicedPages : null,
          coverUrl: renders.data?.slides[0]?.url ?? null,
          scriptSlides,
          hasExport: artifacts.data ? artList.length > 0 : false,
          hasMp4: artList.some((a) => a.format === 'mp4'),
          downloadable: downloadableItem ? { id: downloadableItem.id, format: downloadableItem.format } : null,
          draftSegments: draft.data ? draft.data.draftSegments : null,
          staleSegments: stale.data ? stale.data.slides.filter((s) => s.stale).length : null,
          animSpecs
        };
        return [project.id, summary] as const;
      })
    ).then((entries) => {
      if (cancelled) return;
      setSummaries(Object.fromEntries(entries));
      setProbing(false);
    });
    return () => {
      cancelled = true;
    };
    // idsKey 已包含窗口内每个项目的 id 与 currentRevision，避免每次渲染重跑探测。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [identity, idsKey, voiceRead, withTodos, pipelineProjectId, reloadKey]);

  return { summaries, probing, reload: () => setReloadKey((k) => k + 1) };
}
