import type { Job, Project } from '../../types';

export type Translate = (key: string, vars?: Record<string, string | number>) => string;

export type ProjectSummary = {
  voiceKnown: boolean;
  voiceStatus: 'not_voiced' | 'partial' | 'complete' | 'stale' | 'unknown';
  slideCount: number | null;
  voicedPages: number | null;
  coverUrl: string | null;
  scriptSlides: number | null;
  hasExport: boolean;
  hasMp4: boolean;
  downloadable: { id: string; format: string } | null;
  draftSegments: number | null;
  staleSegments: number | null;
  animSpecs: number | null;
};

export const EMPTY_SUMMARY: ProjectSummary = {
  voiceKnown: false,
  voiceStatus: 'unknown',
  slideCount: null,
  voicedPages: null,
  coverUrl: null,
  scriptSlides: null,
  hasExport: false,
  hasMp4: false,
  downloadable: null,
  draftSegments: null,
  staleSegments: null,
  animSpecs: null
};

export const ACTIVE_JOB_STATES: ReadonlySet<string> = new Set([
  'JOB_STATE_QUEUED',
  'JOB_STATE_RUNNING',
  'JOB_STATE_RETRY_WAIT',
  'JOB_STATE_CANCEL_REQUESTED',
  'JOB_STATE_UNKNOWN_PROVIDER_RESULT'
]);

export type CardBucket = 'editing' | 'ready' | 'draft';

export type CardStatus = {
  bucket: CardBucket;
  badgeTone: 'green' | 'amber' | 'neutral';
  badgeLabel: string;
  stateLabel: string;
  progressPct: number | null;
};

export function clampPct(n: number): number {
  return Math.max(0, Math.min(100, Math.round(n)));
}

export function describeProjectCard(
  project: Project,
  summary: ProjectSummary | undefined,
  activeJob: Job | undefined,
  t: Translate,
  jobKindText?: string
): CardStatus {
  if (activeJob && ACTIVE_JOB_STATES.has(activeJob.state)) {
    const pct = activeJob.progressPercent >= 0 ? clampPct(activeJob.progressPercent) : null;
    const kindLabel = jobKindText ?? activeJob.kind;
    return {
      bucket: 'editing',
      badgeTone: 'amber',
      badgeLabel: t('projects.statusGenerating'),
      stateLabel: pct !== null ? t('projects.stateJobProgress', { kind: kindLabel, pct }) : kindLabel,
      progressPct: pct
    };
  }

  const hasSlides = project.currentRevision > 0 || (summary?.slideCount ?? 0) > 0;
  if (!hasSlides) {
    return {
      bucket: 'draft',
      badgeTone: 'neutral',
      badgeLabel: t('projects.statusDraft'),
      stateLabel: t('projects.stateWaitingScript'),
      progressPct: null
    };
  }

  const voiceDone = summary?.voiceStatus === 'complete' || Boolean(summary?.hasExport);
  if (voiceDone) {
    return {
      bucket: 'ready',
      badgeTone: 'green',
      badgeLabel: summary?.hasExport ? t('projects.statusExported') : t('projects.statusPlayable'),
      stateLabel: summary?.hasMp4 || summary?.hasExport ? t('projects.stateExported') : t('projects.statePlayable'),
      progressPct: 100
    };
  }

  const voiced = summary?.voicedPages;
  const total = summary?.slideCount;
  if (voiced !== null && voiced !== undefined && total) {
    const pct = clampPct((voiced / total) * 100);
    return {
      bucket: 'editing',
      badgeTone: 'green',
      badgeLabel: t('projects.statusInProgress'),
      stateLabel: t('projects.stateVoiceProgress', { voiced, total }),
      progressPct: pct
    };
  }

  const scriptDone = summary?.scriptSlides ?? 0;
  const isDraft = summary?.scriptSlides === 0 && (summary?.voiceStatus === 'not_voiced' || summary?.voiceStatus === 'unknown');
  return {
    bucket: isDraft ? 'draft' : 'editing',
    badgeTone: isDraft ? 'neutral' : 'amber',
    badgeLabel: isDraft ? t('projects.statusDraft') : t('projects.statusInProgress'),
    stateLabel: isDraft ? t('projects.stateWaitingScript') : t('projects.stateScriptProgress', { count: scriptDone }),
    progressPct: null
  };
}

export type PipelineStep = { label: string; state: 'done' | 'active' | 'todo' };

export function buildPipeline(project: Project, summary: ProjectSummary | undefined, t: Translate): {
  steps: PipelineStep[];
  doneCount: number;
  pct: number;
  progressLabel: string;
} {
  const s = summary;
  const hasSlides = project.currentRevision > 0 || (s?.slideCount ?? 0) > 0;
  const slideCount = s?.slideCount ?? null;
  const voiceDone = s?.voiceStatus === 'complete' || Boolean(s?.hasExport);
  const scriptDone =
    s?.scriptSlides !== null && s?.scriptSlides !== undefined
      ? slideCount ? s.scriptSlides >= slideCount : s.scriptSlides > 0
      : voiceDone || s?.voiceStatus === 'partial';
  const animDone =
    s?.animSpecs !== null && s?.animSpecs !== undefined
      ? slideCount ? s.animSpecs >= slideCount : s.animSpecs > 0
      : false;
  const exportDone = Boolean(s?.hasExport);

  const doneFlags = [hasSlides, scriptDone, voiceDone, animDone, exportDone];
  const labels = [
    t('pipeline.import'),
    t('pipeline.script'),
    t('pipeline.voice'),
    t('pipeline.animation'),
    t('pipeline.export')
  ];
  const firstTodo = doneFlags.findIndex((done) => !done);
  const steps: PipelineStep[] = labels.map((label, i) => ({
    label,
    state: doneFlags[i] ? 'done' : i === (firstTodo < 0 ? -1 : firstTodo) ? 'active' : 'todo'
  }));
  const doneCount = doneFlags.filter(Boolean).length;

  const voiced = s?.voicedPages;
  if ((voiceDone && slideCount && s?.voiceStatus === 'complete') || s?.hasMp4) {
    return { steps, doneCount, pct: 100, progressLabel: t('projects.statePlayable') };
  }
  if (voiced !== null && voiced !== undefined && slideCount && voiceDone === false) {
    const pct = clampPct((voiced / slideCount) * 100);
    return { steps, doneCount, pct, progressLabel: t('projects.stateVoiceProgress', { voiced, total: slideCount }) };
  }
  return {
    steps,
    doneCount,
    pct: Math.round((doneCount / labels.length) * 100),
    progressLabel: t('pipeline.stepsProgress', { done: doneCount, total: labels.length })
  };
}
