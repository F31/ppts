import type { PlaybackManifest, Timeline } from './types';

// slideDurationsFromManifest 从 TTS 成片时间轴提取每页实测时长（秒，保留 1 位小数）。
// 坏 JSON/缺字段一律返回空对象：播放器仍可用，编辑器只是不显示实测时长。
export function slideDurationsFromManifest(manifest: PlaybackManifest | null | undefined): Record<string, number> {
  if (!manifest?.timelineJson) return {};
  try {
    const timeline = JSON.parse(manifest.timelineJson) as Partial<Timeline>;
    const out: Record<string, number> = {};
    for (const slide of timeline.slides ?? []) {
      if (!slide?.slideId) continue;
      const durationUs = Number(slide.endUs) - Number(slide.startUs);
      if (!Number.isFinite(durationUs) || durationUs <= 0) continue;
      out[slide.slideId] = Math.round(durationUs / 100_000) / 10;
    }
    return out;
  } catch {
    return {};
  }
}
