import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { usePolling } from '../hooks/usePolling';
import { downloadArtifactById } from '../artifactDownload';
import { ArtifactPreviewModal } from '../components/ArtifactPreviewModal';
import { ProjectArtifactsDrawer } from './projectEditor/ProjectArtifactsDrawer';
import { ProjectCollaborationPanel } from '../components/ProjectCollaborationPanel';
import { StageStaticPreview } from './projectEditor/StageStaticPreview';
import { useExportCompletion } from './projectEditor/useExportCompletion';
import {
  ConnectError,
  animationSpecsOf,
  applyAnimationToAll,
  applyAnimationBatch,
  restoreAnimationBatch,
  type AnimationBatchSnapshot,
  createArtifactExport,
  createGeneration,
  getAnimationExportOptions,
  estimateNarration,
  getNarrationStale,
  getStaleAnimationAnchors,
  getRevisionNarration,
  getJob,
  getJobDetail,
  getPlaybackManifest,
  getVoiceSettings,
  getProject,
  getProjectSlides,
  getSourceRevisions,
  type SourceRevisionSummary,
  getScript,
  getScriptCompare,
  getSlideRenderURLs,
  getProjectParseStatus,
  type ProjectParseStatus,
  getSlideScriptSources,
  listProjectScripts,
  listVoiceClones,
  listVoiceModels,
  regenerateScriptDraft,
  rewriteScriptText,
  setSlideScriptSource,
  updateScript as updateScriptApi,
  type AnimationExportOptions,
  type AnimationExportSpec,
  type ClientIdentity,
  type NarrationEstimate,
  type ProjectVoiceSettings,
  type RewriteAction,
  type ScriptCompareData,
  type SlideScriptSource,
  type VoiceClone,
  type VoiceModel
} from '../api';
import { describeApiError, isNotFound } from '../apiError';
import { Player } from '../Player';
import { StagePlayback } from '../StagePlayback';
import { can } from '../permissions';
import type { AnimationStagePreview } from '../animationPreview';
import { evaluateDraftJob, planScriptReuse, type DraftJobOutcome } from '../oneClickJob';
import { summarizeApplyAllReasons, APPLY_ALL_REASON_KEYS } from '../animationPreview';
import {
  batchTargets,
  batchApplyConsistent,
  summarizeBatchReasons,
  restorableSnapshots
} from '../animationBatch';
import { ScriptConflictError, ScriptEditor, type ScriptEditorHandle, type ScriptEditorStatus } from '../ScriptEditor';
import { ExportDialog, type ExportFormat, type ExportOptions } from '../components/ExportDialog';
import { ScriptCompareDialog } from '../components/ScriptCompareDialog';
import { useI18n } from '../i18n';
import { useTheme } from '../ThemeContext';
import { Icon } from '../components/Icon';
import { readDraftOffset } from '../syncOffset';
import { Link, navigate, setNavigationGuard } from '../router';
import type { PlaybackManifest, Role, ScriptMode, ScriptRevision, ScriptSegment } from '../types';
import { hiddenCount, isHiddenPage, scopeSlideIds } from '../slideVisibility';
import { formatNarrationPageFailure, narrationPageNumber, parseNarrationPageFailure } from '../narrationFailure';
import { jobRevisionNo, manifestMatchesSlides, modeLabel, scriptModeOptions, sleep } from './projectEditor/helpers';
import {
  topProbeIds,
  type ConflictState,
  type DraftStatus,
  type SlidesState
} from './projectEditor/model';
import { OneClickDrawer } from './projectEditor/OneClickDrawer';
import { computeOneDraftPlan } from './projectEditor/oneClickPlan';
import { useFocusAssist } from './projectEditor/useFocusAssist';
import { useEditorGenerationJobs } from './projectEditor/useEditorGenerationJobs';
import { useProbes } from './projectEditor/useProbes';
import { OneDraftDrawer } from './projectEditor/OneDraftDrawer';
import { VoiceSettingsPanel } from './projectEditor/VoiceSettingsPanel';
import { useOneDraftForm } from './projectEditor/useOneDraftForm';
import { useSlideNotes } from './projectEditor/useSlideNotes';
import { useVoiceDraft } from './projectEditor/useVoiceDraft';
import { useVoicePreview } from './projectEditor/useVoicePreview';
import { useEditorPronunciation } from './projectEditor/useEditorPronunciation';
import { animationDroppedText, exportFailureText } from '../animationText';
import { useDialogA11y } from '../a11y';

// 类型与常量见 ./projectEditor/model；探测失败归档见 ./projectEditor/useProbes；
// 备注、焦点取数与讲稿栏拖拽各自成 hook——编辑器主文件只保留编排与渲染。

// 纯函数助手（manifestMatchesSlides / jobRevisionNo / modeLabel / scriptModeOptions / sleep）
// 抽到 ./projectEditor/helpers，避免编辑器主文件膨胀、便于单测。

const AnimationEditor = lazy(() => import('../AnimationEditor').then((m) => ({ default: m.AnimationEditor })));

export function ProjectEditor({
  identity,
  projectId,
  draftRequested,
  openExport = false,
  revisionNo: initRevisionNo,
  role,
  roleReady = true
}: {
  identity: ClientIdentity;
  projectId: string;
  draftRequested?: boolean;
  openExport?: boolean;
  revisionNo?: number;
  role?: Role;
  roleReady?: boolean;
}) {
  const { t, lang, toggle: toggleLang } = useI18n();
  const { theme, toggle: toggleTheme } = useTheme();
  const [slidesState, setSlidesState] = useState<SlidesState>({ mode: 'loading' });

  const scriptLanguageRef = useRef('');
  const sourceRevisionRef = useRef<number | undefined>(undefined);
  sourceRevisionRef.current = slidesState.mode === 'real' ? slidesState.revisionNo : undefined;
  const requestIdentity = useMemo<ClientIdentity>(() => ({
    ...identity,
    get scriptLanguage() { return scriptLanguageRef.current; },
    get sourceRevision() { return sourceRevisionRef.current; }
  }), [identity]);
  // 页面列表加载失败后的重试计数（与 scriptsRefreshNonce 同款：变化即重跑加载 effect）。
  const [slidesReloadKey, setSlidesReloadKey] = useState(0);
  // 空态是否源于"文档尚未解析/解析未完成"：仅在此情况下做有限自动轮询解析状态。
  const [slideEmptyFromNotFound, setSlideEmptyFromNotFound] = useState(false);
  const [slideEmptyRetries, setSlideEmptyRetries] = useState(0);
  // 批量套用：多选态只影响左侧页轨，不改单页编辑器。退出多选时清掉勾选，
  // 但保留 undo 快照——用户可能先退出多选再决定撤销。
  const [batchMode, setBatchMode] = useState(false);
  const [batchSelected, setBatchSelected] = useState<string[]>([]);
  const [batchBusy, setBatchBusy] = useState(false);
  const [batchError, setBatchError] = useState('');
  const [batchMessage, setBatchMessage] = useState('');
  const [batchUndo, setBatchUndo] = useState<AnimationBatchSnapshot[] | null>(null);
  // 探测类请求的失败归档（按 ProbeId 分位置渲染）与统一重试入口。
  const { probeErrors, probesReloadKey, clearProbe, reportProbe, reloadProbes } = useProbes(t);
  const [activeSlideID, setActiveSlideID] = useState('');
  // 右侧讲稿栏：可折叠为抽屉（默认展开）。
  const [scriptOpen, setScriptOpen] = useState(true);
  const [editorMode, setEditorMode] = useState<'edit' | 'preview'>(() =>
    new URLSearchParams(window.location.search).get('mode') === 'preview' ? 'preview' : 'edit'
  );
  const [stageZoom, setStageZoom] = useState(100);
  const [notesOpen, setNotesOpen] = useState(false);
  const [realScripts, setRealScripts] = useState<Record<string, ScriptRevision>>({});
  // scriptsLoaded：已有讲稿是否已加载完成。用于避免加载窗口内误判"该页没有讲稿"而自动补建。
  const [scriptsLoaded, setScriptsLoaded] = useState(false);
  // scriptsLoadError：批量拉取讲稿失败的原因（A26：不许把接口错误压成"这些页没有讲稿"）。
  const [scriptsLoadError, setScriptsLoadError] = useState<string | null>(null);
  const [draftStatus, setDraftStatus] = useState<DraftStatus>({ phase: 'idle', message: '' });
  const [draftMode, setDraftMode] = useState<ScriptMode>('SCRIPT_MODE_POLISH');
  const [narrationStatus, setNarrationStatus] = useState<DraftStatus>({ phase: 'idle', message: '' });
  const [realManifest, setRealManifest] = useState<PlaybackManifest | null>(null);
  // 按 slide 对齐的页图键（缺图位置为空串），导出 MP4 时透传给后端做缺图降级。
  const [exportPagePngKeys, setExportPagePngKeys] = useState<string[]>([]);
  const [conflict, setConflict] = useState<ConflictState>(null);
  const [narrationEstimate, setNarrationEstimate] = useState<NarrationEstimate | null>(null);
  const [voiceId, setVoiceId] = useState('');
  const [ratePercent, setRatePercent] = useState(100);
  // 语音属性弹窗：可选模型（TTS 网关）与已保存的模型名；草稿值在 useVoiceDraft。
  const [voiceModels, setVoiceModels] = useState<VoiceModel[]>([]);
  // 声音克隆：当前用户的克隆音色。合并进音色下拉的「我的音色」分组（失败则仅隐藏该分组）。
  const [voiceClones, setVoiceClones] = useState<VoiceClone[]>([]);
  const [voiceModelName, setVoiceModelName] = useState('');
  // 抽屉里的草稿值（模型/音色/语速）、生成方式与保存态由 useVoiceDraft 持有；
  // 这里只留已保存值（voiceModelName / voiceId / ratePercent）与待配音范围。
  // 隐藏页默认不参与成片（放映与 PDF 导出都会跳过），因此“全部生成”默认也跳过它们；
  // 勾上这个才纳入——把花钱的事交给显式选择，而不是默认替用户做。
  const [includeHiddenPages, setIncludeHiddenPages] = useState(false);
  const [voiceStaleIds, setVoiceStaleIds] = useState<string[]>([]);
  const [voiceStaleLoading, setVoiceStaleLoading] = useState(false);
  const [animationStaleCount, setAnimationStaleCount] = useState(0);
  const exportQueryHandledRef = useRef(false);
  // 版本历史（P0 多版本查看）：只读列出，供顶部版本下拉切换生效版本。
  // #9 处置：此处原有 previewRev/previewSlides/previewLoading/diffRevB/diffResult/diffLoading
  // 六个 state 与 computeDiff/openVersionPreview 两个 useCallback，构成一套"版本抽屉预览 +
  // 两版本差异对比"，但**从未接入任何 JSX**（state 只被 set、回调从未被调用），界面上看不出。
  // 依"接回或删除，二者选一、不能留着误导"选择删除；需要时从 git 历史恢复即可
  // （后端端点 GET /projects/{pid}/revisions/{revA}/diff/{revB} 与 api.ts 的 getRevisionDiff
  //  绑定保留不删——属"后端有、前端无 UI"的未接线能力）。
  const [revisions, setRevisions] = useState<SourceRevisionSummary[]>([]);
  const [currentRevision, setCurrentRevision] = useState(0);
  // 项目标题（用于回退链接）
  const [projectTitle, setProjectTitle] = useState('');
  // 当前页备注：随页/修订切换重新加载，编辑后失焦延迟保存（见 ./projectEditor/useSlideNotes）。
  const {
    text: slideNotesText,
    slideID: notesSlideID,
    saving: notesSaving,
    error: notesError,
    setText: setSlideNotesText,
    load: loadSlideNotes,
    scheduleSave: scheduleSaveNotes
  } = useSlideNotes(requestIdentity, projectId, t);

  useEffect(() => {
    let cancelled = false;
    getSourceRevisions(requestIdentity, projectId)
      .then((r) => {
        if (cancelled) return;
        clearProbe('revisions');
        setRevisions(r.revisions);
        setCurrentRevision(r.currentRevision);
      })
      .catch((err: unknown) => {
        // 失败时版本下拉会整体不渲染（功能消失），比报错更难排查 → 必须显式说明。
        if (!cancelled) reportProbe('revisions', err, 'editor.revisionsFailed');
      });
    getProject(requestIdentity, projectId)
      .then((p) => {
        if (cancelled) return;
        clearProbe('project');
        setProjectTitle(p.title);
      })
      .catch((err: unknown) => {
        // 失败时标题回退成 projectId（一串 ID）→ 需说明"这是降级显示"。
        if (!cancelled) reportProbe('project', err, 'editor.projectMetaFailed');
      });
    return () => {
      cancelled = true;
    };
  }, [requestIdentity, projectId, probesReloadKey, reportProbe, clearProbe]);

  // M4 ⑦：生成范围 + 待确认稿数（C-5 前置检查）。
  // 讲稿改动后是否待重新生成语音（用于讲稿栏提示）。
  const [voiceDirty, setVoiceDirty] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [exportOpen, setExportOpen] = useState(false);
  // G2-2 并排对照：数据每次打开时现取（原文来自服务端解析产物，缓存会看到旧版原文）。
  const [compareOpen, setCompareOpen] = useState(false);
  const [compareData, setCompareData] = useState<ScriptCompareData | null>(null);
  const [compareLoading, setCompareLoading] = useState(false);
  const [compareError, setCompareError] = useState('');
  const [exportError, setExportError] = useState('');
  // 后端受理了带动画的导出、但渲不出来时摘掉动画（按静态版导出）的说明。
  // 与 exportError 分开：任务确实入队并会成功，用错误样式说它反而是假消息。
  const [exportDropped, setExportDropped] = useState('');
  // 导出选项探测（动画能力 + 逐页规格身份）。null 表示还没拿到/拿不到——
  // 拿不到只影响"能不能勾动画"，不该拦住整次导出。
  const [exportAnimation, setExportAnimation] = useState<AnimationExportOptions | null>(null);
  const [exportAnimationLoading, setExportAnimationLoading] = useState(false);
  // B2 M2：真实渲染缩略图 / 属性抽屉 / 未保存状态。
  const [renderUrls, setRenderUrls] = useState<Record<string, string>>({});
  // 服务端渲染器（LibreOffice/poppler）缺失：解析会成功但没有页面图。
  // 与 probeErrors.thumbnails（请求失败）刻意分成两个状态——两者外观都是"没有缩略图"，
  // 但一个是环境未配置、一个是请求出错，混为一谈就无法定位。
  const [renderUnavailable, setRenderUnavailable] = useState(false);
  // 讲稿栏三 Tab（讲稿 / 配音 / 动效）：唯一状态源。
  const [activeScriptTab, setActiveScriptTab] = useState<'script' | 'voice' | 'animation'>('script');
  // 单页动效视频统一在中间主舞台播放。抽屉是全屏遮罩，把 <video> 留在抽屉里
  // 会与主区域的 Player/页图并存成两个画面；预览成功后抽屉自动收起，画面只留一个。
  // 场景是 JSON（data URL 图），没有 blob 需要释放。
  const [stagePreview, setStagePreview] = useState<AnimationStagePreview | null>(null);
  const [stageError, setStageError] = useState('');
  // 一键成片：顶部唯一的主动作，把讲稿 → 配音 → 动效 → 导出成片串成一条可跳步的流水线。
  const [oneClickOpen, setOneClickOpen] = useState(false);
  const oneClickDialogRef = useDialogA11y<HTMLElement>(() => setOneClickOpen(false));
  const [oneClickSteps, setOneClickSteps] = useState({ script: true, voice: true, animation: true, export: true });
  const [oneClickPreset, setOneClickPreset] = useState('business-calm');
  const [oneClickFilmForm, setOneClickFilmForm] = useState<'gaze' | 'reveal'>('gaze');
  const [oneClickDirectBeats, setOneClickDirectBeats] = useState(false);
  const [oneClickRunning, setOneClickRunning] = useState(false);
  // 状态要等下一次渲染才变，连点「开始」会在那之前进两次。用 ref 挡住第二次。
  const oneClickLockRef = useRef(false);
  const [oneClickPhase, setOneClickPhase] = useState('');
  const [oneClickError, setOneClickError] = useState('');
  const [oneClickRetrySteps, setOneClickRetrySteps] = useState<{ script: boolean; voice: boolean; animation: boolean; export: boolean } | null>(null);
  const [oneClickDone, setOneClickDone] = useState<{
    script: number;
    applied: number;
    skipped: number;
    reasons: string;
    voiceRan: boolean;
    exportJobId?: string;
    exportDropped?: string;
  } | null>(null);

  const clearStagePreview = useCallback(() => {
    setStageError('');
    setStagePreview(null);
  }, []);

  const handleStagePreview = useCallback((next: AnimationStagePreview | null) => {
    setStageError('');
    setStagePreview(next);
    // 动效面板已内嵌在讲稿栏 Tab，不再遮挡主舞台；预览直接显示在主舞台即可，
    // 不强制把面板切回讲稿（否则用户正在调动效会被跳走）。
  }, []);

  const [oneDraftOpen, setOneDraftOpen] = useState(false);
  const oneDraftDialogRef = useDialogA11y<HTMLElement>(() => setOneDraftOpen(false));
  // 项目讲稿语言：'' = 浏览器默认；一键成稿选定语言后切换，使面板与生成的讲稿一致。
  const [scriptLanguage, setScriptLanguage] = useState<string>(() => {
    try {
      return window.localStorage.getItem(`ppts:script-language:${projectId}`) ?? '';
    } catch {
      return '';
    }
  });
  scriptLanguageRef.current = scriptLanguage;
  // 一键成稿完成后强制重载讲稿（语言未变时也要刷新）。
  const [scriptsRefreshNonce, setScriptsRefreshNonce] = useState(0);
  // 成稿表单（语言/来源/模式/篇幅/风格/听众/覆盖策略）集中成一份，两个入口共用。
  const { form: draftForm, patch: patchDraftForm } = useOneDraftForm(projectId);
  const oneDraftLanguage = draftForm.language;
  const oneDraftSource = draftForm.source;
  const oneDraftMode = draftForm.mode;
  const oneDraftLength = draftForm.length;
  const oneDraftStyle = draftForm.style;
  const oneDraftAudience = draftForm.audience;
  const oneDraftOverwrite = draftForm.overwrite;
  const [oneDraftRunning, setOneDraftRunning] = useState(false);
  const [oneDraftProgress, setOneDraftProgress] = useState({ done: 0, total: 0, message: '' });
  const [oneDraftJobId, setOneDraftJobId] = useState('');
  // 成稿逐页结果（来自任务步骤计数）。任务"成功"不等于"有页被更新"：
  // 「仅补空」可能把每一页都跳过；数字/单位/型号校验两轮不过的页还会**降级保留原文**。
  // 三者必须分开显示，否则用户会以为来源选择没生效，或把页面原文当成 AI 讲解稿。
  const [oneDraftResult, setOneDraftResult] = useState<{ generated: number; skipped: number; degraded: number; failed: number } | null>(null);
  const [oneDraftResultUnavailable, setOneDraftResultUnavailable] = useState(false);
  // 逐页失败/降级原因（后端 job_steps.reason）。只展示前几条：面板是提示，不是日志。
  const [oneDraftReasons, setOneDraftReasons] = useState<string[]>([]);
  const [unsaved, setUnsaved] = useState(false);
  const scriptEditorRef = useRef<ScriptEditorHandle>(null);
  const activeSourceRevision = slidesState.mode === 'real' ? slidesState.revisionNo : 0;

  // 焦点候选与焦点建议：按当前页 + 源版本取数，读失败与"没有"严格区分。
  const {
    focusTargets,
    focusTargetsError,
    focusSuggestions,
    focusSuggestionsStatus,
    focusSuggestionsError,
    loadFocusSuggestions
  } = useFocusAssist(requestIdentity, projectId, activeSlideID, activeSourceRevision, t);

  const autoNotesDraftRef = useRef<Set<string>>(new Set());
  const [autoNotesFailed, setAutoNotesFailed] = useState<string[]>([]);
  // B4-M1 权限边界（A22）：能力判定统一走 permissions.can，逐条镜像服务端 requireRole。
  // 角色未解析完成时不渲染需要权限的按钮（避免闪现假能力）。
  const canEditScript = roleReady && can(role, 'script.edit'); // 讲稿编辑：EDITOR+（script.go:55,120）
  const canGenerate = roleReady && can(role, 'narration.generate'); // 配音生成：EDITOR+（narration.go:65,167）
  const canExport = roleReady && can(role, 'export.create'); // 导出：EDITOR+（export.go:39）

  // 打开导出对话框**或动效面板**时探测一次动画能力。
  // 此前只在导出对话框打开时探测，动效面板里的 trackEditor 恒为 undefined→false，
  // 元素级轨道编辑因此一直被关掉，而面板没有说明原因（又一个「能力没启用却不知道」）。
  // 失败不报错：导出与规格保存本身照常可用，只是相关选项置灰并说明原因。
  useEffect(() => {
    if (!exportOpen && activeScriptTab !== 'animation') return;
    if (!realManifest) return;
    let cancelled = false;
    setExportAnimationLoading(true);
    getAnimationExportOptions(requestIdentity, projectId, realManifest.timelineKey)
      .then((opts) => {
        if (!cancelled) setExportAnimation(opts);
      })
      .catch(() => {
        if (!cancelled) setExportAnimation(null);
      })
      .finally(() => {
        if (!cancelled) setExportAnimationLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [exportOpen, activeScriptTab, realManifest, requestIdentity, projectId]);

  useEffect(() => {
    if (!openExport || exportQueryHandledRef.current || !canExport || !realManifest) return;
    exportQueryHandledRef.current = true;
    setExportOpen(true);
  }, [openExport, canExport, realManifest]);

  // M3 ⑥：无备注页讲稿来源选择（持久化）。
  const [slideSources, setSlideSources] = useState<Record<string, SlideScriptSource>>({});
  const { pronunciationRules, dictNotice, ensurePronunciationRules, addToDictionary, editDictionaryEntry, removeDictionaryEntry } = useEditorPronunciation(requestIdentity, t);

  // 页面列表
  useEffect(() => {
    let cancelled = false;
    setSlidesState({ mode: 'loading' });
    setRealScripts({});
    setScriptsLoaded(false);
    setDraftStatus({ phase: 'idle', message: '' });
    setNarrationStatus({ phase: 'idle', message: '' });
    setRealManifest(null);
    (async () => {
      // 先探测解析状态：只有 ready 才调用 GetSlides。后端用 CodeNotFound（HTTP 404）表达
      // 「当前版本解析文档缺失」，这属于正常业务态，但未就绪时调用会在浏览器控制台刷出
      // 并无实际故障的 404 记录。ready 的判定与 GetSlides 共用同一 docKey，故不会出现
      // 「探测说就绪、实际却 404」的竞态。探测接口本身失败时降级走原路径，不阻塞页面。
      let st: ProjectParseStatus | null = null;
      try {
        st = await getProjectParseStatus(requestIdentity, projectId);
      } catch {
        // 降级：仍尝试 GetSlides，由下方 catch 正常报错。
      }
      if (cancelled) return;
      if (st && (st.status === 'failed' || st.status === 'stalled')) {
        setSlideEmptyFromNotFound(false);
        setSlidesState({
          mode: 'failed',
          message: st.status === 'stalled' ? t('editor.parseStalled') : st.message || t('editor.parseFailed'),
        });
        return;
      }
      if (st && st.status !== 'ready') {
        // none 是「从未导入」，没有可等待的解析任务，不启动轮询。
        const isNone = st.status === 'none';
        setSlideEmptyFromNotFound(!isNone);
        setSlidesState({ mode: 'empty', message: isNone ? t('editor.noSlides') : t('editor.parseRunning') });
        return;
      }
      try {
        const res = await getProjectSlides(requestIdentity, projectId, initRevisionNo);
        if (cancelled) return;
        setSlideEmptyFromNotFound(false);
        setSlidesState(res.slides.length === 0 ? { mode: 'empty' } : { mode: 'real', slides: res.slides, revisionNo: res.revisionNo });
        if (res.slides.length > 0) setActiveSlideID(res.slides[0].slideId);
      } catch (error: unknown) {
        if (cancelled) return;
        // 竞态兜底：探测说 ready 但产物恰在此刻消失，或探测不可用降级走到了这里。
        // GetSlides 的 not_found 仍是良性「未解析」，按空态处理并继续轮询。
        if (isNotFound(error)) {
          setSlidesState({ mode: 'empty', message: t('editor.parseRunning') });
          setSlideEmptyFromNotFound(true);
          return;
        }
        setSlideEmptyFromNotFound(false);
        setSlidesState({ mode: 'failed', message: describeApiError(error, t('editor.slidesLoadFailed'), t) });
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [requestIdentity, projectId, initRevisionNo, slidesReloadKey, t]);

  // 解析是异步的：导入后立刻打开编辑器时解析产物常未就绪。仅当空态源于"未就绪"时做有限
  // 自动轮询，解析完成后页面列表自动出现，无需用户手动刷新；上限 20 次（约 40s），避免对
  // "确实无页面 / 解析失败"的项目持续空轮询。每轮只是重跑上面的加载 effect，而该 effect
  // 先探测 parse-status（HTTP 200）、未就绪就不调 GetSlides，因此不会像旧实现那样每 2s
  // 在控制台刷一条并无故障的 404。
  useEffect(() => {
    if (!slideEmptyFromNotFound || slidesState.mode !== 'empty') {
      setSlideEmptyFromNotFound(false);
      setSlideEmptyRetries(0);
      return;
    }
    if (slideEmptyRetries >= 20) {
      // 20 轮（约 40s）仍未就绪：不能继续挂着「解析中」，换成可操作的超时提示。
      setSlidesState({ mode: 'empty', message: t('editor.parseTimeout') });
      return;
    }
    const timer = setTimeout(() => {
      setSlideEmptyRetries((n) => n + 1);
      setSlidesReloadKey((k) => k + 1);
    }, 2000);
    return () => clearTimeout(timer);
  }, [slidesState.mode, slideEmptyFromNotFound, slideEmptyRetries]);

  // 打开编辑页时加载已有配音：narration 就绪则构建播放清单，供中间预览区播放器直接播放。
  useEffect(() => {
    if (slidesState.mode !== 'real') {
      setRealManifest(null);
      return;
    }
    let cancelled = false;
    (async () => {
      try {
        // 按**当前展示的源版本**取配音：项目级"最新配音"可能是另一个版本（例如后完成的旧版本
        // 任务），会与本页 slides 的版本号不一致而被下面的守卫误判为不匹配、隐藏播放器。
        const revNo = Number(slidesState.revisionNo) || 0;
        if (!revNo) {
          setRealManifest(null);
          return;
        }
        const status = await getRevisionNarration(requestIdentity, projectId, revNo);
        clearProbe('narration');
        setExportPagePngKeys(status.pagePngKeys ?? []);
        if (cancelled || !status.ready || !status.timelineKey) return;
        if (Number(status.revisionNo) !== revNo) {
          setRealManifest(null);
          return;
        }
        const manifest = await getPlaybackManifest({
          identity: requestIdentity,
          projectId,
          timelineKey: status.timelineKey,
          pagePngKeys: status.pagePngKeys ?? [],
          ttlSeconds: 900
        });
        if (cancelled) return;
        if (!manifestMatchesSlides(manifest, slidesState.slides)) {
          setRealManifest(null);
          return;
        }
        setRealManifest(manifest);
        setNarrationStatus({
          phase: 'ready',
          message: (status.pagePngKeys?.length ?? 0) > 0 ? t('editor.narrationReadyImages') : t('editor.narrationReadyNoImages')
        });
      } catch (err: unknown) {
        // 「尚未生成配音」是 404（正常业务语义），reportProbe 会放行不报错；
        // 其余失败必须说明——否则"已有配音却读不出来"会被读成"没生成过配音"。
        if (!cancelled) reportProbe('narration', err, 'editor.narrationStatusFailed');
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [slidesState, requestIdentity, projectId, t, probesReloadKey, reportProbe, clearProbe]);

  // 当前页备注：幻灯片或修订号变化时自动加载（含首次进入）。
  useEffect(() => {
    if (slidesState.mode !== 'real' || !activeSlideID) return;
    const revNo = slidesState.revisionNo || initRevisionNo || currentRevision;
    void loadSlideNotes(activeSlideID, revNo);
  }, [activeSlideID, slidesState, initRevisionNo, currentRevision, loadSlideNotes]);

  // 真实渲染缩略图 / 预览图：读取每页渲染 PNG 的短期签名 URL（按 slideId 对齐）；失败则降级为序号/标题缩略图。
  useEffect(() => {
    if (slidesState.mode !== 'real') {
      setRenderUrls({});
      setRenderUnavailable(false);
      return;
    }
    let cancelled = false;
    getSlideRenderURLs(requestIdentity, projectId, slidesState.revisionNo)
      .then((res) => {
        if (cancelled) return;
        clearProbe('thumbnails');
        const map: Record<string, string> = {};
        for (const item of res.slides) map[item.slideId] = item.url;
        setRenderUrls(map);
        // 服务端显式声明"渲染器缺失"：这不是加载失败，而是能力缺失
        // （LibreOffice/poppler 未安装）。必须单独告知，否则用户只能看到
        // 一片占位缩略图，无从判断是环境没装还是后端坏了。
        setRenderUnavailable(res.renderer === 'unavailable');
      })
      .catch((err: unknown) => {
        // 失败后前端降级成"序号缩略图"，外观与"这页本来就没有渲染图"一样 → 需说明。
        if (cancelled) return;
        setRenderUnavailable(false);
        reportProbe('thumbnails', err, 'editor.thumbnailsFailed');
      });
    return () => {
      cancelled = true;
    };
  }, [slidesState, requestIdentity, projectId, probesReloadKey, reportProbe, clearProbe]);

  // M3 ⑥：加载项目内"无备注页讲稿来源"选择（持久化，供生成草稿时 Worker 尊重）。
  useEffect(() => {
    if (slidesState.mode !== 'real') {
      setSlideSources({});
      return;
    }
    let cancelled = false;
    getSlideScriptSources(requestIdentity, projectId)
      .then((res) => {
        if (cancelled) return;
        clearProbe('scriptSources');
        const map: Record<string, SlideScriptSource> = {};
        for (const item of res.sources) map[item.slideId] = item;
        setSlideSources(map);
      })
      .catch((err: unknown) => {
        // 失败后来源选择整体不可见（功能消失）；"未配置 store"属未提供能力，reportProbe 会放行。
        if (!cancelled) reportProbe('scriptSources', err, 'editor.scriptSourceFailed');
      });
    return () => {
      cancelled = true;
    };
  }, [slidesState, requestIdentity, projectId, probesReloadKey, reportProbe, clearProbe]);

  // 重建当前配音的播放清单（getNarration → manifest → realManifest）。
  // 作为「生成完成后的兜底"刷新"」：同步轮询窗口（generateNarrationFor 的 120s）结束后，
  // 若配音任务仍在后台生成（超长 PPT/慢 TTS），本函数在任务结束被 5s 轮询发现时执行，
  // 让中间预览区的播放器自动出现，无需用户手工刷新浏览器。失败静默（不打扰编辑），
  // 主路径（挂载 + 同步轮询成功）各有自己的错误处理，这里只在可得时更新。
  const refreshNarrationManifest = useCallback(async () => {
    if (slidesState.mode !== 'real') return;
    const revNo = Number(slidesState.revisionNo) || 0;
    if (!revNo) return;
    try {
      const status = await getRevisionNarration(requestIdentity, projectId, revNo);
      clearProbe('narration');
      setExportPagePngKeys(status.pagePngKeys ?? []);
      if (!status.ready || !status.timelineKey) return;
      if (Number(status.revisionNo) !== revNo) return;
      const manifest = await getPlaybackManifest({
        identity: requestIdentity,
        projectId,
        timelineKey: status.timelineKey,
        pagePngKeys: status.pagePngKeys ?? [],
        ttlSeconds: 900
      });
      if (!manifestMatchesSlides(manifest, slidesState.slides)) return;
      setRealManifest(manifest);
      setNarrationStatus({
        phase: 'ready',
        message: (status.pagePngKeys ?? []).length > 0 ? t('editor.narrationReadyImages') : t('editor.narrationReadyNoImages')
      });
    } catch {
      // 后台刷新失败不升级为错误（任务结束动作各有自己的错误路径）。
    }
  }, [slidesState, requestIdentity, projectId, t, clearProbe]);

  // 活跃生成任务轮询与配音结束回调收敛到领域 hook。
  const { activeGenJobs, refreshNow: refreshActiveGenJobs } = useEditorGenerationJobs(requestIdentity, projectId, refreshNarrationManifest);
  const { exportJobs, trackExport, dismissExport } = useExportCompletion(requestIdentity);
  const [projectArtifactsOpen, setProjectArtifactsOpen] = useState(false);
  const [collabOpen, setCollabOpen] = useState(false);
  const [exportPreview, setExportPreview] = useState<{ artifactId: string; format: string } | null>(null);

  // 语言与源版本请求头由下方 requestIdentity 显式携带（卸载编辑器即失效，不污染其他页面）。

  const persistScriptLanguage = (language: string) => {
    scriptLanguageRef.current = language;
    setScriptLanguage(language);
    try {
      window.localStorage.setItem(`ppts:script-language:${projectId}`, language);
    } catch {
      /* ignore */
    }
  };

  // 已有讲稿：**一次批量拉取**（GET /projects/{pid}/scripts），不再逐页串行 Get。
  //
  // 逐页串行是 O(N) 次往返，页数越多越明显：实测 38 页项目 5760ms，而批量端点 171ms（34×）。
  // 更关键的是 realScripts 直到循环结束才整体赋值，所以页数多的项目右侧讲稿区会**空白数秒**，
  // 期间点缩略图切页看起来"讲稿不跟着切"（2 页项目 ~300ms，不易察觉 —— 这正是"有项目差异"的原因）。
  // 批量端点还顺带避免了 N 次全量 revision 负载（每页都带回全部 segments）。
  //
  // 失败不静默（A26）：区分「这些页确实没有讲稿」（端点不返回该 slideId）与
  // 「加载失败」（请求出错 → 给原因 + 重试），否则"加载失败"会被渲染成"没有讲稿"。
  useEffect(() => {
    if (slidesState.mode !== 'real') return undefined;
    let cancelled = false;
    void (async () => {
      try {
        const { scripts } = await listProjectScripts(requestIdentity, projectId);
        if (cancelled) return;
        const found: Record<string, ScriptRevision> = {};
        // 端点按项目列出（含**其它版本残留**的 slideId，如上一版才有的页），
        // 必须按当前版本的页集过滤：realScripts 的键数被当作"已生成页数"用
        // （scriptReadyCount / 配音页数提示），全收会让 "已生成 N / M 页" 虚高。
        const allowed = new Set(slidesState.slides.map((slide) => slide.slideId));
        for (const rev of scripts) {
          if (rev.slideId && allowed.has(rev.slideId)) found[rev.slideId] = rev;
        }
        setRealScripts(found);
        setScriptsLoadError(null);
      } catch (error) {
        if (cancelled) return;
        setRealScripts({});
        setScriptsLoadError(describeApiError(error, t('editor.scriptsLoadFailed'), t));
      } finally {
        if (!cancelled) setScriptsLoaded(true);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [slidesState, requestIdentity, projectId, scriptLanguage, scriptsRefreshNonce, t]);

  // 语音属性：加载项目已保存的（模型/音色/语速）+ 可选模型与音色（来自 TTS 网关配置）。
  // 没有真实音色时不再退到开发占位值；占位音色会被正式 TTS 上游拒绝，生成必失败。
  useEffect(() => {
    let cancelled = false;
    (async () => {
      let models: VoiceModel[] = [];
      try {
        models = await listVoiceModels(requestIdentity, projectId);
        clearProbe('voiceModels');
      } catch (err: unknown) {
        // 网关未启用（isUnimplemented）→ 保持空列表走开发兜底，reportProbe 会放行；
        // 否则必须报错：此时界面会说"无可用语音模型"，等于把故障说成"平台没这能力"。
        if (!cancelled) reportProbe('voiceModels', err, 'editor.voiceModelsFailed');
      }
      // 我的音色（声音克隆）：探测失败只隐藏分组，不影响系统音色；不占用 voiceModels 探针。
      let clones: VoiceClone[] = [];
      try {
        const data = await listVoiceClones(requestIdentity);
        clones = (data.clones ?? []).filter((c) => c.status === 'ready');
      } catch {
        // 能力未上线 / 只读成员：不报错，音色下拉只显示系统音色。
      }
      if (cancelled) return;
      setVoiceClones(clones);

      let saved: ProjectVoiceSettings | null = null;
      try {
        saved = await getVoiceSettings(requestIdentity, projectId);
        clearProbe('voiceSettings');
      } catch (err: unknown) {
        // 失败时下面的取值会退回缺省（语速 100%、开发音色）→ 用户已存的音色像被清空了。
        if (!cancelled) reportProbe('voiceSettings', err, 'editor.voiceSettingsFailed');
      }
      if (cancelled) return;
      // 把克隆音色合并进每个模型的 voices：worker 端按 clone: 前缀解析用户样本，
      // 与所选模型无关；这样换模型不会让已选的克隆音色消失。
      const cloneIDs = clones.map((c) => c.id);
      if (cloneIDs.length > 0) {
        models = models.map((m) => ({
          ...m,
          voices: [...m.voices.filter((v) => !v.startsWith('clone:')), ...cloneIDs]
        }));
      }
      setVoiceModels(models);

      const savedModel = saved?.model && models.some((m) => m.name === saved?.model) ? saved.model : '';
      const chosen = models.find((m) => m.name === savedModel) ?? models.find((m) => m.isDefault) ?? models[0];
      setVoiceModelName(chosen?.name ?? '');

      const available = chosen?.voices ?? [];
      const chosenVoice = saved?.voice && available.includes(saved.voice) ? saved.voice : available[0];
      setVoiceId(chosenVoice || '');
      setRatePercent(saved?.ratePercent && saved.ratePercent > 0 ? saved.ratePercent : 100);
    })();
    return () => {
      cancelled = true;
    };
  }, [requestIdentity, projectId, probesReloadKey, reportProbe, clearProbe]);

  // B2 M2 ⑧：Ctrl/Cmd+S 立即保存当前页草稿（阻止浏览器保存网页）。
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && (event.key === 's' || event.key === 'S')) {
        event.preventDefault();
        scriptEditorRef.current?.flush();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  // B2 M2 ⑧：存在未保存稿时，离开页面前提示。
  useEffect(() => {
    setNavigationGuard(() => (unsaved || scriptEditorRef.current?.isDirty()) ? t('editor.unsavedLeaveConfirm') : null);
    const onBeforeUnload = (event: BeforeUnloadEvent) => {
      // isDirty() 还覆盖"已切走的页仍有未落库草案"（R-13）：父级的 unsaved 只反映当前显示页的状态。
      if (unsaved || scriptEditorRef.current?.isDirty()) {
        event.preventDefault();
        event.returnValue = '';
      }
    };
    window.addEventListener('beforeunload', onBeforeUnload);
    return () => {
      setNavigationGuard(null);
      window.removeEventListener('beforeunload', onBeforeUnload);
    };
  }, [unsaved, t]);

  const isReady = slidesState.mode === 'real';
  const activeSlide = isReady ? slidesState.slides.find((slide) => slide.slideId === activeSlideID) : undefined;
  const activeRenderURL = activeSlide ? renderUrls[activeSlide.slideId] : undefined;
  const activeRealScript = isReady ? realScripts[activeSlideID] : undefined;
  const activeIndex = isReady ? slidesState.slides.findIndex((slide) => slide.slideId === activeSlideID) : -1;
  const segmentStartUs = useMemo(() => {
    const out: Record<string, number> = {};
    if (!realManifest?.timelineJson) return out;
    try {
      const tl = JSON.parse(realManifest.timelineJson) as { slides?: Array<{ slideId: string; segments?: Array<{ segmentId: string; startUs: number }> }> };
      for (const sl of tl.slides ?? []) {
        for (const seg of sl.segments ?? []) {
          if (!(seg.segmentId in out)) out[seg.segmentId] = seg.startUs;
          const shortId = seg.segmentId.startsWith(`${sl.slideId}:`) ? seg.segmentId.slice(sl.slideId.length + 1) : seg.segmentId;
          if (!(shortId in out)) out[shortId] = seg.startUs;
        }
      }
    } catch {
      /* 时间轴尚未就绪时不显示假时间 */
    }
    return out;
  }, [realManifest?.timelineJson]);
  // 当前页的讲稿来源选择（无备注页）。
  const activeSource = activeSlide ? slideSources[activeSlide.slideId]?.source ?? 'layout' : 'layout';
  const activeCustom = activeSlide ? slideSources[activeSlide.slideId]?.customText ?? '' : '';
  const canAutoCreateScriptFromNotes = Boolean(
    isReady &&
      activeSlideID &&
      activeSlide?.hasNotes &&
      !activeRealScript &&
      scriptsLoaded &&
      notesSlideID === activeSlideID &&
      slideNotesText.trim() &&
      !autoNotesFailed.includes(activeSlideID)
  );

  // 语音生成进度：来自对活跃任务的 5s 轮询，用于讲稿栏按钮后的进度/状态指示。
  // 只认**当前展示版本**的配音任务：项目里别的版本在生成时不应让本版本的讲稿栏显示"正在生成语音"。
  const currentRevNo = Number(slidesState.mode === 'real' ? slidesState.revisionNo : 0) || 0;
  const activeNarrationJob = activeGenJobs.find(
    (job) => job.kind === 'narration' && currentRevNo > 0 && jobRevisionNo(job) === currentRevNo
  );
  const voiceBusy = narrationStatus.phase === 'generating' || Boolean(activeNarrationJob);
  const voiceProgress = activeNarrationJob ? activeNarrationJob.progressPercent : -1;
  const voiceStatusText =
    activeNarrationJob &&
    (activeNarrationJob.state === 'JOB_STATE_QUEUED' || activeNarrationJob.state === 'JOB_STATE_RETRY_WAIT')
      ? t('editor.voiceProgressQueued')
      : t('editor.voiceProgressRunning');

  const oneDraftStorageKey = `ppts:one-draft:${projectId}`;

  // 成稿前的跳过预估（估算，非承诺值；口径与边界见 ./projectEditor/oneClickPlan）。
  const oneDraftPlan = useMemo(
    () =>
      slidesState.mode === 'real'
        ? computeOneDraftPlan({
            slides: slidesState.slides,
            scripts: realScripts,
            source: oneDraftSource,
            overwrite: oneDraftOverwrite,
            language: oneDraftLanguage,
            panelLanguage: scriptLanguage
          })
        : null,
    [slidesState, realScripts, oneDraftSource, oneDraftOverwrite, oneDraftLanguage, scriptLanguage]
  );

  useEffect(() => {
    const saved = window.localStorage.getItem(oneDraftStorageKey);
    if (saved) setOneDraftJobId(saved);
  }, [oneDraftStorageKey]);

  // oneDraft 进度轮询由统一轮询 hook 驱动（页面隐藏暂停 + 失败指数退避）；
  // 任务达终态时通过 oneDraftPolling.stop() 主动停止。refresh 存进 ref 供 hook 调用。
  const oneDraftRefreshRef = useRef<() => Promise<void>>(() => Promise.resolve());
  useEffect(() => {
    if (!oneDraftJobId) return;
    let cancelled = false;
    // 进度前进时增量刷新讲稿：让已完成的页**边跑边显示**，而不是整任务结束后才出现。
    let lastPct = -1;
    const total = slidesState.mode === 'real' ? slidesState.slides.length : 0;
    const refresh = async () => {
      try {
        const job = await getJob(requestIdentity, oneDraftJobId);
        if (cancelled) return;
        const pct = Math.max(0, Math.min(100, job.progressPercent || 0));
        const done = total > 0 ? Math.round((pct / 100) * total) : pct;
        if (job.state === 'JOB_STATE_SUCCEEDED') {
          oneDraftPolling.stop();
          setOneDraftRunning(false);
          setOneDraftProgress({ done: total || 100, total: total || 100, message: t('editor.oneDraftProgressComplete', { total: total || 100 }) });
          // 逐页结果：进度百分比只说明"跑完了"，跳过与降级的页都不会体现在百分比里。
          // 步骤计数是后端逐页登记的结果（success=生成 / skipped=跳过 / degraded=保留原文），
          // 取不到时明确标注不可用，不编数字。
          try {
            const detail = await getJobDetail(requestIdentity, oneDraftJobId);
            if (!cancelled) {
              if (detail.stepsError) {
                setOneDraftResult(null);
                setOneDraftReasons([]);
                setOneDraftResultUnavailable(true);
              } else {
                const counts = detail.stepCounts ?? {};
                setOneDraftResult({
                  generated: counts.success ?? 0,
                  skipped: counts.skipped ?? 0,
                  degraded: counts.degraded ?? 0,
                  failed: counts.failed ?? 0
                });
                // 逐页原因：降级/失败排前面（那是"为什么不能用"），成功页的提示排后面
                // （那是"哪个数字是模型自己数出来的，请核对"）。只说"3 页降级"用户无从下手。
                {
                  const withReason = (detail.steps ?? []).filter((s) => s.reason);
                  const urgent = withReason.filter((s) => s.state === 'degraded' || s.state === 'failed');
                  const notes = withReason.filter((s) => s.state === 'success');
                  setOneDraftReasons(
                    [...urgent, ...notes].slice(0, 3).map((s) => s.reason as string)
                  );
                }
                setOneDraftResultUnavailable(false);
              }
            }
          } catch {
            if (!cancelled) {
              setOneDraftResult(null);
              setOneDraftReasons([]);
              setOneDraftResultUnavailable(true);
            }
          }
          if (slidesState.mode === 'real') {
            const found: Record<string, ScriptRevision> = {};
            await Promise.all(slidesState.slides.map(async (slide) => {
              try {
                found[slide.slideId] = await getScript(requestIdentity, projectId, slide.slideId);
              } catch {
                // 单页刷新失败不影响任务完成提示。
              }
            }));
            if (!cancelled && Object.keys(found).length > 0) setRealScripts((current) => ({ ...current, ...found }));
            if (!cancelled) setScriptsRefreshNonce((n) => n + 1);
          }
          return;
        }
        if (job.state === 'JOB_STATE_FAILED' || job.state === 'JOB_STATE_CANCELED') {
          oneDraftPolling.stop();
          setOneDraftRunning(false);
          setOneDraftProgress({ done, total: total || 100, message: friendlyOneDraftError(job.lastError?.message || '') });
          return;
        }
        setOneDraftRunning(true);
        setOneDraftProgress({ done, total: total || 100, message: t('editor.oneDraftProgressPercent', { percent: pct }) });
        // 进度前进 = 有页已完成：批量拉一次讲稿并合并（增量可见）。失败不影响任务本身。
        if (pct > lastPct) {
          lastPct = pct;
          if (slidesState.mode === 'real') {
            try {
              const { scripts } = await listProjectScripts(requestIdentity, projectId);
              if (!cancelled) {
                const allowed = new Set(slidesState.slides.map((slide) => slide.slideId));
                const found: Record<string, ScriptRevision> = {};
                for (const rev of scripts) {
                  if (allowed.has(rev.slideId)) found[rev.slideId] = rev;
                }
                if (Object.keys(found).length > 0) {
                  setRealScripts((current) => ({ ...current, ...found }));
                }
              }
            } catch {
              // 增量刷新失败不提示：任务完成时会再做一次完整刷新。
            }
          }
        }
      } catch (error) {
        if (!cancelled) setOneDraftProgress((current) => ({ ...current, message: friendlyOneDraftError(error instanceof Error ? error.message : '') }));
      }
    };
    oneDraftRefreshRef.current = refresh;
    return () => {
      cancelled = true;
    };
  }, [requestIdentity, oneDraftJobId, projectId, slidesState, t]);

  // 统一轮询 hook 驱动 oneDraft 进度刷新：enabled 随任务是否存在启停，隐藏暂停 + 失败退避。
  const oneDraftPolling = usePolling(async () => { await oneDraftRefreshRef.current(); }, {
    intervalMs: 2000,
    enabled: oneDraftJobId != null,
  });

  // 提交通道：**按传入的 slideId** 提交（不再闭包 activeSlideID）——
  // 提交在途时用户可能已切页，原页在途期间的编辑仍须能落库（R-13，见 ScriptEditor 草案表）。
  const commitRealScript = useCallback(
    async (slideId: string, segments: ScriptSegment[], expectedRevision: number): Promise<ScriptRevision> => {
      const result = await updateScriptApi(requestIdentity, projectId, slideId, expectedRevision, segments);
      if (result.conflict && result.latest) {
        setConflict({
          slideId,
          localText: segments.map((segment) => segment.displayText).join('\n\n'),
          latest: result.latest
        });
        // 抛哨兵错误：编辑器据此**放弃**本地草案（本地文本已存进 conflict.localText，
        // 两条出口都在本组件的对照面板里），避免把用户明确放弃的文本自动写回去。
        throw new ScriptConflictError(t('editor.conflict.default'));
      }
      return result.revision;
    },
    [requestIdentity, projectId, t]
  );

  // B2 M2 ⑧：切换页面前先刷新（提交）当前页待保存队列，避免丢失未保存编辑。
  const handleSlideSelect = (slideId: string) => {
    if (slideId === activeSlideID) return;
    scriptEditorRef.current?.flush();
    // 单页动效视频只属于刚才那一页：切页后留着就是「拿上一页的画面判断这一页」。
    clearStagePreview();
    setActiveSlideID(slideId);
  };

  // 批量套用：左侧页轨进入多选态后，点页 = 勾选/取消，不再切页。
  // 模板固定为进入多选时的当前页；切页需先退出多选，避免"模板悄悄换了"。
  const batchScope = {
    projectId,
    sourceRevisionNo: Number(slidesState.mode === 'real' ? slidesState.revisionNo : 0) || initRevisionNo || 0,
    language: scriptLanguage || undefined
  };
  const toggleBatchMode = () => {
    setBatchMode((on) => {
      if (on) setBatchSelected([]);
      setBatchError('');
      return !on;
    });
  };
  const onBatchRowClick = (slideId: string) => {
    if (!batchMode) {
      handleSlideSelect(slideId);
      return;
    }
    setBatchSelected((prev) => prev.includes(slideId) ? prev.filter((id) => id !== slideId) : [...prev, slideId]);
    setBatchMessage('');
    setBatchError('');
  };
  const runBatchApply = async () => {
    if (!activeSlideID || batchBusy || slidesState.mode !== 'real') return;
    const targets = batchTargets(batchSelected, activeSlideID);
    if (targets.length === 0) {
      setBatchError(t('editor.animationBatchNoTarget'));
      return;
    }
    setBatchBusy(true);
    setBatchError('');
    setBatchMessage('');
    try {
      const result = await applyAnimationBatch(requestIdentity, batchScope, activeSlideID, targets);
      // 汇总与逐页结果必须自洽，否则"已套用"就是假反馈。
      if (!batchApplyConsistent(result)) {
        setBatchError(t('editor.animationBatchInconsistent'));
        setBatchUndo(null);
        return;
      }
      setBatchUndo(restorableSnapshots(result.previous));
      setBatchMessage(t('editor.animationBatchResult', { applied: result.applied }));
      setBatchSelected([]);
      reloadProbes();
    } catch (error) {
      setBatchUndo(null);
      const details = error instanceof ConnectError ? error.details : undefined;
      const results = details?.results;
      if (error instanceof ConnectError && error.code === 'batch_ineligible' && Array.isArray(results)) {
        const reasons = summarizeBatchReasons(results as never, (reason) =>
          t(APPLY_ALL_REASON_KEYS[reason] ?? 'editor.animationApplyAllReasonStore'));
        setBatchError(t('editor.animationBatchRejected', { reasons }));
      } else {
        setBatchError(describeApiError(error, t('editor.animationBatchFailed'), t));
      }
    } finally {
      setBatchBusy(false);
    }
  };
  const runBatchUndo = async () => {
    if (batchBusy || !batchUndo) return;
    setBatchBusy(true);
    setBatchError('');
    setBatchMessage('');
    try {
      const result = await restoreAnimationBatch(requestIdentity, batchScope, batchUndo);
      setBatchMessage(t('editor.animationBatchUndone', { count: result.restored }));
      setBatchUndo(null);
      reloadProbes();
    } catch (error) {
      setBatchError(describeApiError(error, t('editor.animationBatchFailed'), t));
    } finally {
      setBatchBusy(false);
    }
  };

  // 方向键翻页：基于真实页面列表（非配音时间轴），缩略图轨 / 阅览区 / 讲稿栏随
  // activeSlideID 一起联动。用 latest-ref 只挂一次监听。
  //   - 窗口级监听 → 浏览器全屏与 Player 全屏下同样生效；
  //   - 内嵌 Player 已让出方向键（见 Player.tsx），此处是唯一翻页入口，不会一次按键翻两页；
  //   - 焦点在 input/select/textarea/contenteditable 时不接管（编辑不丢光标）；
  //   - 对话框（一键成稿 / 语音属性 / 导出）打开时不翻页。
  const arrowNavRef = useRef<(event: KeyboardEvent) => void>(() => {});
  arrowNavRef.current = (event) => {
    if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
    if (oneDraftOpen || activeScriptTab !== 'script' || exportOpen || oneClickOpen) return;
    const active = document.activeElement as HTMLElement | null;
    const tag = active ? active.tagName.toLowerCase() : '';
    const isTextInput =
      tag === 'input' || tag === 'select' || tag === 'textarea' || Boolean(active?.isContentEditable);
    if (isTextInput) return;
    if (slidesState.mode !== 'real' || slidesState.slides.length === 0) return;
    if (event.key !== 'ArrowLeft' && event.key !== 'ArrowRight' && event.key !== 'ArrowUp' && event.key !== 'ArrowDown') return;
    const idx = slidesState.slides.findIndex((slide) => slide.slideId === activeSlideID);
    if (idx < 0) return;
    const next = slidesState.slides[idx + (event.key === 'ArrowLeft' || event.key === 'ArrowUp' ? -1 : 1)];
    if (!next) return;
    event.preventDefault();
    handleSlideSelect(next.slideId);
  };
  useEffect(() => {
    const listener = (event: KeyboardEvent) => arrowNavRef.current(event);
    window.addEventListener('keydown', listener);
    return () => window.removeEventListener('keydown', listener);
  }, []);

  // M3 ②：段落工具栏"缩短/润色/衔接"→ 同步 LLM 改写（/scripts/rewrite）。成功返回新文本，
  // 由 ScriptEditor 经本地草稿自动保存落库并点亮"语音待更新"；失败抛错呈现。
  const rewriteActive = useCallback(
    async (text: string, action: RewriteAction) => {
      if (!isReady || !canEditScript) throw new Error(t('editor.rewriteNotAllowed'));
      const result = await rewriteScriptText(requestIdentity, projectId, activeSlideID, text, action);
      return result.text;
    },
    [requestIdentity, projectId, activeSlideID, isReady, canEditScript, t]
  );

  const rewriteError = useCallback(
    (message: string) => {
      setDraftStatus({ phase: 'error', message });
    },
    []
  );

  // M3 ⑥：保存单页讲稿来源选择（无备注页显式指定驱动草稿来源）。
  const saveSlideSource = useCallback(
    async (slideId: string, source: string, customText = '') => {
      try {
        const saved = await setSlideScriptSource(requestIdentity, projectId, slideId, source, customText);
        setSlideSources((current) => ({ ...current, [slideId]: saved }));
      } catch (error) {
        setDraftStatus({ phase: 'error', message: error instanceof Error ? error.message : t('editor.sourceSaveFailed') });
      }
    },
    [requestIdentity, projectId, t]
  );

  const handleScriptStatus = useCallback((status: ScriptEditorStatus) => {
    setUnsaved(status !== 'saved');
  }, []);

  // 讲稿被改动：标记"语音待更新"，供讲稿栏提示。
  const handleScriptEdited = useCallback(() => setVoiceDirty(true), []);

  // 语音属性弹窗：可用音色（来自所选模型的网关配置）。
  const voicesForModel = (name: string): string[] => voiceModels.find((m) => m.name === name)?.voices ?? [];

  // 草稿值 + 保存动作（见 ./projectEditor/useVoiceDraft）；配音流水线仍留在编辑器。
  const voiceDraft = useVoiceDraft({ identity: requestIdentity, projectId, t, voiceOptions: voicesForModel });

  const friendlyOneDraftError = (message: string): string => {
    if (/context deadline exceeded|Client\.Timeout|awaiting headers/i.test(message)) {
      return t('editor.oneDraftTimeout');
    }
    return message || t('editor.oneDraftProgressJobFailed');
  };

  // 读取"未配音/讲稿已更新"的页，供弹窗展示增量范围。
  const refreshVoiceStale = async () => {
    setVoiceStaleLoading(true);
    try {
      const res = await getNarrationStale(requestIdentity, projectId);
      clearProbe('voiceStale');
      setVoiceStaleIds(res.slides.filter((slide) => slide.stale).map((slide) => slide.slideId));
    } catch (err: unknown) {
      // 原实现失败即置空数组 → 界面提示"语音全部最新"，与"确实无需更新"完全同貌（A26）。
      setVoiceStaleIds([]);
      reportProbe('voiceStale', err, 'editor.voiceStaleFailed');
    } finally {
      setVoiceStaleLoading(false);
    }
  };

  const refreshAnimationStale = async () => {
    try {
      const res = await getStaleAnimationAnchors(requestIdentity, projectId, {
        sourceRevisionNo: activeSourceRevision
      });
      setAnimationStaleCount(res.slides?.length ?? 0);
    } catch {
      setAnimationStaleCount(0);
    }
  };

  const openVoiceDialog = () => {
    // 草稿回到已保存值、生成方式回到增量、清掉上次失败提示，再拉一次待配音范围。
    voiceDraft.reset({ model: voiceModelName, voice: voiceId, ratePercent });
    setActiveScriptTab('voice');
    void refreshVoiceStale();
  };

  const selectScriptTab = (tab: 'script' | 'voice' | 'animation') => {
    if (tab === 'voice') {
      openVoiceDialog();
    } else if (tab === 'animation') {
      // 动效需要真实页面；无页面时不切换（按钮也会禁用）。
      if (slidesState.mode !== 'real' || !activeSlideID) return;
      setActiveScriptTab('animation');
    } else {
      setActiveScriptTab('script');
      // 只切 Tab，不动主舞台预览——预览归主区域管，Tab 切换不越界清理。
    }
  };

  // 音色试听：草稿值 → 一次性 Blob。串音（换档/关窗即清）与泄漏（替换/卸载 revoke）
  // 都封在 hook 里，见 ./projectEditor/useVoicePreview。
  const {
    loading: voicePreviewLoading,
    url: voicePreviewURL,
    error: voicePreviewError,
    model: voicePreviewModel,
    durationMs: voicePreviewDuration,
    play: playVoicePreview
  } = useVoicePreview({
    identity: requestIdentity,
    projectId,
    t,
    model: voiceDraft.draft.model,
    voice: voiceDraft.draft.voice,
    ratePercent: voiceDraft.draft.ratePercent,
    panelOpen: activeScriptTab === 'voice'
  });

  // 「配音」：先保存语音配置，再按所选生成方式发起配音任务。
  // 保存失败时抽屉保持打开、草稿值不丢——用户能直接改完再点一次。
  const voiceDialogGenerate = async () => {
    const saved = await voiceDraft.save();
    if (!saved) return;
    setVoiceModelName(saved.model);
    setRatePercent(saved.ratePercent || 100);
    if (saved.voice) setVoiceId(saved.voice);
    setActiveScriptTab('script');
    // 生成在列表页继续；进度显示在讲稿栏与顶部任务提示。
    void runVoiceGeneration(voiceDraft.genMode, {
      voiceId: saved.voice || voiceDraft.draft.voice,
      ratePercent: saved.ratePercent || voiceDraft.draft.ratePercent,
      // 传刚保存的模型而不是 state：setVoiceModelName 是异步的，这一行紧随其后执行时
      // state 还没更新，用 state 会让"刚选的模型"丢掉一次。
      model: saved.model || voiceDraft.draft.model
    });
  };

  const acceptLatest = () => {
    if (!conflict) return;
    setRealScripts((current) => ({ ...current, [conflict.latest.slideId]: conflict.latest }));
    setConflict(null);
  };

  const retryWithLatest = async () => {
    if (!conflict) return;
    const local = conflict.localText.split(/\n{2,}/);
    const segments = conflict.latest.segments.map((segment, index) => {
      const text = local[index] ?? conflict.localText;
      return { ...segment, displayText: text, spokenText: text };
    });
    try {
      const result = await updateScriptApi(requestIdentity, projectId, conflict.slideId, conflict.latest.revision, segments);
      if (result.conflict && result.latest) {
        setConflict({ ...conflict, latest: result.latest });
        return;
      }
      setRealScripts((current) => ({ ...current, [conflict.slideId]: result.revision }));
      setConflict(null);
    } catch (error) {
      setDraftStatus({ phase: 'error', message: error instanceof Error ? error.message : t('editor.saveFailed') });
    }
  };

  const commitError = (message: string) => {
    setDraftStatus({ phase: 'error', message });
  };

  // 生成/重新生成讲稿：按模式对指定页生成，轮询直到 revision 变化（避免读到旧稿）。
  const generateScript = async (
    mode: ScriptMode,
    slideIds: string[],
    overwrite = false,
    options: { language?: string; sourceMode?: 'notes_first' | 'page_content' | 'notes_only' } = {}
  ) => {
    if (!isReady || draftStatus.phase === 'generating') return false;
    if (slideIds.length === 0) {
      setDraftStatus({ phase: 'error', message: t('editor.noScriptsInScope') });
      return false;
    }
    // 记录基线 revision：只有拿到不同的 revision 才认为新稿已落库。
    const baseline: Record<string, number> = {};
    const baselineText: Record<string, string> = {};
    for (const id of slideIds) {
      baseline[id] = Number(realScripts[id]?.revision ?? -1);
      baselineText[id] = (realScripts[id]?.segments ?? []).map((segment) => segment.displayText).join('\n');
    }

    setDraftStatus({ phase: 'generating', message: t('editor.generateQueued', { mode: modeLabel(mode, t) }) });
    try {
      // 统一走原生端点：它会绑定项目当前版本，并支持来源/受众/风格/长度与覆盖策略。
      await regenerateScriptDraft(requestIdentity, projectId, slideIds, mode, { ...options, overwrite });
      const targets = slidesState.mode === 'real' ? slidesState.slides.filter((slide) => slideIds.includes(slide.slideId)) : [];
      const found: Record<string, ScriptRevision> = {};
      const deadline = Date.now() + 120_000;
      while (Date.now() < deadline) {
        for (const slide of targets) {
          if (found[slide.slideId]) continue;
          try {
            const rev = await getScript(requestIdentity, projectId, slide.slideId);
            if (Number(rev.revision) !== baseline[slide.slideId]) found[slide.slideId] = rev;
          } catch {
            // 尚未生成完成，继续等待。
          }
        }
        if (Object.keys(found).length > 0) setRealScripts((current) => ({ ...current, ...found }));
        if (targets.every((slide) => found[slide.slideId])) break;
        await sleep(1500);
      }
      const ready = targets.length > 0 && targets.every((slide) => found[slide.slideId]);
      // 与生成前文本对比：内容未变时给出明确反馈（如原文朗读对已是原文的页）。
      const textOf = (rev: ScriptRevision) => rev.segments.map((segment) => segment.displayText).join('\n');
      const changed = targets.some(
        (slide) => found[slide.slideId] && textOf(found[slide.slideId]) !== (baselineText[slide.slideId] ?? '')
      );
      // 讲稿内容确实变化时才标记"语音待更新"，避免无变化的空操作也提示。
      if (changed) setVoiceDirty(true);
      setDraftStatus(
        ready
          ? {
              phase: 'ready',
              message: changed
                ? t('editor.generateDone', { count: targets.length })
                : t('editor.scriptUnchanged')
            }
          : { phase: 'error', message: t('editor.generateBackground') }
      );
      return ready;
    } catch (error) {
      setDraftStatus({ phase: 'error', message: error instanceof Error ? error.message : t('editor.generateFailed') });
      return false;
    }
  };

  // 生成面板（语音抽屉）沿用所选模式，针对当前页。
  const generateAll = () => void generateScript(draftMode, [activeSlideID]);

  useEffect(() => {
    if (!canAutoCreateScriptFromNotes || !activeSlideID) return;
    if (autoNotesDraftRef.current.has(activeSlideID)) return;
    if (draftStatus.phase === 'generating' || oneDraftRunning) return;
    autoNotesDraftRef.current.add(activeSlideID);
    void generateScript('SCRIPT_MODE_ORIGINAL', [activeSlideID], false, { sourceMode: 'notes_only' }).then((ok) => {
      if (!ok) setAutoNotesFailed((prev) => (prev.includes(activeSlideID) ? prev : [...prev, activeSlideID]));
    });
  }, [activeSlideID, canAutoCreateScriptFromNotes, draftStatus.phase, oneDraftRunning]);

  const submitOneDraft = async () => {
    if (slidesState.mode !== 'real' || oneDraftRunning) return;
    const slideIds = slidesState.slides.map((slide) => slide.slideId);
    const targetSeconds = oneDraftLength === 'brief' ? 30 : oneDraftLength === 'detailed' ? 90 : 60;
    // 生成语言即讲稿展示语言：先切换偏好，面板随后按该语言加载生成结果。
    persistScriptLanguage(oneDraftLanguage);
    setOneDraftRunning(true);
    setOneDraftResult(null);
    setOneDraftResultUnavailable(false);
    setOneDraftProgress({ done: 0, total: slideIds.length, message: t('editor.oneDraftProgressStart') });
    try {
      const result = await regenerateScriptDraft(requestIdentity, projectId, slideIds, oneDraftMode, {
        language: oneDraftLanguage,
        sourceMode: oneDraftSource,
        audience: oneDraftAudience,
        style: oneDraftStyle,
        targetSeconds,
        overwrite: oneDraftOverwrite === 'overwrite_all'
      });
      window.localStorage.setItem(oneDraftStorageKey, result.jobId);
      setOneDraftJobId(result.jobId);
      setOneDraftProgress({ done: 0, total: slideIds.length, message: t('editor.oneDraftProgressQueued') });
    } catch (error) {
      setOneDraftRunning(false);
      setOneDraftProgress({ done: 0, total: slideIds.length, message: friendlyOneDraftError(error instanceof Error ? error.message : t('editor.generateFailed')) });
    }
  };

  // 原文朗读：直接用当前页 PPT 备注栏文本覆盖讲稿，避免后台从版面文字误取源。
  const copyNotesToScriptActive = async () => {
    if (!activeSlideID || !activeRealScript) return;
    const notes = slideNotesText.trim();
    if (!notes) {
      setDraftStatus({ phase: 'error', message: t('editor.originalNeedsNotes') });
      return;
    }
    setDraftStatus({ phase: 'generating', message: t('editor.copyingOriginalNotes') });
    try {
      const current = await getScript(requestIdentity, projectId, activeSlideID).catch(() => activeRealScript);
      const base = current.segments[0];
      const segment: ScriptSegment = {
        segmentId: base?.segmentId || 'seg-01',
        slideId: activeSlideID,
        displayText: notes,
        spokenText: notes,
        sourceRefs: [activeSlideID],
        sourceAnchors: [{ slideId: activeSlideID, shapeId: '', kind: 'notes', raw: notes, confidence: 1 }],
        status: 'draft'
      };
      const result = await updateScriptApi(requestIdentity, projectId, activeSlideID, current.revision, [segment]);
      if (result.conflict && result.latest) {
        setRealScripts((current) => ({ ...current, [activeSlideID]: result.latest! }));
        setDraftStatus({ phase: 'error', message: t('script.conflict') });
        return;
      }
      setRealScripts((current) => ({ ...current, [activeSlideID]: result.revision }));
      setVoiceDirty(true);
      setDraftStatus({ phase: 'ready', message: t('editor.originalCopied') });
    } catch (error) {
      setDraftStatus({ phase: 'error', message: error instanceof Error ? error.message : t('editor.generateFailed') });
    }
  };

  // 讲稿栏「重新生成讲稿」：先落库本页未保存编辑，再按所选模式重新生成当前页。
  const regenerateScriptActive = async (mode: ScriptMode) => {
    if (!activeSlideID) return;
    scriptEditorRef.current?.flush();
    const waitDeadline = Date.now() + 5000;
    while (scriptEditorRef.current?.isDirty() && Date.now() < waitDeadline) {
      await sleep(200);
    }
    if (mode === 'SCRIPT_MODE_ORIGINAL') {
      await copyNotesToScriptActive();
      return;
    }
    await generateScript(mode, [activeSlideID], true);
  };

  // 讲稿栏「与原稿对照」（G2-2）：先落库本页未保存编辑，再取服务端对照数据。
  // 不缓存：原文来自解析产物，换了源版本或改了备注后旧数据会指向另一版原文。
  const openScriptCompare = async () => {
    if (!activeSlideID) return;
    setCompareOpen(true);
    setCompareData(null);
    setCompareError('');
    setCompareLoading(true);
    // 右侧必须是"已落库的当前讲稿"：带着未保存编辑去对照，用户会按旧稿做选择，
    // 采用后把刚输入的内容覆盖掉。等待上限与重新生成讲稿一致。
    scriptEditorRef.current?.flush();
    const waitDeadline = Date.now() + 5000;
    while (scriptEditorRef.current?.isDirty() && Date.now() < waitDeadline) {
      await sleep(200);
    }
    // 仍未落库就不取数：拿旧稿做对照，采用后会把刚输入的内容覆盖掉。宁可让用户重试。
    if (scriptEditorRef.current?.isDirty()) {
      setCompareLoading(false);
      setCompareError(t('compare.savePending'));
      return;
    }
    try {
      const data = await getScriptCompare(requestIdentity, projectId, activeSlideID);
      setCompareData(data);
    } catch (error) {
      setCompareData(null);
      setCompareError(describeApiError(error, t('compare.loadFailed'), t));
    } finally {
      setCompareLoading(false);
    }
  };

  // 采用所选：写入本页段落（走编辑器自动保存），然后关闭面板。
  // 多段页面的采用在面板内已禁用；这里不做"合并成一段"的隐式操作。
  // 页守卫：面板打开期间若当前页已变（快捷键切页等），合并结果属于原页，绝不能写进新页。
  const applyScriptCompare = (text: string) => {
    if (!compareData || compareData.slideId !== activeSlideID) {
      setCompareOpen(false);
      return;
    }
    scriptEditorRef.current?.applyText(text);
    setCompareOpen(false);
  };

  // 全部已有讲稿的页（配音时间轴须完整覆盖，否则未提交的页会从播放器消失）。
  const allScriptSlideIds = (includeHidden = false): string[] => {
    // 闭包内 TS 不会沿用 isReady 的别名收窄，需就地判别可辨识联合。
    if (slidesState.mode !== 'real') return activeRealScript ? [activeSlideID] : [];
    const slides = slidesState.slides;
    const ids = slides.filter((slide) => realScripts[slide.slideId]).map((slide) => slide.slideId);
    if (ids.length === 0 && activeRealScript) return [activeSlideID];
    // 隐藏页默认排除：它既不会被放映、也不会进成片，给它配音是白花钱。
    // 单个页面上的操作（如本页重新生成语音）显式传 includeHidden=true —— 那正是
    // "用户选择纳入"的入口。
    return scopeSlideIds(slides, ids, (slide) => slide.slideId, includeHidden);
  };

  // 有讲稿的隐藏页数量：用来在配音面板说明"这几页被跳过了"，而不是让用户以为生成漏了页。
  const hiddenScriptCount =
    slidesState.mode === 'real'
      ? slidesState.slides.filter((slide) => isHiddenPage(slide) && realScripts[slide.slideId]).length
      : 0;

  // 核心配音流程：创建生成任务 → 轮询 narration → 构建播放清单。
  // 讲稿随时可编辑、自动保存，不再要求"确认/锁定"（lockConfirmedOnly=false，后端 narration.go:92/110
  // 仅在 RequireConfirmed 时才校验状态）。
  const generateNarrationFor = async (
    slideIds: string[],
    override: { voiceId?: string; ratePercent?: number; model?: string } = {},
    // bypassCache：仅当用户显式要求"重新生成"时为 true。为 true 时后端跳过内容哈希缓存、
    // 每段真实调用语音合成（会产生真实计费）；为 false 时沿用缓存，避免无谓消耗额度。
    bypassCache = false
  ): Promise<string | null> => {
    if (!isReady || narrationStatus.phase === 'generating') return null;
    if (slideIds.length === 0) {
      const message = t('editor.noScriptsInScope');
      setNarrationStatus({ phase: 'error', message });
      return message;
    }
    const selectedVoice = override.voiceId || voiceId;
    if (!selectedVoice) {
      const message = t('editor.voiceModelEmpty');
      setNarrationStatus({ phase: 'error', message });
      return message;
    }
    const selectedRate = override.ratePercent ?? ratePercent;
    // 模型与音色同理：弹窗路径传刚保存的值，其它入口用界面当前值。
    // 两者都不为空时后端不再回退默认，避免"界面显示 A、实际合成 B"。
    const selectedModel = override.model ?? voiceModelName;
    setNarrationStatus({ phase: 'generating', message: t('editor.narrationQueued') });
    try {
      try {
        const est = await estimateNarration(requestIdentity, projectId, slideIds, selectedVoice, selectedRate);
        setNarrationEstimate(est);
        setNarrationStatus({
          phase: 'generating',
          message: t('editor.narrationEstimate', { minutes: Math.round(est.estimatedSeconds / 60) })
        });
      } catch {
        // 预估失败不阻塞生成。
      }
      const previousTimelineKey = realManifest?.timelineKey ?? '';
      const idempotencyKey = `narration-${projectId}-${Date.now()}`;
      const generation = await createGeneration(requestIdentity, projectId, slideIds, selectedVoice, idempotencyKey, {
        ratePercent: selectedRate,
        lockConfirmedOnly: false,
        bypassCache,
        model: selectedModel
      });
      // B3-M5：生成任务已创建，立即刷新活跃任务，让顶部快照提示尽快出现。
      void refreshActiveGenJobs();
      const deadline = Date.now() + 120_000;
      let status;
      let jobSucceeded = false;
      while (Date.now() < deadline) {
        await sleep(1500);
        try {
          const job = await getJob(requestIdentity, generation.jobId);
          if (job.state === 'JOB_STATE_FAILED' || job.state === 'JOB_STATE_CANCELED') {
            const message = job.lastError?.message || t('editor.narrationFailed');
            setNarrationStatus({ phase: 'error', message });
            return message;
          }
          if (job.state === 'JOB_STATE_SUCCEEDED') jobSucceeded = true;
        } catch {
          // 任务查询失败不阻塞，继续用 narration 状态兜底。
        }
        status = await getRevisionNarration(requestIdentity, projectId, Number(slidesState.revisionNo) || 0);
        setExportPagePngKeys(status.pagePngKeys ?? []);
        if (status.ready && (jobSucceeded || !previousTimelineKey || status.timelineKey !== previousTimelineKey)) break;
      }
      if (!status || !status.ready || (!jobSucceeded && previousTimelineKey && status.timelineKey === previousTimelineKey)) {
        const message = t('editor.narrationBackground');
        setNarrationStatus({ phase: 'error', message });
        return message;
      }
      const manifest = await getPlaybackManifest({
        identity: requestIdentity,
        projectId,
        timelineKey: status.timelineKey,
        pagePngKeys: status.pagePngKeys,
        ttlSeconds: 900
      });
      if (slidesState.mode === 'real' && !manifestMatchesSlides(manifest, slidesState.slides)) {
        setRealManifest(null);
        const message = t('editor.narrationVersionMismatch');
        setNarrationStatus({ phase: 'error', message });
        return message;
      }
      setRealManifest(manifest);
      setVoiceDirty(false);
      void refreshVoiceStale();
      void refreshAnimationStale();
      // 诚实反馈：命中缓存时"重新生成"并未真的重新合成音频。必须说清，
      // 否则用户会把"沿用既有音频"读成"已重新生成"——二者界面表现完全一致。
      const base = status.pagePngKeys.length > 0 ? t('editor.narrationReadyImages') : t('editor.narrationReadyNoImages');
      const synth = status.synthesis ?? null;
      const synthNote = !synth
        ? ''
        : synth.synthesized === 0
          ? ` ${t('editor.narrationAllCached', { count: synth.segments })}`
          : synth.cached === 0
            ? ` ${t('editor.narrationAllSynthesized', { count: synth.segments })}`
            : ` ${t('editor.narrationMixedSynthesis', { synthesized: synth.synthesized, cached: synth.cached })}`;
      setNarrationStatus({ phase: 'ready', message: `${base}${synthNote}` });
      // B3-M5：生成完成后立即收敛提示（无需等下一次轮询）。
      void refreshActiveGenJobs();
      return null;
    } catch (error) {
      let message = error instanceof Error ? error.message : t('editor.narrationFailed');
      if (error instanceof ConnectError && error.code === 'resource_exhausted') {
        const estSec = narrationEstimate != null ? Math.round(narrationEstimate.estimatedSeconds / 60) : null;
        message = estSec ? t('editor.quotaShort', { minutes: estSec }) : t('editor.quotaShortNoEst');
      }
      setNarrationStatus({ phase: 'error', message });
      return message;
    }
  };

  // 配音生成：后端每次都会重建整条时间轴，因此两种模式都提交"全部有讲稿的页"以保留其他页。
  // 区别在语义：增量只在存在"未配音/讲稿已更新"的页时才发起（其余段落按内容哈希命中缓存）；
  // 全部是用户显式要求重新生成，因此 bypassCache=true：跳过内容哈希缓存，真实重新合成并覆盖旧音频。
  const runVoiceGeneration = async (
    mode: 'incremental' | 'full',
    override: { voiceId?: string; ratePercent?: number; model?: string } = {}
  ) => {
    scriptEditorRef.current?.flush();
    const waitDeadline = Date.now() + 5000;
    while (scriptEditorRef.current?.isDirty() && Date.now() < waitDeadline) {
      await sleep(200);
    }
    const ids = allScriptSlideIds(includeHiddenPages);
    if (ids.length === 0) {
      setNarrationStatus({ phase: 'error', message: t('editor.noScriptsInScope') });
      return;
    }
    if (mode === 'incremental') {
      let stale = voiceStaleIds;
      try {
        const res = await getNarrationStale(requestIdentity, projectId);
        stale = res.slides.filter((slide) => slide.stale).map((slide) => slide.slideId);
        setVoiceStaleIds(stale);
      } catch {
        // 统计失败时按"有待生成页"处理，避免静默跳过用户的配音请求。
      }
      if (stale.length === 0) {
        setNarrationStatus({ phase: 'ready', message: t('editor.voiceAllFresh') });
        return;
      }
    }
    // 「全部」= 用户明确要求重新生成 → 真实调用语音合成（跳过缓存）；
    // 「增量」沿用内容哈希缓存，只为真正变化的分段买单。
    await generateNarrationFor(ids, override, mode === 'full');
  };

  // 一键成片：把讲稿、配音、动效、导出串成一条**真实串行**链。
  //
  // 不复用 oneDraft 的轮询 hook：那条 hook 绑在 oneDraftJobId 上、任务终态直接改 UI 状态，
  // 没法告诉流水线「讲稿好了，可以开始配音」。这里用一次独立的短轮询等 job 终态，
  // 换来清晰的步边界：讲稿步失败或降级就停，不会拿半成品继续配音。
  // 已经生成好的讲稿要沿用，只给空白页补稿。导出是最后一步：入队后不再等渲染结束，
  // 进度在任务中心，完成后出现在成品库。
  //
  // 点「开始」后立刻收起抽屉。讲稿与配音是队列任务，关窗、切页都不取消它们；
  // 本函数留在编辑器里把下一步接上。顶部提示条说明当前步，页面按钮保持可点。
  const waitForOneClickJob = async (jobId: string): Promise<DraftJobOutcome> => {
    const deadline = Date.now() + 300_000;
    while (Date.now() < deadline) {
      await sleep(1500);
      const job = await getJob(requestIdentity, jobId);
      if (job.state === 'JOB_STATE_SUCCEEDED') {
        // job 终态不等于逐页成功：script_draft handler 允许单页 failed / degraded
        // 而任务整体仍记 succeeded（真机 job dbec0b01：12 failed + 3 degraded + 7 success）。
        // 必须读 job detail 复核 stepCounts，否则会拿半成品继续配音，界面还报「完成」。
        const outcome = evaluateDraftJob(await getJobDetail(requestIdentity, jobId));
        if (!outcome.ok) throw new Error(t(outcome.errorKey, outcome.params));
        return outcome;
      }
      if (job.state === 'JOB_STATE_FAILED' || job.state === 'JOB_STATE_CANCELED') {
        throw new Error(job.lastError?.message || t('editor.generateFailed'));
      }
    }
    throw new Error(t('editor.oneClickTimeout'));
  };

  const runOneClick = async (retrySteps?: { script: boolean; voice: boolean; animation: boolean; export: boolean }) => {
    if (oneClickLockRef.current || !isReady || slidesState.mode !== 'real') return;
    // 补跑模式只跑上次未完成的步骤，且强制只补空讲稿（不覆盖已写好的页）。
    const steps = retrySteps ? { ...retrySteps } : { ...oneClickSteps };
    if (!(steps.script || steps.voice || steps.animation || steps.export)) return;
    oneClickLockRef.current = true;
    setOneClickError('');
    setOneClickDone(null);
    setOneClickRetrySteps(null);
    const preset = oneClickPreset;
    const filmForm = oneClickFilmForm;
    const directBeats = oneClickDirectBeats;
    const language = oneDraftLanguage;
    const sourceMode = oneDraftSource;
    const mode = oneDraftMode;
    const style = oneDraftStyle;
    const audience = oneDraftAudience;
    const length = oneDraftLength;
    const overwrite = retrySteps ? false : oneDraftOverwrite === 'overwrite_all';
    const completed = { script: !steps.script, voice: !steps.voice, animation: !steps.animation };
    const voice = voiceId;
    const rate = ratePercent;
    const model = voiceModelName;
    const includeHidden = includeHiddenPages;
    const allowExport = canExport;
    const revisionNo = Number(slidesState.revisionNo) || initRevisionNo || 0;
    const slides = slidesState.slides;
    const slideIds = slides.map((slide) => slide.slideId);
    // 配音范围必须在讲稿步结束后现查：点击时的 realScripts 还不包含这一轮新写成的讲稿。
    const scriptIdsForVoice = async (): Promise<string[]> => {
      const { scripts } = await listProjectScripts(requestIdentity, projectId);
      const have = new Set(
        scripts.filter((rev) => (rev.segments?.length ?? 0) > 0).map((rev) => rev.slideId)
      );
      const ids = slides.filter((slide) => have.has(slide.slideId)).map((slide) => slide.slideId);
      return scopeSlideIds(slides, ids, (slide) => slide.slideId, includeHidden);
    };
    let scriptCount = 0;
    let applied = 0;
    let skipped = 0;
    let reasons = '';
    let exportJobId = '';
    let exportDropped = '';
    try {
      if (steps.voice && !voice) {
        setOneClickError(t('editor.voiceModelEmpty'));
        return;
      }
      if (steps.voice && !steps.script && (await scriptIdsForVoice()).length === 0) {
        setOneClickError(t('editor.noScriptsInScope'));
        return;
      }
      if (steps.export && !allowExport) {
        setOneClickError(t('perm.needEditorExport'));
        return;
      }
      // 不配音这一轮时，导出只能用已经存在的时间轴。没有时间轴就先拦住，
      // 避免套完动效才告诉用户「成片没交出去」。
      if (steps.export && !steps.voice) {
        const status = await getRevisionNarration(requestIdentity, projectId, revisionNo);
        if (!status.ready || !status.timelineKey) {
          setOneClickError(t('editor.oneClickExportNoTimeline'));
          return;
        }
      }
      setOneClickRunning(true);
      setOneClickPhase('');
      // 与一键配音相同：任务入队后收起抽屉，页面按钮恢复可点。
      setOneClickOpen(false);
      // 讲稿列表按当前语言头过滤。先切到这一轮要用的语言，再决定哪些页可以沿用。
      if (steps.script || steps.voice) {
        persistScriptLanguage(language);
      }
      const scopedIds = scopeSlideIds(slides, slideIds, (slide) => slide.slideId, includeHidden);
      const reusePlan =
        steps.script || steps.voice
          ? planScriptReuse({
              scopedSlideIds: scopedIds,
              scriptSlideIds: await scriptIdsForVoice(),
              overwriteAll: overwrite
            })
          : planScriptReuse({ scopedSlideIds: scopedIds, scriptSlideIds: [], overwriteAll: overwrite });
      if (steps.script) {
        if (!reusePlan.skipJob) {
          setOneClickPhase('script');
          const targetSeconds = length === 'brief' ? 30 : length === 'detailed' ? 90 : 60;
          const result = await regenerateScriptDraft(requestIdentity, projectId, reusePlan.generate, mode, {
            language,
            sourceMode,
            audience,
            style,
            targetSeconds,
            overwrite
          });
          // 与单独的一键成稿共用任务号：顶部任务条、任务中心、成稿抽屉都能看到这一步。
          window.localStorage.setItem(oneDraftStorageKey, result.jobId);
          setOneDraftJobId(result.jobId);
          void refreshActiveGenJobs();
          const outcome = await waitForOneClickJob(result.jobId);
          // 空白页被跳过、同时又没有任何已有讲稿：继续配音没有稿可用。
          if (outcome.allSkipped && reusePlan.reuse.length === 0) {
            throw new Error(t('editor.oneClickDraftAllSkipped', { skipped: outcome.skipped }));
          }
          // 新写成的加上这次沿用的，才是配音真正会用到的讲稿页数。
          scriptCount = outcome.generated + reusePlan.reuse.length;
          setScriptsRefreshNonce((n) => n + 1);
        } else {
          scriptCount = reusePlan.reuse.length;
        }
        completed.script = true;
      }
      if (steps.voice) {
        setOneClickPhase('voice');
        const ids = await scriptIdsForVoice();
        if (ids.length === 0) throw new Error(t('editor.noScriptsInScope'));
        const voiceError = await generateNarrationFor(ids, { voiceId: voice, ratePercent: rate, model }, false);
        // generateNarrationFor 失败时只改 narrationStatus、不抛错。把页和原因带出来，
        // 不能再用一句「配音生成失败」把是哪一页盖掉。
        if (voiceError) throw new Error(formatNarrationPageFailure(voiceError, slides, t));
        const status = await getRevisionNarration(requestIdentity, projectId, revisionNo);
        if (!status.ready) throw new Error(t('editor.narrationFailed'));
        completed.voice = true;
      }
      if (steps.animation) {
        setOneClickPhase('animation');
        const result = await applyAnimationToAll(requestIdentity, {
          projectId,
          sourceRevisionNo: revisionNo,
          language: scriptLanguage || language
        }, preset, false, filmForm === 'reveal', filmForm);
        applied = result.applied;
        skipped = result.skipped;
        reasons = summarizeApplyAllReasons(result, t);
        completed.animation = true;
      }
      if (steps.export) {
        setOneClickPhase('export');
        // 配音刚跑完时 React state 里的 manifest 还是上一拍；导出必须现查时间轴。
        const status = await getRevisionNarration(requestIdentity, projectId, revisionNo);
        if (!status.ready || !status.timelineKey) {
          throw new Error(t('editor.oneClickExportNoTimeline'));
        }
        setExportPagePngKeys(status.pagePngKeys ?? []);
        let animation: AnimationExportSpec[] = [];
        try {
          const opts = await getAnimationExportOptions(requestIdentity, projectId, status.timelineKey);
          animation = animationSpecsOf(opts);
        } catch {
          // 规格探测失败仍导出静态版：成片任务必须进队列，不能整步吞掉。
        }
        try {
          const result = await createArtifactExport(requestIdentity, {
            projectId,
            format: 'ARTIFACT_FORMAT_MP4',
            timelineKey: status.timelineKey,
            pagePngKeys: status.pagePngKeys ?? [],
            burnSubtitles: true,
            includeNotes: true,
            animation,
            // 固化编辑器里微调好的字幕偏移（草稿按 timelineKey 存），导出后三处播放器共用。
            displayOffsetMs: readDraftOffset(status.timelineKey, projectId),
            directBeats: directBeats && animation.length > 0,
            idempotencyKey: `oneclick-export-${projectId}-${Date.now()}`
          });
          exportJobId = result.jobId;
          trackExport(result.jobId, 'mp4');
          if (result.animationDropped) {
            exportDropped = animationDroppedText(result.animationDropped, result.jobId, t);
          }
        } catch (err) {
          throw new Error(exportFailureText(err, t, lang));
        }
        void refreshActiveGenJobs();
      }
      setOneClickDone({
        script: scriptCount,
        applied,
        skipped,
        reasons,
        voiceRan: steps.voice,
        exportJobId: exportJobId || undefined,
        exportDropped: exportDropped || undefined
      });
    } catch (err) {
      setOneClickRetrySteps({
        script: steps.script && !completed.script,
        voice: steps.voice && !completed.voice,
        animation: steps.animation && !completed.animation,
        export: steps.export
      });
      setOneClickError(err instanceof Error ? err.message : String(err));
    } finally {
      oneClickLockRef.current = false;
      setOneClickRunning(false);
      setOneClickPhase('');
    }
  };

  // 讲稿栏「重新生成语音」：先落库本页未保存编辑，再生成。
  // 同样是显式"重新生成"意图 → bypassCache=true，真实调用语音合成而非命中缓存。
  const regenerateVoiceActive = async () => {
    if (!activeRealScript) return;
    scriptEditorRef.current?.flush();
    const deadline = Date.now() + 5000;
    while (scriptEditorRef.current?.isDirty() && Date.now() < deadline) {
      await sleep(200);
    }
    // 按钮文案是「重新生成语音」，作用域是当前页。只提交这一页：
    // 后端会把其余页补进时间轴并命中缓存，不会把整份讲稿再合成一遍。
    if (!activeSlideID) return;
    await generateNarrationFor([activeSlideID], {}, true);
  };

  const runExport = async (format: ExportFormat, options: ExportOptions) => {
    if (!realManifest || exporting) return;
    setExporting(true);
    setExportError('');
    setExportDropped('');
    setNarrationStatus({ phase: 'idle', message: t('editor.exportQueued') });
    const idempotencyKey = `export-${projectId}-${Date.now()}`;
    try {
      // 透传「按 slide 对齐」的页图键（缺图位置为空串）；后端据此缺图降级，而非因一页缺失整单失败。
      // HTML 成品包的底图同样来自这些页图，故与 MP4 共用同一份键。
      const needsPages =
        format === 'ARTIFACT_FORMAT_MP4' || format === 'html_bundle' || format === 'html_single';
      const pagePngKeys = needsPages ? exportPagePngKeys : [];
      // 动画规格只对 mp4 有意义；勾了但探测结果里一页都没有时会传空数组，
      // 后端归一成"不要动画"，产物与不勾完全一致（同一个快照键）。
      const animation = options.animation && format === 'ARTIFACT_FORMAT_MP4' ? animationSpecsOf(exportAnimation) : [];
      const result = await createArtifactExport(requestIdentity, {
        projectId,
        format,
        timelineKey: realManifest.timelineKey,
        pagePngKeys,
        burnSubtitles: format === 'ARTIFACT_FORMAT_MP4' ? options.burnSubtitles : undefined,
        includeNotes: options.includeNotes,
        animation,
        displayOffsetMs: readDraftOffset(realManifest.timelineKey, projectId),
        directBeats: options.directBeats && animation.length > 0,
        idempotencyKey
      });
      setNarrationStatus({ phase: 'ready', message: t('editor.exportQueuedId', { jobId: result.jobId }) });
      trackExport(result.jobId, format);
      if (result.animationDropped) {
        // 任务已入队，但动画被摘掉了。此时关掉对话框，用户看到的就是一句
        // 3 秒后消失的「已入队」，然后去任务中心等一个并不存在的动效视频。
        // 所以留在对话框里把原因和任务号一起说清，由用户自己关。
        setExportDropped(animationDroppedText(result.animationDropped, result.jobId, t));
      } else {
        setExportOpen(false);
      }
    } catch (error) {
      // 额度用尽的 429 要单独解释（等账期重置 / 导出静态版），不能把英文原文糊到界面上。
      setExportError(exportFailureText(error, t, lang));
    } finally {
      setExporting(false);
    }
  };

  const pageCount = isReady ? slidesState.slides.length : 0;
  const scriptReadyCount = isReady ? Object.keys(realScripts).length : 0;
  const narrationSlides = isReady ? slidesState.slides : [];
  const narrationFailure = narrationStatus.phase === 'error' ? parseNarrationPageFailure(narrationStatus.message) : null;
  const statusMarker = useMemo(() => {
    if (!isReady) return t('editor.status.waitingParse');
    if (narrationStatus.phase === 'error') {
      const failure = parseNarrationPageFailure(narrationStatus.message);
      if (failure) return t('editor.status.narrationPageFailed', { page: narrationPageNumber(failure, narrationSlides) });
      return t('editor.narrationFailed');
    }
    if (scriptReadyCount < pageCount) return t('editor.status.scripts', { ready: scriptReadyCount, total: pageCount });
    return narrationStatus.phase === 'ready'
      ? t('editor.status.narrationReady')
      : narrationStatus.phase === 'generating'
        ? t('editor.status.narrationGenerating')
        : t('editor.status.scriptReady');
  }, [isReady, scriptReadyCount, pageCount, narrationStatus, narrationSlides, t]);

  const topAlerts = (
    <div className="ws-alerts">
      {oneClickRunning && (
        <div className="snapshot-banner" role="status" aria-live="polite">
          <span className="snapshot-dot" aria-hidden="true" />
          <div className="snapshot-text">
            <strong>
              {oneClickPhase === 'script'
                ? t('editor.oneClickPhaseScript')
                : oneClickPhase === 'voice'
                  ? t('editor.oneClickPhaseVoice')
                  : oneClickPhase === 'animation'
                    ? t('editor.oneClickPhaseAnimation')
                    : oneClickPhase === 'export'
                      ? t('editor.oneClickPhaseExport')
                      : t('editor.oneClickQueued')}
            </strong>
            <span>{t('editor.oneClickBackground')}</span>
          </div>
          <Link to="/jobs" className="button-ghost">
            {t('editor.genViewJobs')}
          </Link>
        </div>
      )}
      {!oneClickRunning && oneClickError && (
        <div className="snapshot-banner" role="alert">
          <span className="snapshot-dot" aria-hidden="true" />
          <div className="snapshot-text">
            <strong>{t('editor.oneClick')}</strong>
            <span>{oneClickError}</span>
          </div>
          {oneClickRetrySteps && (oneClickRetrySteps.script || oneClickRetrySteps.voice || oneClickRetrySteps.animation || oneClickRetrySteps.export) && (
            <button
              type="button"
              className="button-primary"
              data-action="retry-one-click-incomplete"
              onClick={() => void runOneClick(oneClickRetrySteps)}
            >
              {t('editor.oneClickRetryIncomplete')}
            </button>
          )}
          <button type="button" className="button-ghost" onClick={() => setOneClickError('')}>
            {t('common.close')}
          </button>
        </div>
      )}
      {!oneClickRunning && !oneClickError && oneClickDone && (
        <div className="snapshot-banner" role="status">
          <span className="snapshot-dot" aria-hidden="true" />
          <div className="snapshot-text">
            <strong>
              {t('editor.oneClickDone', {
                script: oneClickDone.script,
                applied: oneClickDone.applied,
                skipped: oneClickDone.skipped
              })}
            </strong>
            {oneClickDone.exportJobId && (
              <span>{t('editor.oneClickExportQueued', { jobId: oneClickDone.exportJobId })}</span>
            )}
            {oneClickDone.exportDropped && <span>{oneClickDone.exportDropped}</span>}
            {oneClickDone.skipped > 0 && oneClickDone.reasons && (
              <span>
                {t(oneClickDone.voiceRan ? 'editor.oneClickSkippedReasonsNoSource' : 'editor.oneClickSkippedReasons', {
                  reasons: oneClickDone.reasons
                })}
              </span>
            )}
          </div>
          {oneClickDone.exportJobId ? (
            <Link to={`/jobs?job=${encodeURIComponent(oneClickDone.exportJobId)}`} className="button-ghost">
              {t('editor.genViewJobs')}
            </Link>
          ) : (
            <button type="button" className="button-ghost" onClick={() => setOneClickDone(null)}>
              {t('common.close')}
            </button>
          )}
        </div>
      )}
      {exportJobs.map((job) => (
        <div key={job.jobId} className="snapshot-banner" role="status" data-testid={`export-track-${job.state}`}>
          <span className="snapshot-dot" aria-hidden="true" />
          <div className="snapshot-text">
            <strong>{job.state === 'succeeded' ? t('projectExport.succeeded') : job.state === 'failed' ? t('projectExport.failed') : t('projectExport.running')}</strong>
            {job.state !== 'succeeded' && <span>{job.jobId}</span>}
          </div>
          {job.state === 'succeeded' && job.artifactId && (
            <>
              <button
                type="button"
                className="button-primary"
                data-action="export-inline-download"
                onClick={() => {
                  void downloadArtifactById(requestIdentity, job.artifactId!, job.format).catch((err) => {
                    setNarrationStatus({ phase: 'error', message: err instanceof Error ? err.message : t('library.downloadFailed') });
                  });
                }}
              >
                {t('artifacts.download')}
              </button>
              <button type="button" className="button-ghost" data-action="export-inline-preview" onClick={() => setExportPreview({ artifactId: job.artifactId!, format: job.format })}>
                {t('library.preview')}
              </button>
            </>
          )}
          <Link to={`/jobs?job=${encodeURIComponent(job.jobId)}`} className="button-ghost">{t('editor.genViewJobs')}</Link>
          <button type="button" className="button-ghost" onClick={() => dismissExport(job.jobId)}>{t('common.close')}</button>
        </div>
      ))}
      {activeGenJobs.length > 0 && !oneClickRunning && (
        <div className="snapshot-banner" role="status" aria-live="polite">
          <span className="snapshot-dot" aria-hidden="true" />
          <div className="snapshot-text">
            <strong>{t('editor.genInProgress', { count: activeGenJobs.length })}</strong>
            <span>{t('editor.genSnapshotNote')}</span>
          </div>
          <Link to="/jobs" className="button-ghost">
            {t('editor.genViewJobs')}
          </Link>
        </div>
      )}

      {/* A26：探测类请求（版本列表 / 项目信息 / 配音状态 / 缩略图 / 讲稿来源）失败必须可见。
          此前它们各自"保持空态"，界面与"确实没有"完全一样；此处给原因 + 一个统一重试入口。 */}
      {topProbeIds.some((id) => probeErrors[id]) && (
        <div className="load-failure load-failure-stack" role="alert">
          {topProbeIds.map((id) =>
            probeErrors[id] ? (
              <p key={id} className="form-error">
                {probeErrors[id]}
              </p>
            ) : null
          )}
          <button type="button" onClick={() => reloadProbes()}>
            {t('common.retry')}
          </button>
        </div>
      )}

      {animationStaleCount > 0 && (
        <p className="narration-note warn" role="status">
          {t('editor.animationAnchorsStaleDeck', { count: animationStaleCount })}
        </p>
      )}

      {narrationStatus.phase === 'error' && narrationStatus.message && (
        <div className="load-failure" role="alert">
          <p className="form-error">{formatNarrationPageFailure(narrationStatus.message, narrationSlides, t)}</p>
          {narrationFailure && canGenerate && (
            <button
              type="button"
              disabled={voiceBusy}
              onClick={() => void generateNarrationFor([narrationFailure.slideId], {}, true)}
            >
              {t('editor.retryThisPage')}
            </button>
          )}
        </div>
      )}

      {conflict && (
        <section className="playback-column">
          <section className="compare-panel" aria-label={t('editor.conflictAria')}>
            <header>
              <span className="eyebrow">{t('editor.conflictEyebrow')}</span>
              <h3>{conflict.slideId}</h3>
            </header>
            <div className="compare-columns">
              <div>
                <h4>{t('editor.myChanges')}</h4>
                <pre>{conflict.localText}</pre>
              </div>
              <div>
                <h4>{t('editor.serverLatest', { revision: conflict.latest.revision })}</h4>
                <pre>{conflict.latest.segments.map((segment) => segment.displayText).join('\n\n')}</pre>
              </div>
            </div>
            <div className="draft-actions">
              <button type="button" onClick={() => void retryWithLatest()}>
                {t('editor.retryMine')}
              </button>
              <button type="button" onClick={acceptLatest}>
                {t('editor.acceptServer')}
              </button>
            </div>
          </section>
        </section>
      )}
    </div>
  );

  if (editorMode === 'preview') {
    return (
      <div className="p-play-root" data-testid="project-preview-view">
        <header className="p-play-top">
          <div className="p-play-top-left">
            <span className="p-play-brand" aria-hidden="true">
              <svg viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinejoin="round">
                <path d="M4.5 7.5A2.5 2.5 0 0 1 7 5h10a2.5 2.5 0 0 1 2.5 2.5v9A2.5 2.5 0 0 1 17 19H7a2.5 2.5 0 0 1-2.5-2.5z" />
                <path d="m10 9.2 4.6 2.8L10 14.8z" fill="currentColor" stroke="none" />
              </svg>
            </span>
            <div className="p-play-crumb">
              <span>{t('editor.playPreviewLabel')}</span><i />
              <strong>{projectTitle || projectId}</strong><i />
              <span>{t('editor.pageOfLabel', { current: activeIndex >= 0 ? activeIndex + 1 : 1, total: pageCount || 0 })}</span>
            </div>
          </div>
          <div className="p-play-top-right">
            <div className="utility-group utility-inline">
              <button type="button" className="util-btn" data-action="toggle-theme" onClick={toggleTheme} title={t('shell.themeToggle')} aria-label={t('shell.themeToggle')}>
                <Icon name={theme === 'dark' ? 'moon' : 'sun'} size={15} />
              </button>
              <span className="util-divider" aria-hidden="true" />
              <button type="button" className="util-btn" data-action="toggle-lang" onClick={toggleLang} title={t('shell.languageToggle')} aria-label={t('shell.languageToggle')}>
                <span>{lang === 'zh' ? 'EN' : '中文'}</span>
              </button>
            </div>
            <button type="button" className="p-btn p-btn-ghost p-btn-sm" data-action="back-to-edit" onClick={() => setEditorMode('edit')}>
              <Icon name="arrow-left" size={14} />{t('editor.backToEdit')}
            </button>
            <button type="button" className="p-btn p-btn-ghost p-btn-sm" data-action="preview-share" onClick={() => setCollabOpen(true)}>
              {t('projectShareAction')}
            </button>
            {canExport && realManifest && (
              <button type="button" className="p-btn p-btn-primary p-btn-sm" data-action="open-export" disabled={exporting} onClick={() => { setExportError(''); setExportOpen(true); }}>
                {t('editor.exportMp4')}
              </button>
            )}
          </div>
        </header>
        {topAlerts}
        <div className="p-play-body">
          {realManifest ? (
            <Player
              layout="stage"
              manifest={realManifest}
              activeSlideId={activeSlideID || undefined}
              activeImageUrl={activeRenderURL}
              activeImageLabel={activeSlide?.title}
              onSlideChange={handleSlideSelect}
              headerSlot={(
                <div className="play-heading">
                  <div><small>{t('editor.autoNarrationHint')}</small><h2>{activeSlide?.title || projectTitle || projectId}</h2></div>
                  <span className="play-res">16:9</span>
                </div>
              )}
            />
          ) : (
            <div className="p-play-empty">
              <h2>{projectTitle || projectId}</h2>
              <p>{t('editor.noVoicePreviewHint')}</p>
              <div className="p-hero-actions">
                <button type="button" className="p-btn p-btn-ghost" onClick={() => setEditorMode('edit')}>{t('editor.backToEdit')}</button>
                <button type="button" className="p-btn p-btn-primary" disabled={!isReady} onClick={() => setOneClickOpen(true)}>{t('editor.oneClick')}</button>
              </div>
            </div>
          )}
        </div>

      {oneClickOpen && (
        <OneClickDrawer
          dialogRef={oneClickDialogRef}
          t={t}
          running={oneClickRunning}
          steps={oneClickSteps}
          mode={oneDraftMode}
          overwrite={oneDraftOverwrite}
          preset={oneClickPreset}
          filmForm={oneClickFilmForm}
          phase={oneClickPhase}
          error={oneClickError}
          done={oneClickDone}
          canRun={canEditScript}
          onClose={() => setOneClickOpen(false)}
          onStepsChange={setOneClickSteps}
          onModeChange={(mode) => patchDraftForm({ mode })}
          onOverwriteChange={(overwrite) => patchDraftForm({ overwrite })}
          onPresetChange={setOneClickPreset}
          onFilmFormChange={setOneClickFilmForm}
          directBeats={oneClickDirectBeats}
          onDirectBeatsChange={setOneClickDirectBeats}
          onRun={() => void runOneClick()}
        />
      )}

      {oneDraftOpen && (
        <OneDraftDrawer
          dialogRef={oneDraftDialogRef}
          t={t}
          form={draftForm}
          onFormChange={patchDraftForm}
          plan={oneDraftPlan}
          progress={oneDraftProgress}
          result={oneDraftResult}
          resultUnavailable={oneDraftResultUnavailable}
          reasons={oneDraftReasons}
          running={oneDraftRunning}
          busy={draftStatus.phase === 'generating' || oneClickRunning}
          canSubmit={canEditScript}
          onClose={() => setOneDraftOpen(false)}
          onSubmit={() => void submitOneDraft()}
        />
      )}

      <ProjectArtifactsDrawer
        open={projectArtifactsOpen}
        onClose={() => setProjectArtifactsOpen(false)}
        identity={requestIdentity}
        projectId={projectId}
      />
      <ProjectCollaborationPanel
        open={collabOpen}
        onClose={() => setCollabOpen(false)}
        identity={requestIdentity}
        projectId={projectId}
        canEdit={roleReady && can(role, 'project.share')}
        isOrgAdmin={role === 'ROLE_ADMIN' || role === 'ROLE_OWNER'}
        personalTenant={identity?.tenantType === 'personal'}
      />
      {exportPreview && (
        <ArtifactPreviewModal
          identity={requestIdentity}
          artifactId={exportPreview.artifactId}
          format={exportPreview.format}
          onClose={() => setExportPreview(null)}
        />
      )}
      {exportOpen && realManifest && (
        <ExportDialog
          manifest={realManifest}
          busy={exporting}
          error={exportError}
          dropped={exportDropped}
          animation={exportAnimation}
          animationLoading={exportAnimationLoading}
          onClose={() => {
            setExportOpen(false);
            setExportDropped('');
          }}
          onSubmit={(format, options) => void runExport(format, options)}
        />
      )}
      {compareOpen && (
        <ScriptCompareDialog
          data={compareData}
          loading={compareLoading}
          error={compareError}
          canApply={canEditScript}
          segmentCount={activeRealScript?.segments.length ?? 0}
          onClose={() => setCompareOpen(false)}
          onApply={applyScriptCompare}
          onRetry={() => void openScriptCompare()}
        />
      )}
      </div>
    );
  }

  return (
    <div className="ws-proto-root" data-testid="project-edit-view">
      <header className="ws-top">
        <div className="ws-top-left">
          <Link to="/projects" className="icon-btn plain ws-back" title={t('editor.backToProjectsTitle')} aria-label={t('editor.backToProjects')}>
            <Icon name="arrow-left" size={17} />
          </Link>
          <div className="ws-title-wrap">
            <div className="ws-title" title={projectTitle || projectId}>{projectTitle || projectId}</div>
            <div className="ws-sub">
              {pageCount > 0 && <><span>{t('projects.pagesUnit', { n: pageCount })}</span><i /></>}
              {revisions.length > 0 ? (
                <select
                  className="ws-version-select"
                  value={initRevisionNo ?? currentRevision}
                  onChange={(e) => {
                    const v = Number(e.currentTarget.value);
                    if (v === currentRevision) return;
                    navigate(`/projects/${projectId}/editor${v === currentRevision ? '' : `?rev=${v}`}`);
                  }}
                  title={t('versions.openTitle')}
                  aria-label={t('versions.openTitle')}
                >
                  {revisions.map((rv) => (
                    <option key={rv.revisionNo} value={rv.revisionNo} disabled={rv.isCurrent}>
                      v{rv.revisionNo} · {rv.displayName}{rv.isCurrent ? ` (${t('versions.current')})` : ''}
                    </option>
                  ))}
                </select>
              ) : (
                <span className="version-chip">rev {currentRevision || 1}</span>
              )}
            </div>
          </div>
        </div>

        <div className="ws-segment" role="tablist" aria-label={t('editor.modeSwitchLabel')}>
          <button type="button" role="tab" aria-selected="true" className="active" data-mode-switch="edit" onClick={() => setEditorMode('edit')}>
            <Icon name="edit" size={14} />{t('common.edit')}
          </button>
          <button type="button" role="tab" aria-selected="false" className="" data-mode-switch="preview" onClick={() => setEditorMode('preview')}>
            <Icon name="play" size={14} />{t('library.preview')}
          </button>
        </div>

        <div className="ws-top-right">
          <div className="utility-group utility-inline">
            <button type="button" className="util-btn" data-action="toggle-theme" onClick={toggleTheme} title={t('shell.themeToggle')} aria-label={t('shell.themeToggle')}>
              <Icon name={theme === 'dark' ? 'moon' : 'sun'} size={15} />
            </button>
            <span className="util-divider" aria-hidden="true" />
            <button type="button" className="util-btn" data-action="toggle-lang" onClick={toggleLang} title={t('shell.languageToggle')} aria-label={t('shell.languageToggle')}>
              <span>{lang === 'zh' ? 'EN' : '中文'}</span>
            </button>
          </div>
          <span className={`status-marker save-state ${unsaved ? 'unsaved' : ''} ${isReady ? '' : 'muted'}`}>
            {unsaved ? t('editor.unsaved') : statusMarker}
          </span>
          <div className="ws-tool-icons">
            <button type="button" className="icon-btn plain" onClick={() => setOneDraftOpen(true)} disabled={!isReady || draftStatus.phase === 'generating'} title={t('editor.oneDraft')} aria-label={t('editor.oneDraft')} data-action="open-one-draft">
              <Icon name="edit" size={16} />
            </button>
            <button type="button" className="icon-btn plain" onClick={() => setProjectArtifactsOpen(true)} title={t('projectArtifacts.open')} aria-label={t('projectArtifacts.open')} data-action="open-project-artifacts">
              <Icon name="file" size={16} />
            </button>
            <button type="button" className="icon-btn plain" onClick={() => setCollabOpen(true)} title={t('collab.open')} aria-label={t('collab.open')} data-action="open-project-collaboration">
              <Icon name="users" size={16} />
            </button>
          </div>
          {canExport && realManifest && (
            <button
              type="button"
              className="button-ghost ws-top-btn"
              data-action="open-export"
              disabled={exporting}
              onClick={() => { setExportError(''); setExportOpen(true); }}
            >
              {t('editor.export')}
            </button>
          )}
          <button
            type="button"
            className="p-btn p-btn-accent ws-top-btn"
            data-action="open-one-click"
            disabled={!isReady}
            onClick={() => setOneClickOpen(true)}
          >
            {oneClickRunning ? t('editor.oneClickRunning') : t('editor.oneClickShort')}
          </button>
        </div>
      </header>

      {topAlerts}

      <div className={`ws-body ws-proto-body${scriptOpen ? '' : ' script-collapsed'}`}>
        <aside className="ws-pages" aria-label={t('editor.pageList')}>
          <div className="ws-pages-head">
            <strong>{t('editor.pages')} <span>{pageCount || ''}</span></strong>
            {isReady && (
              <button
                type="button"
                className="p-btn p-btn-text"
                onClick={toggleBatchMode}
                aria-pressed={batchMode}
                title={batchMode ? t('editor.animationBatchExit') : t('editor.animationBatchMode')}
              >
                {batchMode ? t('editor.animationBatchExit') : t('editor.animationBatchMode')}
              </button>
            )}
          </div>
          {batchMode && isReady && (
            <div className="batch-panel ws-batch-panel">
              <p className="form-hint">{t('editor.animationBatchSelected', { count: batchTargets(batchSelected, activeSlideID || '').length })}</p>
              <div className="batch-actions">
                <button type="button" disabled={!activeSlideID || batchBusy} onClick={() => void runBatchApply()}>
                  {batchBusy ? t('editor.animationBatchApplying') : t('editor.animationBatchApply')}
                </button>
                <button type="button" disabled={!batchUndo || batchBusy} onClick={() => void runBatchUndo()}>
                  {batchBusy ? t('editor.animationBatchUndoing') : t('editor.animationBatchUndo')}
                </button>
              </div>
              {batchError && <p className="form-error" role="alert">{batchError}</p>}
              {batchMessage && <p className="form-hint" role="status">{batchMessage}</p>}
            </div>
          )}
          {!isReady ? (
            slidesState.mode === 'failed' ? (
              <div className="load-failure load-failure-stack" role="alert">
                <p className="form-error">{slidesState.message}</p>
                <button type="button" onClick={() => setSlidesReloadKey((key) => key + 1)}>{t('common.retry')}</button>
              </div>
            ) : (
              <p className="empty-state">{slidesState.mode === 'loading' ? t('editor.loading') : slidesState.mode === 'empty' && slidesState.message ? slidesState.message : t('editor.noSlides')}</p>
            )
          ) : (
            <div className="thumb-list">
              {renderUnavailable && <p className="form-hint ws-render-warn">{t('editor.rendererUnavailable')}</p>}
              {slidesState.slides.map((slide, index) => {
                const thumb = renderUrls[slide.slideId];
                return (
                  <button
                    key={slide.slideId}
                    type="button"
                    className={`thumb-btn${slide.slideId === activeSlideID ? ' selected' : ''}${batchMode && batchSelected.includes(slide.slideId) ? ' batch-selected' : ''}`}
                    onClick={() => onBatchRowClick(slide.slideId)}
                    aria-pressed={batchMode ? batchSelected.includes(slide.slideId) : undefined}
                  >
                    <span className="thumb-index">{String(index + 1).padStart(2, '0')}</span>
                    <span className="thumb-main">
                      <span className="thumb-visual">
                        {thumb ? (
                          <img src={thumb} alt="" loading="lazy" style={{ width: '100%', height: '100%', objectFit: 'contain' }} />
                        ) : (
                          <span className="thumb-num-fallback">{index + 1}</span>
                        )}
                      </span>
                      <span className="thumb-title">
                        {slide.title || slide.slideId}
                        {isHiddenPage(slide) && <span className="hidden-badge">{t('editor.hiddenPageBadge')}</span>}
                      </span>
                    </span>
                  </button>
                );
              })}
            </div>
          )}
        </aside>

        <section className="ws-stage" aria-label={t('editor.slidePreview')}>
          <div className="stage-top">
            <span>{t('editor.pageOfLabel', { current: activeIndex >= 0 ? activeIndex + 1 : 0, total: pageCount })}</span>
            <div className="stage-top-controls">
              {slidesState.mode === 'real' && activeSlideID && (
                <button type="button" className="ws-notes-toggle" onClick={() => setNotesOpen((v) => !v)} aria-pressed={notesOpen}>
                  {t('editor.notesEyebrow')}
                </button>
              )}
              <div className="stage-zoom">
                <button type="button" onClick={() => setStageZoom((z) => Math.max(60, z - 10))} aria-label={t('editor.zoomOut')}>−</button>
                <span>{stageZoom}%</span>
                <button type="button" onClick={() => setStageZoom((z) => Math.min(160, z + 10))} aria-label={t('editor.zoomIn')}>+</button>
              </div>
            </div>
          </div>

          <div className="ws-stage-canvas-box">
            <div className="ws-stage-scale" style={{ width: `${stageZoom}%` }}>
              {stagePreview ? (
                <div className="slide-stage-preview">
                  <StagePlayback scene={stagePreview.scene} />
                  {stageError && <p className="form-error" role="alert">{stageError}</p>}
                  <div className="slide-stage-bar">
                    <span className="form-hint nowrap-ellipsis">
                      {stagePreview.layers > 0 ? t('editor.animationPreviewLayers', { count: stagePreview.layers }) : stagePreview.focusNotices.length > 0 ? t('editor.animationPreviewGaze') : t('editor.animationPreviewStatic')}
                    </span>
                    <button type="button" className="button-ghost" onClick={clearStagePreview}>{t('editor.animationPreviewClose')}</button>
                  </div>
                </div>
              ) : realManifest ? (
<Player
              key={realManifest.timelineKey}
              manifest={realManifest}
              activeSlideId={activeSlideID || undefined}
              activeImageUrl={activeRenderURL}
              activeImageLabel={activeSlide?.title}
              embedded
              onSlideChange={handleSlideSelect}
            />
              ) : slidesState.mode === 'real' && slidesState.slides.length > 0 ? (
                <StageStaticPreview
                  imageUrl={activeRenderURL}
                  imageAlt={activeSlide?.title || activeSlideID}
                  slideCount={slidesState.slides.length}
                  activeIndex={activeIndex >= 0 ? activeIndex : 0}
                  scriptLines={activeRealScript ? activeRealScript.segments.map((s) => s.displayText || s.spokenText || '').filter(Boolean) : []}
                  onSelectIndex={(idx) => { const target = slidesState.slides[idx]; if (target) handleSlideSelect(target.slideId); }}
                  onGoVoiceTab={() => selectScriptTab('voice')}
                />
              ) : renderUnavailable ? (
                <div className="slide-preview-empty">{t('editor.rendererUnavailable')}</div>
              ) : slidesState.mode === 'failed' ? (
                <div className="slide-preview-empty">{slidesState.message}</div>
              ) : (
                <div className="slide-preview-empty">{t('editor.renderPending')}</div>
              )}
            </div>
          </div>

          {notesOpen && slidesState.mode === 'real' && activeSlideID && (
            <section className="ws-notes-pop" aria-label={t('editor.notesAria')}>
              <header>
                <span>{t('editor.notesEyebrow')}</span>
                <span>{notesSaving ? t('common.saving') : ''}</span>
              </header>
<textarea
                className="notes-textarea"
                value={slideNotesText}
                onChange={(e) => setSlideNotesText(e.currentTarget.value)}
                onBlur={() => scheduleSaveNotes(slideNotesText, activeSlideID, initRevisionNo ?? currentRevision)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.nativeEvent.isComposing) {
                    e.preventDefault();
                    scheduleSaveNotes(slideNotesText, activeSlideID, initRevisionNo ?? currentRevision);
                  }
                }}
                placeholder={t('editor.notesPlaceholder')}
                rows={3}
              />
              {notesError && <p className="form-error" role="alert">{notesError}</p>}
            </section>
          )}
        </section>

        {scriptOpen ? (
          <aside className="ws-panel" aria-label={t('editor.scriptEyebrow')}>
            <div className="panel-head">
              <div className="panel-head-top">
                <span className="panel-kicker">{t('editor.pageOfLabel', { current: activeIndex >= 0 ? activeIndex + 1 : 0, total: pageCount })}</span>
                <div className="panel-head-badges">
                  <span className={`p-badge ${realManifest && !voiceDirty ? 'green' : activeRealScript ? 'amber' : 'neutral'}`}>
                    {realManifest && !voiceDirty ? t('editor.voiceBadgeReady') : activeRealScript ? (voiceDirty ? t('editor.voiceBadgeStale') : t('editor.voiceBadgeScript')) : t('editor.voiceBadgeNone')}
                  </span>
                  <button type="button" className="icon-btn plain sm" onClick={() => setScriptOpen(false)} aria-label={t('editor.scriptCollapse')} title={t('editor.scriptCollapse')}>›</button>
                </div>
              </div>
              <h2 title={activeSlide?.title || activeSlideID}>{activeSlide?.title || activeSlideID || t('editor.scriptEyebrow')}</h2>
            </div>
            <div className="panel-tabs" role="tablist" aria-label={t('editor.scriptEyebrow')}>
              {(['script', 'voice', 'animation'] as const).map((tab) => (
                <button
                  key={tab}
                  data-script-tab={tab}
                  type="button"
                  role="tab"
                  aria-selected={activeScriptTab === tab}
                  className={`panel-tab${activeScriptTab === tab ? ' active' : ''}`}
                  disabled={tab === 'animation' && (slidesState.mode !== 'real' || !activeSlideID)}
                  onClick={() => selectScriptTab(tab)}
                >
                  <Icon name={tab === 'script' ? 'edit' : tab === 'voice' ? 'mic' : 'sparkles'} size={14} />
                  <span>{t(tab === 'script' ? 'editor.tabScript' : tab === 'voice' ? 'editor.tabVoice' : 'editor.tabAnimation')}</span>
                </button>
              ))}
            </div>
            {dictNotice && <p className="dict-notice" role="status">{dictNotice}</p>}
            {activeScriptTab === 'voice' && (
              <div className="ws-tab-scroll" role="tabpanel">
<VoiceSettingsPanel
                t={t}
                models={voiceModels}
                clones={voiceClones}
                onManageClones={() => navigate('/settings/models?tab=voice')}
                draftModel={voiceDraft.draft.model}
                draftVoice={voiceDraft.draft.voice}
                draftRate={voiceDraft.draft.ratePercent}
                genMode={voiceDraft.genMode}
                includeHiddenPages={includeHiddenPages}
                hiddenPageCount={hiddenCount(slidesState.mode === 'real' ? slidesState.slides : [])}
                hiddenScriptCount={hiddenScriptCount}
                scriptReadyCount={scriptReadyCount}
                staleCount={voiceStaleIds.length}
                staleLoading={voiceStaleLoading}
                preview={{
                  loading: voicePreviewLoading,
                  url: voicePreviewURL,
                  error: voicePreviewError,
                  model: voicePreviewModel,
                  durationMs: voicePreviewDuration
                }}
                probeErrors={probeErrors}
                saveError={voiceDraft.error}
                saving={voiceDraft.saving}
                canEdit={canEditScript}
                onClose={() => selectScriptTab('script')}
                onSelectModel={voiceDraft.selectModel}
                onVoiceChange={voiceDraft.setVoice}
                onRateChange={voiceDraft.setRate}
                onGenModeChange={voiceDraft.setGenMode}
                onToggleHiddenPages={setIncludeHiddenPages}
                onPreview={() => void playVoicePreview()}
                onRetryStale={() => void refreshVoiceStale()}
                onRetryProbes={() => reloadProbes()}
                onSubmit={() => void voiceDialogGenerate()}
              />
              </div>
            )}
            {activeScriptTab === 'animation' && slidesState.mode === 'real' && activeSlideID && (
              <div className="ws-tab-scroll" role="tabpanel">
                <Suspense fallback={<p className="empty-state" role="status">{t('common.loading')}</p>}>
<AnimationEditor
                identity={requestIdentity}
                projectId={projectId}
                slideId={activeSlideID}
                slideTitle={activeSlide?.title}
                sourceRevisionNo={slidesState.revisionNo || initRevisionNo}
                language={scriptLanguage || 'zh-CN'}
                timelineKey={realManifest?.timelineKey}
                canEdit={canEditScript}
                trackEditor={exportAnimation?.capabilities?.trackEditor === true}
                onPreview={handleStagePreview}
              />
                </Suspense>
              </div>
            )}
            <div className={`script-column-body ws-script-scroll${activeScriptTab === 'script' ? '' : ' hidden'}`}>
              {activeScriptTab === 'script' && (
                <div className="ws-script-lang-row">
                  <label className="script-language">
                    <span className="sr-only">{t('editor.scriptLanguage')}</span>
                    <select value={scriptLanguage || 'zh-CN'} onChange={(e) => persistScriptLanguage(e.currentTarget.value)} aria-label={t('editor.scriptLanguage')}>
                      <option value="zh-CN">{t('editor.languageChinese')}</option>
                      <option value="en-US">{t('editor.languageEnglish')}</option>
                    </select>
                  </label>
                </div>
              )}
              {scriptsLoadError && (
                <div className="load-failure" role="alert">
                  <p className="form-error">{scriptsLoadError}</p>
                  <button type="button" onClick={() => setScriptsRefreshNonce((nonce) => nonce + 1)}>{t('common.retry')}</button>
                </div>
              )}
              {activeRealScript ? (
<ScriptEditor
              ref={scriptEditorRef}
              script={activeRealScript}
              segmentStartUs={segmentStartUs}
              onChange={(next) => setRealScripts((current) => ({ ...current, [next.slideId]: next }))}
              commit={commitRealScript}
              onCommitError={commitError}
              onStatusChange={handleScriptStatus}
              canEdit={canEditScript}
              onEdited={handleScriptEdited}
              onRegenerateScript={canEditScript ? regenerateScriptActive : undefined}
              scriptBusy={draftStatus.phase === 'generating'}
              scriptStatusText={draftStatus.message}
              scriptError={draftStatus.phase === 'error'}
              onRegenerateVoice={canGenerate ? regenerateVoiceActive : undefined}
              voiceBusy={voiceBusy}
              voiceProgress={voiceProgress}
              voiceStatusText={voiceStatusText}
              voiceNeedsUpdate={voiceDirty}
              onRewriteText={canEditScript ? rewriteActive : undefined}
              onRewriteError={rewriteError}
              onCompareScript={() => void openScriptCompare()}
              onAddToDictionary={addToDictionary}
              pronunciationRules={pronunciationRules ?? []}
              onNeedPronunciationRules={ensurePronunciationRules}
              onEditDictionary={editDictionaryEntry}
              onRemoveDictionary={removeDictionaryEntry}
              focusTargets={focusTargets?.slideId === activeSlideID ? focusTargets.targets : null}
              focusTargetsNote={focusTargets?.slideId === activeSlideID ? focusTargets.note : undefined}
              focusTargetsStatus={
                focusTargetsError ? 'failed' : focusTargets?.slideId === activeSlideID ? 'ready' : 'loading'
              }
              focusSuggestions={focusSuggestions?.slideId === activeSlideID ? focusSuggestions.suggestions : null}
              focusSuggestionsStatus={focusSuggestions?.slideId === activeSlideID ? focusSuggestionsStatus : 'idle'}
              focusSuggestionsBand={focusSuggestions?.slideId === activeSlideID ? focusSuggestions.band : ''}
              focusSuggestionsError={focusSuggestions?.slideId === activeSlideID ? focusSuggestionsError : null}
              onNeedFocusSuggestions={canEditScript ? loadFocusSuggestions : undefined}
            />
              ) : (
                <section className="script-empty-card">
{isReady ? (
                <>
                  <p className="empty-state">
                    {canAutoCreateScriptFromNotes ? t('editor.creatingScriptFromNotes') : draftStatus.message || t('editor.draftHint')}
                  </p>
                  {!canAutoCreateScriptFromNotes && (
                    <div className="draft-options" aria-label={t('editor.scriptMode')}>
                      {scriptModeOptions.map((option) => (
                        <label key={option.value} className={draftMode === option.value ? 'selected' : ''}>
                          <input type="radio" name="draft-mode" value={option.value} checked={draftMode === option.value} onChange={() => setDraftMode(option.value)} />
                          <span>{t(option.labelKey)}</span>
                          <small>{t(option.descKey)}</small>
                        </label>
                      ))}
                    </div>
                  )}

                  {/* M3 ⑥：无备注页显式选择讲稿来源（仅当前页，随左侧页面切换；持久化后由 Worker 尊重）。 */}
                  {activeSlide && !activeSlide.hasNotes && (
                    <div className="source-selector" aria-label={t('editor.noNotesSource')}>
                      <span className="eyebrow">{t('editor.chooseSourceForPage')}</span>
                      <div className="source-row">
                        <strong className="nowrap-ellipsis" title={activeSlide.slideId}>
                          {activeSlide.title || activeSlide.slideId}
                        </strong>
                        <select
                          value={activeSource}
                          onChange={(e) => {
                            const value = e.currentTarget.value;
                            if (value === 'custom') {
                              // 自定义来源需先有文本再持久化（后端校验 customText 非空）；
                              // 此处仅本地切换为 custom 以展示输入框，输入后由下方 onChange 持久化。
                              setSlideSources((current) => ({
                                ...current,
                                [activeSlide.slideId]: { slideId: activeSlide.slideId, source: 'custom', customText: activeCustom }
                              }));
                            } else {
                              saveSlideSource(activeSlide.slideId, value);
                            }
                          }}
                        >
                          <option value="layout">{t('editor.sourceLayout')}</option>
                          <option value="title">{t('editor.sourceTitle')}</option>
                          <option value="body">{t('editor.sourceBody')}</option>
                          <option value="notes">{t('editor.sourceNotes')}</option>
                          <option value="custom">{t('editor.sourceCustom')}</option>
                        </select>
                        {activeSource === 'custom' && (
                          <input
                            className="source-custom"
                            placeholder={t('editor.customSourcePlaceholder')}
                            value={activeCustom}
                            onChange={(e) => {
                              const text = e.currentTarget.value;
                              if (text.trim() !== '') saveSlideSource(activeSlide.slideId, 'custom', text);
                              else setSlideSources((current) => ({ ...current, [activeSlide.slideId]: { slideId: activeSlide.slideId, source: 'custom', customText: '' } }));
                            }}
                          />
                        )}
                      </div>
                    </div>
                  )}
                  {!canAutoCreateScriptFromNotes && (
                    <div className="draft-actions">
                      <button type="button" disabled={draftStatus.phase === 'generating'} onClick={() => void generateAll()}>
                        {draftStatus.phase === 'generating'
                          ? t('editor.generating')
                          : draftRequested
                            ? t('editor.startGenerate')
                            : t('editor.generateMode', { mode: modeLabel(draftMode, t) })}
                      </button>
                    </div>
                  )}
                </>
              ) : (
                <p className="empty-state">{t('editor.notParsed')}</p>
              )}
                </section>
              )}
            </div>
          </aside>
        ) : (
          <button type="button" className="ws-panel-reopen" onClick={() => setScriptOpen(true)} title={t('editor.scriptExpand')} aria-label={t('editor.scriptExpand')}>
            <span>‹</span>
          </button>
        )}
      </div>

      {oneClickOpen && (
        <OneClickDrawer
          dialogRef={oneClickDialogRef}
          t={t}
          running={oneClickRunning}
          steps={oneClickSteps}
          mode={oneDraftMode}
          overwrite={oneDraftOverwrite}
          preset={oneClickPreset}
          filmForm={oneClickFilmForm}
          phase={oneClickPhase}
          error={oneClickError}
          done={oneClickDone}
          canRun={canEditScript}
          onClose={() => setOneClickOpen(false)}
          onStepsChange={setOneClickSteps}
          onModeChange={(mode) => patchDraftForm({ mode })}
          onOverwriteChange={(overwrite) => patchDraftForm({ overwrite })}
          onPresetChange={setOneClickPreset}
          onFilmFormChange={setOneClickFilmForm}
          directBeats={oneClickDirectBeats}
          onDirectBeatsChange={setOneClickDirectBeats}
          onRun={() => void runOneClick()}
        />
      )}

      {oneDraftOpen && (
        <OneDraftDrawer
          dialogRef={oneDraftDialogRef}
          t={t}
          form={draftForm}
          onFormChange={patchDraftForm}
          plan={oneDraftPlan}
          progress={oneDraftProgress}
          result={oneDraftResult}
          resultUnavailable={oneDraftResultUnavailable}
          reasons={oneDraftReasons}
          running={oneDraftRunning}
          busy={draftStatus.phase === 'generating' || oneClickRunning}
          canSubmit={canEditScript}
          onClose={() => setOneDraftOpen(false)}
          onSubmit={() => void submitOneDraft()}
        />
      )}

      <ProjectArtifactsDrawer
        open={projectArtifactsOpen}
        onClose={() => setProjectArtifactsOpen(false)}
        identity={requestIdentity}
        projectId={projectId}
      />
      <ProjectCollaborationPanel
        open={collabOpen}
        onClose={() => setCollabOpen(false)}
        identity={requestIdentity}
        projectId={projectId}
        canEdit={roleReady && can(role, 'project.share')}
        isOrgAdmin={role === 'ROLE_ADMIN' || role === 'ROLE_OWNER'}
        personalTenant={identity?.tenantType === 'personal'}
      />
      {exportPreview && (
        <ArtifactPreviewModal
          identity={requestIdentity}
          artifactId={exportPreview.artifactId}
          format={exportPreview.format}
          onClose={() => setExportPreview(null)}
        />
      )}
      {exportOpen && realManifest && (
        <ExportDialog
          manifest={realManifest}
          busy={exporting}
          error={exportError}
          dropped={exportDropped}
          animation={exportAnimation}
          animationLoading={exportAnimationLoading}
          onClose={() => {
            setExportOpen(false);
            setExportDropped('');
          }}
          onSubmit={(format, options) => void runExport(format, options)}
        />
      )}
      {compareOpen && (
        <ScriptCompareDialog
          data={compareData}
          loading={compareLoading}
          error={compareError}
          canApply={canEditScript}
          segmentCount={activeRealScript?.segments.length ?? 0}
          onClose={() => setCompareOpen(false)}
          onApply={applyScriptCompare}
          onRetry={() => void openScriptCompare()}
        />
      )}
    </div>
  );
}
