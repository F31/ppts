import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Icon } from './components/Icon';
import './protoPlayer.css';
import { useI18n } from './i18n';
import type { PlaybackManifest, PlaybackResource, Timeline } from './types';
import { formatShortClock, progress, segmentIndexAt, slideAt, spokenCharAt, splitLines, subtitleAt } from './playerClock';
import {
  clampSyncOffset,
  clearDraftOffset,
  readDraftOffset,
  syncOffsetKey,
  writeDraftOffset,
} from './syncOffset';

type PlayerProps = {
  manifest: PlaybackManifest;
  activeSlideId?: string;
  activeSlideIndex?: number;
  activeImageUrl?: string;
  activeImageLabel?: string;
  embedded?: boolean;
  pauseSignal?: number;
  onSlideChange?: (slideId: string) => void;
  /** stage：原型独立预览页布局（左大画面+控制栏，右贴边文稿栏），复用同一套播放状态。 */
  layout?: 'card' | 'stage';
  headerSlot?: ReactNode;
};

const SPEEDS = [0.5, 1, 1.25, 1.5, 2];



type AudioSegment = { startUs: number; endUs: number; url: string };

export function Player({ manifest, activeSlideId, activeSlideIndex = -1, activeImageUrl, activeImageLabel, embedded = false, pauseSignal = 0, onSlideChange, layout = 'card', headerSlot }: PlayerProps) {
  const { t } = useI18n();
  const timeline = useMemo(() => JSON.parse(manifest.timelineJson) as Timeline, [manifest.timelineJson]);
  const requestedTimelineSlide = useMemo(() => {
    if (!activeSlideId) return undefined;
    return timeline.slides.find((slide) => slide.slideId === activeSlideId) ?? (activeSlideIndex >= 0 ? timeline.slides[activeSlideIndex] : undefined);
  }, [timeline.slides, activeSlideId, activeSlideIndex]);
  const initialPositionUs = requestedTimelineSlide?.startUs ?? 0;

  // 将 manifest 中的 AUDIO 资源与 timeline 段按 (slideId#segmentId) / audioKey 关联，按时间排序。
  const audioSegments = useMemo<AudioSegment[]>(() => {
    const urlBySeg = new Map<string, string>();
    const urlByKey = new Map<string, string>();
    for (const r of manifest.resources) {
      if (r.type !== 'PLAYBACK_RESOURCE_TYPE_AUDIO') continue;
      if (r.slideId && r.segmentId) urlBySeg.set(`${r.slideId}#${r.segmentId}`, r.signedUrl);
      if (r.key) urlByKey.set(r.key, r.signedUrl);
    }
    const segs: AudioSegment[] = [];
    for (const slide of timeline.slides) {
      for (const seg of slide.segments) {
        const url = urlBySeg.get(`${slide.slideId}#${seg.segmentId}`) ?? urlByKey.get(seg.audioKey);
        if (url) segs.push({ startUs: seg.startUs, endUs: seg.endUs, url });
      }
    }
    segs.sort((a, b) => a.startUs - b.startUs);
    return segs;
  }, [timeline, manifest.resources]);

  const hasAudio = audioSegments.length > 0;

  const [playing, setPlaying] = useState(false);
  const [positionUs, setPositionUs] = useState(initialPositionUs);
  const [seekNonce, setSeekNonce] = useState(0);
  const positionUsRef = useRef(positionUs);
  positionUsRef.current = positionUs;
  const lastClockCommitRef = useRef(0);
  const [speed, setSpeed] = useState(1);
  const [buffering, setBuffering] = useState(false);
  const [fullscreen, setFullscreen] = useState(false);
  const [controlsVisible, setControlsVisible] = useState(true);
  const [subtitlesEnabled, setSubtitlesEnabled] = useState(true);
  const [transcriptOpen, setTranscriptOpen] = useState(true);
  const syncPopRef = useRef<HTMLDetailsElement | null>(null);
  // 手动同步偏移（毫秒，正=高亮延后）。
  // 成品预览（manifest 带固化 displayOffsetMs）只读固化值；编辑器实时预览用 localStorage 草稿，
  // 导出时由页面把草稿读出并固化进成品。两种场景都由 syncOffset.ts 统一解析（三处口径一致）。
  const isBakedArtifact = manifest.displayOffsetMs !== undefined;
  const syncKey = syncOffsetKey(manifest.timelineKey, manifest.projectId);
  const [draftOffsetMs, setDraftOffsetMs] = useState(() =>
    readDraftOffset(manifest.timelineKey, manifest.projectId),
  );
  const syncOffsetMs = isBakedArtifact ? clampSyncOffset(manifest.displayOffsetMs!) : draftOffsetMs;
  // cue 选择与字级高亮共用同一偏移：把"显示时间"整体平移，避免高亮与字幕各走各的时钟。
  const displayPositionUs = positionUs - syncOffsetMs * 1000;
  useEffect(() => {
    setDraftOffsetMs(readDraftOffset(manifest.timelineKey, manifest.projectId));
  }, [syncKey]);
  const adjustSync = (delta: number) => {
    if (isBakedArtifact) return; // 成品固化值不可在预览里改（改了也不影响已发出的分享包）
    setDraftOffsetMs((cur) => {
      const next = clampSyncOffset(cur + delta);
      writeDraftOffset(manifest.timelineKey, manifest.projectId, next);
      return next;
    });
  };

  const audioRef = useRef<HTMLAudioElement | null>(null);
  const cardRef = useRef<HTMLDivElement | null>(null);
  const currentIndexRef = useRef(-1);
  const seekingRef = useRef(false);
  // 上一次由父级传入的 activeSlideId；用于区分"父级换页"与"播放位置跨页"。
  const lastRequestedSlideIdRef = useRef<string | undefined>(undefined);
  const hideControlsTimerRef = useRef<number | null>(null);

  const activeSlide = slideAt(timeline, positionUs);
  // cue 选择与页/音频时钟无关，只用于字幕显示，因此吃补偿后的显示时间（与高亮同一时钟）。
  const activeSubtitle = subtitleAt(timeline, displayPositionUs);
  const pageResource = manifest.resources.find(
    (r: PlaybackResource) => r.type === 'PLAYBACK_RESOURCE_TYPE_PAGE_PNG' && r.slideId === activeSlide.slideId
  );
  const showingExternalSlide = Boolean(activeSlideId && !requestedTimelineSlide && activeImageUrl);
  // 父级传入舞台图时优先使用：保证编辑器舞台、静态回退与预热器共享同一个 URL（命中 HTTP 缓存）。
  const displayImageUrl = activeImageUrl || pageResource?.signedUrl;
  const displayImageAlt = showingExternalSlide || !pageResource ? (activeImageLabel ?? activeSlideId ?? activeSlide.slideId) : activeSlide.slideId;
  const selectedSlideHasAudio = !activeSlideId || Boolean(requestedTimelineSlide);
  const displaySubtitle = showingExternalSlide ? null : activeSubtitle;

  // B4-M6 字幕：只显示当前朗读的那一行（按 \n 切行、随朗读位置轮换），已朗读字符用高亮色。
  const spokenSubtitle = (() => {
    if (!displaySubtitle) return null;
    const at = spokenCharAt(displaySubtitle, displayPositionUs);
    const lines = splitLines(displaySubtitle);
    const found = lines.findIndex((line) => at >= line.start && at < line.end);
    const lineIdx = found >= 0 ? found : at >= displaySubtitle.text.length ? lines.length - 1 : 0;
    const line = lines[lineIdx];
    const spokenInLine = Math.max(0, Math.min(at, line.end) - line.start);
    const before = displaySubtitle.text.slice(line.start, line.start + spokenInLine);
    const after = displaySubtitle.text.slice(line.start + spokenInLine, line.end);
    return { before, after };
  })();

  // 仅在播放进度跨越到不同幻灯片时才通知父组件切页。
  // 不能把 onSlideChange 放进依赖并在每次渲染触发：父组件传入的回调每次渲染都是新引用，
  // 会把手动点缩略图切到的页立刻被覆盖回播放器当前页（有配音的项目才挂载播放器，故会有项目差异）。
  const onSlideChangeRef = useRef(onSlideChange);
  onSlideChangeRef.current = onSlideChange;
  useEffect(() => {
    onSlideChangeRef.current?.(activeSlide.slideId);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeSlide.slideId]);

  const playingRef = useRef(playing);
  playingRef.current = playing;
  const speedRef = useRef(speed);
  speedRef.current = speed;
  const lastLoadedAudioUrlRef = useRef('');
  const lastAppliedSeekNonceRef = useRef(0);

  // 显式跳转（拖进度条/跳句/外部切页）：positionUs 立即更新 + seekNonce 通知切源 effect。
  const requestSeek = useCallback((targetUs: number) => {
    if (hasAudio) seekingRef.current = true;
    positionUsRef.current = targetUs;
    setPositionUs(targetUs);
    setSeekNonce((n) => n + 1);
  }, [hasAudio]);

  useLayoutEffect(() => {
    // 只在父级"显式换了页"（activeSlideId 变化）时才回流 seek。
    // 播放/拖动进度导致的跨页由 onSlideChange 上报父级，位置是权威来源；
    // 若这里也按父级 activeSlideId 反向吸附，两者会互相拉扯形成无限更新（React #185）。
    const changedByParent = lastRequestedSlideIdRef.current !== activeSlideId;
    lastRequestedSlideIdRef.current = activeSlideId;
    if (!activeSlideId) return;
    if (!requestedTimelineSlide) {
      if (changedByParent) {
        setPlaying(false);
        currentIndexRef.current = -1;
      }
      return;
    }
    if (!changedByParent) return;
    if (requestedTimelineSlide.slideId === activeSlide.slideId) return;
    currentIndexRef.current = -1;
    requestSeek(requestedTimelineSlide.startUs);
  }, [activeSlideId, activeSlide.slideId, requestedTimelineSlide, requestSeek]);

  useEffect(() => {
    if (pauseSignal > 0) setPlaying(false);
  }, [pauseSignal]);

  // 切换 manifest（新快照）时复位播放状态，避免串音（同时 <audio key> 重建，强制下次加载）。
  useEffect(() => {
    const startPos = timeline.slides.find((slide) => slide.slideId === activeSlideId)?.startUs ?? 0;
    setPlaying(false);
    positionUsRef.current = startPos;
    setPositionUs(startPos);
    setSeekNonce((n) => n + 1);
    setBuffering(false);
    currentIndexRef.current = -1;
    lastLoadedAudioUrlRef.current = '';
    seekingRef.current = false;
  }, [manifest.timelineKey, timeline.slides]);

  const indexForPosition = useCallback((posUs: number): number => segmentIndexAt(audioSegments, posUs), [audioSegments]);

  const activeSegIdx = indexForPosition(positionUs);

  // 切源与定位 effect：只在段索引变化或显式 seekNonce 变化时执行，绝不随播放时钟每帧运行。
  useEffect(() => {
    const audio = audioRef.current;
    if (!hasAudio || !audio || activeSegIdx < 0 || activeSegIdx >= audioSegments.length) return;
    const seg = audioSegments[activeSegIdx];
    const needsReload = currentIndexRef.current !== activeSegIdx || lastLoadedAudioUrlRef.current !== seg.url;
    const isExplicitSeek = seekNonce !== lastAppliedSeekNonceRef.current;
    lastAppliedSeekNonceRef.current = seekNonce;
    if (!needsReload && !isExplicitSeek) return;

    currentIndexRef.current = activeSegIdx;
    const offsetUs = Math.max(0, positionUsRef.current - seg.startUs);
    let settled = false;
    let timer: number | undefined;
    const audioNode: HTMLAudioElement = audio;
    const onMeta = () => applyOffset();
    function applyOffset() {
      if (settled) return;
      settled = true;
      if (timer !== undefined) window.clearTimeout(timer);
      audioNode.removeEventListener('loadedmetadata', onMeta);
      audioNode.playbackRate = speedRef.current;
      try {
        audioNode.currentTime = offsetUs / 1e6;
      } catch {
        /* 元数据未就绪时忽略 */
      }
      seekingRef.current = false;
      // 切源/新跳转完成后恢复播放：整个 segment 播放期只在这里或播放按钮里调 play()。
      if (playingRef.current) void audioNode.play().catch(() => {});
    }

    if (needsReload) {
      seekingRef.current = true;
      audio.pause();
      lastLoadedAudioUrlRef.current = seg.url;
      audio.src = seg.url;
    }
    if (!needsReload && audio.readyState >= 1) {
      applyOffset();
    } else {
      audio.addEventListener('loadedmetadata', onMeta);
      timer = window.setTimeout(applyOffset, 1500);
    }
    return () => {
      settled = true;
      if (timer !== undefined) window.clearTimeout(timer);
      audioNode.removeEventListener('loadedmetadata', onMeta);
    };
  }, [activeSegIdx, seekNonce, hasAudio, audioSegments]);

  // 播放/暂停与倍速 effect：只在播放状态、倍速、段索引或显式跳转变化时执行，绝不随 10Hz 时钟帧重复 play()。
  useEffect(() => {
    const audio = audioRef.current;
    if (!hasAudio || !audio) return;
    audio.playbackRate = speed;
    if (!playing) {
      audio.pause();
      return;
    }
    // seek 偏移进行中由切源 effect 的 applyOffset 在落好 currentTime 后负责 play，避免从 0 抢播。
    if (!seekingRef.current) void audio.play().catch(() => {});
  }, [playing, speed, activeSegIdx, seekNonce, hasAudio]);

  // 主时钟：rAF 读取音频真实位置，但 React state 按 100ms 量子节流（10Hz）+ 跨段立即提交。
  // 中文字级高亮每字约 150–300ms，10Hz 采样足以逐字平滑高亮，避免 60fps 全组件重渲染。
  useEffect(() => {
    if (!playing) return;
    let raf = 0;
    lastClockCommitRef.current = 0;
    const startWall = performance.now();
    const startPosition = positionUsRef.current;
    const tick = () => {
      if (seekingRef.current) {
        raf = requestAnimationFrame(tick);
        return;
      }
      const now = performance.now();
      const audio = audioRef.current;
      const idx = currentIndexRef.current;
      let next: number;
      if (hasAudio && idx >= 0 && idx < audioSegments.length && audio) {
        const seg = audioSegments[idx];
        next = seg.startUs + Math.min(audio.currentTime * 1e6, seg.endUs - seg.startUs);
      } else if (hasAudio && idx < 0 && audioSegments.length > 0 && startPosition < audioSegments[0].startUs) {
        next = Math.min(audioSegments[0].startUs, startPosition + (now - startWall) * 1000 * speed);
      } else {
        next = Math.min(timeline.durationUs, startPosition + (now - startWall) * 1000 * speed);
      }
      if (next >= timeline.durationUs) {
        positionUsRef.current = timeline.durationUs;
        setPositionUs(timeline.durationUs);
        setPlaying(false);
        return;
      }
      const crossedSegment = indexForPosition(next) !== indexForPosition(positionUsRef.current);
      if (crossedSegment || now - lastClockCommitRef.current >= 100) {
        lastClockCommitRef.current = now;
        positionUsRef.current = next;
        setPositionUs(next);
      }
      raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(raf);
  }, [playing, hasAudio, audioSegments, timeline.durationUs, speed, indexForPosition]);

  // 段结束自动续播下一段；缓冲/播放状态用于指示
  useEffect(() => {
    const audio = audioRef.current;
    if (!audio) return;
    const onEnded = () => {
      const next = currentIndexRef.current + 1;
      if (next < audioSegments.length) {
        currentIndexRef.current = -1; // 强制切源 effect 重新加载下一段
        seekingRef.current = true;
        positionUsRef.current = audioSegments[next].startUs;
        setPositionUs(audioSegments[next].startUs);
        setSeekNonce((n) => n + 1);
        setPlaying(true);
      } else {
        setPlaying(false);
      }
    };
    const onWaiting = () => setBuffering(true);
    const onPlaying = () => setBuffering(false);
    const onCanPlay = () => setBuffering(false);
    audio.addEventListener('ended', onEnded);
    audio.addEventListener('waiting', onWaiting);
    audio.addEventListener('playing', onPlaying);
    audio.addEventListener('canplay', onCanPlay);
    return () => {
      audio.removeEventListener('ended', onEnded);
      audio.removeEventListener('waiting', onWaiting);
      audio.removeEventListener('playing', onPlaying);
      audio.removeEventListener('canplay', onCanPlay);
    };
  }, [audioSegments]);

  // 全屏状态同步
  useEffect(() => {
    const onFsChange = () => {
      const active = document.fullscreenElement === cardRef.current;
      setFullscreen(active);
      setControlsVisible(true);
    };
    document.addEventListener('fullscreenchange', onFsChange);
    return () => document.removeEventListener('fullscreenchange', onFsChange);
  }, []);

  const showFullscreenControls = () => {
    if (!fullscreen) return;
    if (hideControlsTimerRef.current !== null) window.clearTimeout(hideControlsTimerRef.current);
    setControlsVisible(true);
    hideControlsTimerRef.current = window.setTimeout(() => setControlsVisible(false), 2200);
  };

  useEffect(() => {
    if (hideControlsTimerRef.current !== null) window.clearTimeout(hideControlsTimerRef.current);
    if (!fullscreen) {
      setControlsVisible(true);
      return;
    }
    setControlsVisible(true);
    hideControlsTimerRef.current = window.setTimeout(() => setControlsVisible(false), 2200);
    return () => {
      if (hideControlsTimerRef.current !== null) window.clearTimeout(hideControlsTimerRef.current);
    };
  }, [fullscreen]);

  const seek = useCallback((value: number) => {
    if (!selectedSlideHasAudio) return;
    requestSeek(Math.round(timeline.durationUs * value));
    setPlaying(false);
  }, [selectedSlideHasAudio, timeline.durationUs, requestSeek]);

  // 翻页：跳到下一页/上一页的时间轴起点，并同步通知父级切换当前页。
  // 与 seek 不同，这里不依赖 selectedSlideHasAudio——只要时间轴里有该页就允许翻页。
  const currentSlideIndex = timeline.slides.findIndex((slide) => slide.slideId === activeSlide.slideId);
  const stepSlide = (delta: number) => {
    const next = timeline.slides[currentSlideIndex + delta];
    if (!next) return;
    currentIndexRef.current = -1;
    requestSeek(next.startUs);
    onSlideChangeRef.current?.(next.slideId);
  };
  const canPrevSlide = currentSlideIndex > 0;
  const canNextSlide = currentSlideIndex >= 0 && currentSlideIndex < timeline.slides.length - 1;

  const toggleFullscreen = () => {
    const el = cardRef.current;
    if (!el) return;
    if (document.fullscreenElement) {
      void document.exitFullscreen().catch(() => {});
    } else {
      void el.requestFullscreen?.().then(() => {
        (document.activeElement as HTMLElement | null)?.blur?.();
      }).catch(() => {});
    }
  };

  // B4-M4（A25）：空格/方向键控制播放。
  // **不抢占输入**：焦点位于 input（含进度条滑块）/ select / textarea / button / a /
  // contenteditable 时一律让位——这样方向键在文本里正常移动光标、空格正常激活聚焦的按钮，
  // 只有焦点落在普通容器（如正文）上时才由播放器接管。
  // 用 latest-ref 承载最新状态，保证监听器只挂一次（避免每帧 rAF 更新都重挂）。
  const keyHandlerRef = useRef<(event: KeyboardEvent) => void>(() => {});
  keyHandlerRef.current = (event) => {
    if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
    const active = document.activeElement as HTMLElement | null;
    const tag = active ? active.tagName.toLowerCase() : '';
    // 文本/下拉等输入控件完全让位；按钮/链接只让空格（避免误触聚焦的按钮），方向键仍归播放器。
    const isTextInput = tag === 'input' || tag === 'select' || tag === 'textarea' || Boolean(active?.isContentEditable);
    switch (event.key) {
      case ' ':
      case 'Spacebar':
        if (isTextInput || tag === 'button' || tag === 'a') return;
        event.preventDefault();
        if (selectedSlideHasAudio) setPlaying((value) => !value);
        return;
      case 'ArrowLeft':
      case 'ArrowRight':
      case 'ArrowUp':
      case 'ArrowDown': {
        if (isTextInput) return;
        // 内嵌在编辑器（ProjectEditor）时，方向键翻页由父级基于真实页面列表接管
        // （缩略图/阅览区/讲稿栏联动，全屏下依然生效），这里不能重复执行以免一次按键翻两页。
        if (embedded) return;
        // 方向键翻页（全屏/独立页一致）：左右与上下都切上一页/下一页。
        event.preventDefault();
        const delta = event.key === 'ArrowLeft' || event.key === 'ArrowUp' ? -1 : 1;
        stepSlide(delta);
        return;
      }
      default:
        return;
    }
  };

  useEffect(() => {
    const listener = (event: KeyboardEvent) => keyHandlerRef.current(event);
    window.addEventListener('keydown', listener);
    return () => window.removeEventListener('keydown', listener);
  }, []);

  const transcriptCues = useMemo(
    () => [...(timeline.subtitles ?? [])].sort((a, b) => a.startUs - b.startUs),
    [timeline.subtitles]
  );
  const activeCueIndex = (() => {
    if (activeSubtitle) {
      const exact = transcriptCues.findIndex((c) => c.startUs === activeSubtitle.startUs && c.segmentId === activeSubtitle.segmentId);
      if (exact >= 0) return exact;
    }
    let idx = -1;
    transcriptCues.forEach((c, i) => { if (displayPositionUs >= c.startUs) idx = i; });
    return idx;
  })();
  const showTranscript = !embedded && transcriptOpen && transcriptCues.length > 0;

  useEffect(() => {
    const onPointerDown = (event: PointerEvent) => {
      const pop = syncPopRef.current;
      if (pop?.open && event.target instanceof Node && !pop.contains(event.target)) pop.open = false;
    };
    const onKeyDown = (event: KeyboardEvent) => {
      const pop = syncPopRef.current;
      if (event.key === 'Escape' && pop?.open) {
        pop.open = false;
        pop.querySelector('summary')?.focus();
      }
    };
    document.addEventListener('pointerdown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('pointerdown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, []);

  // 从文稿侧栏点句跳转：不调用通用 seek 的 setPlaying(false)，保持「在播继续播、暂停仍暂停」。
  const seekTranscriptCue = useCallback((startUs: number) => {
    if (!selectedSlideHasAudio) return;
    requestSeek(Math.max(0, Math.min(timeline.durationUs, startUs)));
  }, [selectedSlideHasAudio, timeline.durationUs, requestSeek]);

  return (
    <section
      className={`player-card proto-player${embedded ? ' embedded-player' : ''}${layout === 'stage' ? ' stage-layout' : ''}${fullscreen ? ' is-fullscreen' : ''}${fullscreen && controlsVisible ? ' controls-visible' : ''}${showTranscript ? ' has-transcript' : ''}`}
      aria-label={t('player.aria')}
      ref={cardRef}
      onMouseMove={showFullscreenControls}
      onPointerMove={showFullscreenControls}
    >
      <audio ref={audioRef} key={manifest.timelineKey} preload={playing ? 'auto' : 'none'} />
      {headerSlot && <div className="proto-stage-heading">{headerSlot}</div>}
      <div className="viewport">
        {displayImageUrl ? (
          <img src={displayImageUrl} alt={displayImageAlt} fetchPriority="high" />
        ) : (
          <div className="slide-fallback">
            <span>{activeSlide.slideId}</span>
            <strong>{displaySubtitle?.text ?? t('player.waitingSubtitle')}</strong>
          </div>
        )}
        {buffering && <div className="player-buffering">{t('player.buffering')}</div>}
      </div>

      {subtitlesEnabled && timeline.subtitles.length > 0 && (
        <div className="subtitle-strip">
          {spokenSubtitle && (
            <span className="subtitle-line">
              {spokenSubtitle.before && <span className="subtitle-spoken">{spokenSubtitle.before}</span>}
              <span>{spokenSubtitle.after}</span>
            </span>
          )}
        </div>
      )}

      <div className="player-dock proto-dock" aria-label={t('player.dock')} onFocus={showFullscreenControls} onMouseEnter={showFullscreenControls}>
        <div className="proto-progress">
          <input
            className="timeline-range"
            type="range"
            min={0}
            max={1000}
            value={Math.round(progress(positionUs, timeline.durationUs) * 1000)}
            onChange={(event) => seek(Number(event.currentTarget.value) / 1000)}
            aria-label={t('player.progress')}
            disabled={!selectedSlideHasAudio}
          />
          {!embedded && timeline.slides.length > 1 && (
            <div className="proto-chapter-marks" aria-hidden="true">
              {timeline.slides.slice(1).map((slide) => (
                <i key={slide.slideId} style={{ left: `${(slide.startUs / timeline.durationUs) * 100}%` }} />
              ))}
            </div>
          )}
        </div>
        <div className="player-controls proto-controls">
          <div className="proto-transport">
            <button type="button" className="player-step proto-ctrl-btn" disabled={!canPrevSlide} title={t('player.prevSlide')} aria-label={t('player.prevSlide')} onClick={() => stepSlide(-1)}>
              <Icon name="chevron-left" size={16} />
            </button>
            <button
              type="button"
              className="player-step player-play-toggle proto-play-btn"
              disabled={!selectedSlideHasAudio}
              title={playing ? t('player.pause') : t('player.play')}
              aria-label={playing ? t('player.pause') : t('player.play')}
              aria-pressed={playing}
              onClick={() => setPlaying((value) => !value)}
            >
              <Icon name={playing ? 'pause' : 'play'} size={17} />
            </button>
            <button type="button" className="player-step proto-ctrl-btn" disabled={!canNextSlide} title={t('player.nextSlide')} aria-label={t('player.nextSlide')} onClick={() => stepSlide(1)}>
              <Icon name="chevron-right" size={16} />
            </button>
            <button type="button" className="proto-restart proto-ctrl-btn" disabled={!selectedSlideHasAudio} onClick={() => seek(0)}>
              {t('player.restart')}
            </button>
            <span className="proto-time"><strong>{formatShortClock(positionUs)}</strong> / {formatShortClock(timeline.durationUs)}</span>
          </div>

          <div className="proto-tools">
            {hasAudio && (
              <label className="player-speed proto-speed">
                <span className="sr-only">{t('player.speed')}</span>
                <select value={String(speed)} aria-label={t('player.speed')} onChange={(event) => setSpeed(Number(event.currentTarget.value))}>
                  {SPEEDS.map((s) => <option key={String(s)} value={String(s)}>{s}×</option>)}
                </select>
              </label>
            )}
            {hasAudio && (
              <details className="proto-sync-pop" ref={syncPopRef}>
                <summary>{t('player.sync')} {syncOffsetMs !== 0 ? `${syncOffsetMs > 0 ? '+' : ''}${syncOffsetMs}ms` : ''}</summary>
                <div className="proto-sync-menu" onMouseDown={(e) => e.stopPropagation()}>
                  <span className="proto-sync-title">{t('player.syncHint')}</span>
                  {isBakedArtifact ? (
                    <span className="player-sync-value">{syncOffsetMs} ms</span>
                  ) : (
                    <div className="proto-sync-controls">
                      <button type="button" onClick={() => adjustSync(-50)} aria-label="-50ms">−50ms</button>
                      <span className="player-sync-value">{syncOffsetMs > 0 ? `+${syncOffsetMs}` : syncOffsetMs}ms</span>
                      <button type="button" onClick={() => adjustSync(50)} aria-label="+50ms">+50ms</button>
                      {syncOffsetMs !== 0 && (
                        <button
                          type="button"
                          onClick={() => {
                            clearDraftOffset(manifest.timelineKey, manifest.projectId);
                            setDraftOffsetMs(0);
                          }}
                        >
                          {t('player.syncReset')}
                        </button>
                      )}
                    </div>
                  )}
                </div>
              </details>
            )}
            <button type="button" className="player-cc proto-ctrl-btn" aria-pressed={subtitlesEnabled} title={subtitlesEnabled ? t('player.subtitlesOff') : t('player.subtitlesOn')} onClick={() => setSubtitlesEnabled((value) => !value)}>
              CC
            </button>
            {!embedded && transcriptCues.length > 0 && (
              <button type="button" className={`proto-transcript-toggle proto-ctrl-btn${showTranscript ? ' on' : ''}`} aria-pressed={showTranscript} onClick={() => setTranscriptOpen((v) => !v)}>
                {t('player.transcript')}
              </button>
            )}
            <button type="button" className="player-fullscreen proto-ctrl-btn" onClick={toggleFullscreen} title={fullscreen ? t('player.exitFullscreen') : t('player.fullscreen')} aria-label={fullscreen ? t('player.exitFullscreen') : t('player.fullscreen')}>
              <Icon name="expand" size={14} />
            </button>
          </div>
        </div>
      {!embedded && (
        <SlideMap slides={timeline.slides} activeSlideId={activeSlide.slideId} durationUs={timeline.durationUs} onSeek={seek} />
      )}
      </div>

      {showTranscript && (
        <TranscriptPanel
          cues={transcriptCues}
          activeCueIndex={activeCueIndex}
          pageLabel={`${currentSlideIndex + 1} / ${timeline.slides.length}`}
          onSeekCue={seekTranscriptCue}
        />
      )}

      {!embedded && <p className="player-shortcuts">{t('player.shortcutsHint')}</p>}
      {(!hasAudio || !selectedSlideHasAudio) && <p className="player-note">{t('player.noAudio')}</p>}
    </section>
  );
}

// TranscriptPanel / SlideMap 用 memo 隔离高频时钟更新：文稿列表只在当前句索引变化时才重渲染。
const TranscriptPanel = memo(function TranscriptPanel({
  cues,
  activeCueIndex,
  pageLabel,
  onSeekCue
}: {
  cues: Timeline['subtitles'];
  activeCueIndex: number;
  pageLabel: string;
  onSeekCue: (startUs: number) => void;
}) {
  const { t } = useI18n();
  const [autoScroll, setAutoScroll] = useState(true);
  const listRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!autoScroll || activeCueIndex < 0) return;
    const list = listRef.current;
    const item = list?.querySelectorAll<HTMLElement>('.proto-transcript-item')[activeCueIndex];
    if (!list || !item) return;
    const top = list.scrollTop + (item.getBoundingClientRect().top - list.getBoundingClientRect().top) - list.clientHeight / 2 + item.clientHeight / 2;
    list.scrollTo({ top: Math.max(0, top), behavior: 'smooth' });
  }, [autoScroll, activeCueIndex]);

  return (
    <aside className="proto-transcript" aria-label={t('player.transcriptTitle')}>
      <div className="proto-transcript-head">
        <h3>{t('player.transcriptTitle')}</h3>
        <label className="proto-auto-scroll">
          <span>{t('player.autoScroll')}</span>
          <input type="checkbox" checked={autoScroll} onChange={(e) => setAutoScroll(e.target.checked)} />
        </label>
      </div>
      <div
        className="proto-transcript-list"
        ref={listRef}
        onKeyDown={(event) => {
          if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
          const items = Array.from(event.currentTarget.querySelectorAll<HTMLElement>('.proto-transcript-item'));
          const idx = items.indexOf(document.activeElement as HTMLElement);
          if (idx < 0) return;
          event.preventDefault();
          event.stopPropagation();
          const next = Math.max(0, Math.min(items.length - 1, idx + (event.key === 'ArrowDown' ? 1 : -1)));
          items[next]?.focus();
        }}
      >
        {cues.map((cue, i) => (
          <button
            key={`${cue.segmentId}-${cue.startUs}`}
            type="button"
            className={`proto-transcript-item${i === activeCueIndex ? ' active' : ''}`}
            aria-current={i === activeCueIndex ? 'true' : undefined}
            onClick={() => onSeekCue(cue.startUs)}
          >
            <span className="t-time">{formatShortClock(cue.startUs)}</span>
            <span className="t-text">{cue.text}</span>
          </button>
        ))}
      </div>
      <div className="proto-transcript-foot">
        <span>{pageLabel}</span>
      </div>
    </aside>
  );
});

const SlideMap = memo(function SlideMap({
  slides,
  activeSlideId,
  durationUs,
  onSeek
}: {
  slides: Timeline['slides'];
  activeSlideId: string;
  durationUs: number;
  onSeek: (fraction: number) => void;
}) {
  return (
    <div className="slide-map">
      {slides.map((slide, slideIdx) => (
        <button
          key={slide.slideId}
          type="button"
          className={slide.slideId === activeSlideId ? 'active' : ''}
          style={{ width: `${Math.max(8, progress(slide.endUs - slide.startUs, durationUs) * 100)}%` }}
          onClick={() => onSeek(progress(slide.startUs, durationUs))}
        >
          {slideIdx + 1}
        </button>
      ))}
    </div>
  );
});
