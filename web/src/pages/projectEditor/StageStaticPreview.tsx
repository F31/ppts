import { useEffect, useRef, useState } from 'react';
import { Icon } from '../../components/Icon';
import { useI18n } from '../../i18n';

type Props = {
  imageUrl?: string;
  imageAlt: string;
  slideCount: number;
  activeIndex: number;
  scriptLines: string[];
  onSelectIndex: (index: number) => void;
  onGoVoiceTab: () => void;
};

const SPEEDS = [0.5, 1, 1.25, 1.5, 2];
const BASE_SLIDE_SEC = 8;

function clock(sec: number): string {
  const s = Math.max(0, Math.floor(sec));
  return `${String(Math.floor(s / 60)).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`;
}

export function StageStaticPreview({
  imageUrl,
  imageAlt,
  slideCount,
  activeIndex,
  scriptLines,
  onSelectIndex,
  onGoVoiceTab
}: Props) {
  const { t } = useI18n();
  const rootRef = useRef<HTMLDivElement>(null);
  const [playing, setPlaying] = useState(false);
  const [speed, setSpeed] = useState(1);
  const [ccOn, setCcOn] = useState(true);
  const [progressSec, setProgressSec] = useState(0);
  const progRef = useRef(0);

  const durationSec = Math.max(2, Math.round(BASE_SLIDE_SEC / speed));

  const goToSlide = (idx: number) => {
    progRef.current = 0;
    setProgressSec(0);
    onSelectIndex(idx);
  };

  useEffect(() => {
    progRef.current = 0;
    setProgressSec(0);
  }, [activeIndex]);

  useEffect(() => {
    if (!playing) return;
    const timer = window.setInterval(() => {
      if (document.hidden) return;
      const next = progRef.current + 0.1 * speed;
      if (next >= durationSec) {
        if (activeIndex < slideCount - 1) {
          progRef.current = 0;
          setProgressSec(0);
          onSelectIndex(activeIndex + 1);
        } else {
          progRef.current = durationSec;
          setProgressSec(durationSec);
          setPlaying(false);
        }
      } else {
        progRef.current = next;
        setProgressSec(next);
      }
    }, 100);
    return () => window.clearInterval(timer);
  }, [playing, speed, durationSec, activeIndex, slideCount, onSelectIndex]);

  const toggleFullscreen = () => {
    if (document.fullscreenElement) {
      void document.exitFullscreen().catch(() => undefined);
    } else {
      void rootRef.current?.requestFullscreen?.().catch(() => undefined);
    }
  };

  const captionLine = scriptLines.length > 0
    ? scriptLines[Math.min(scriptLines.length - 1, Math.floor((progressSec / durationSec) * scriptLines.length))]
    : '';
  const rangeRatio = Math.max(0, Math.min(1, progressSec / durationSec));

  return (
    <div className="ws-static-preview-wrap" ref={rootRef} data-testid="stage-static-preview">
      <div className="ws-static-slide-card">
        {imageUrl ? (
          <img className="ws-slide-img" src={imageUrl} alt={imageAlt} />
        ) : (
          <div className="slide-preview-empty">{imageAlt}</div>
        )}
        {ccOn && captionLine && (
          <div className="ws-caption-strip" data-testid="stage-caption"><span>{captionLine}</span></div>
        )}
      </div>

      <div className="p-stage-bar" role="group" aria-label={t('editor.stagePreviewBarAria')}>
        <button
          type="button"
          className="p-stage-ctrl-btn"
          disabled={activeIndex <= 0}
          onClick={() => goToSlide(Math.max(0, activeIndex - 1))}
          aria-label={t('player.prevSlide')}
          title={t('player.prevSlide')}
        >
          <Icon name="chevron-left" size={16} />
        </button>
        <button
          type="button"
          className="p-stage-play-btn"
          data-action="stage-preview-play"
          aria-pressed={playing}
          onClick={() => {
            if (!playing && progressSec >= durationSec) { progRef.current = 0; setProgressSec(0); }
            setPlaying((v) => !v);
          }}
          aria-label={playing ? t('player.pause') : t('player.play')}
          title={playing ? t('player.pause') : t('player.play')}
        >
          <Icon name={playing ? 'pause' : 'play'} size={17} />
        </button>
        <button
          type="button"
          className="p-stage-ctrl-btn"
          disabled={activeIndex >= slideCount - 1}
          onClick={() => goToSlide(Math.min(slideCount - 1, activeIndex + 1))}
          aria-label={t('player.nextSlide')}
          title={t('player.nextSlide')}
        >
          <Icon name="chevron-right" size={16} />
        </button>
        <span className="p-stage-time"><strong>{clock(progressSec)}</strong> / {clock(durationSec)}</span>
        <input
          type="range"
          className="p-stage-range"
          min={0}
          max={1000}
          value={Math.round(rangeRatio * 1000)}
          aria-label={t('player.progress')}
          onChange={(e) => {
            const r = Number(e.currentTarget.value) / 1000;
            progRef.current = r * durationSec;
            setProgressSec(progRef.current);
          }}
        />
        <span className="p-stage-page">{activeIndex + 1}/{slideCount}</span>
        <select
          className="p-stage-speed"
          value={String(speed)}
          aria-label={t('player.speed')}
          onChange={(e) => {
            setSpeed(Number(e.currentTarget.value));
            progRef.current = 0;
            setProgressSec(0);
          }}
        >
          {SPEEDS.map((s) => <option key={String(s)} value={String(s)}>{s}×</option>)}
        </select>
        <button
          type="button"
          className={`p-stage-cc${ccOn ? ' on' : ''}`}
          data-action="stage-preview-cc"
          aria-pressed={ccOn}
          title={ccOn ? t('player.subtitlesOff') : t('player.subtitlesOn')}
          onClick={() => setCcOn((v) => !v)}
        >
          CC
        </button>
        <button type="button" className="p-stage-ctrl-btn" data-action="stage-preview-fullscreen" onClick={toggleFullscreen} aria-label={t('player.fullscreen')} title={t('player.fullscreen')}>
          <Icon name="expand" size={14} />
        </button>
        <button type="button" className="p-stage-voice-link" data-action="stage-go-voice" onClick={onGoVoiceTab}>{t('editor.goVoice')}</button>
      </div>
      <p className="p-stage-hint">{t('editor.stageSilentPreviewHint')}</p>
    </div>
  );
}
