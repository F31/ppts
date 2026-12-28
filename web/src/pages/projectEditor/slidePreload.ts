import { useCallback, useEffect, useRef } from 'react';

type ConnectionLike = { saveData?: boolean; effectiveType?: string };

const MAX_WARMED_URLS = 64;

export function shouldAutoPreload(conn?: ConnectionLike): boolean {
  if (!conn) return true;
  if (conn.saveData) return false;
  return conn.effectiveType !== 'slow-2g' && conn.effectiveType !== '2g';
}

/** 翻页预热顺序：先看下一页，再回头看上一页，再往后多看一页。 */
export function selectAdjacentSlideIds(slideIds: readonly string[], activeSlideId: string, lookahead = 2): string[] {
  const idx = slideIds.indexOf(activeSlideId);
  if (idx < 0 || slideIds.length <= 1) return [];
  const out: string[] = [];
  for (let step = 1; step <= Math.max(1, lookahead); step += 1) {
    for (const i of [idx + step, idx - step]) {
      if (i < 0 || i >= slideIds.length) continue;
      const id = slideIds[i];
      if (id !== activeSlideId && !out.includes(id)) out.push(id);
    }
  }
  return out.slice(0, 3);
}

/**
 * 舞台大图预热：预加载器与 Player 舞台使用同一组 URL，命中浏览器私有 HTTP 缓存后切页即显。
 * 预热在当前页渲染后延迟启动，避免和刚点击的当前页大图抢带宽；省流/2G 模式下只做手动悬停预热。
 */
export function useSlideImagePreload(
  slideIds: readonly string[],
  urls: Record<string, string>,
  activeSlideId: string,
  enabled: boolean
) {
  const warmedRef = useRef<Map<string, HTMLImageElement>>(new Map());
  const urlsRef = useRef(urls);
  urlsRef.current = urls;

  const warmUrl = useCallback((url: string) => {
    if (!url || typeof Image === 'undefined') return;
    const warmed = warmedRef.current;
    if (warmed.has(url)) return;
    const img = new Image();
    img.decoding = 'async';
    warmed.set(url, img);
    img.src = url;
    if (warmed.size > MAX_WARMED_URLS) {
      const oldest = warmed.keys().next().value;
      if (oldest) warmed.delete(oldest);
    }
  }, []);

  const warmSlide = useCallback((slideId: string) => {
    warmUrl(urlsRef.current[slideId] ?? '');
  }, [warmUrl]);

  useEffect(() => {
    if (!enabled || !activeSlideId) return;
    const conn = (navigator as Navigator & { connection?: ConnectionLike }).connection;
    if (!shouldAutoPreload(conn)) return;
    const timer = window.setTimeout(() => {
      for (const id of selectAdjacentSlideIds(slideIds, activeSlideId, 2)) {
        const url = urlsRef.current[id];
        if (url) warmUrl(url);
      }
    }, 160);
    return () => window.clearTimeout(timer);
  }, [slideIds, activeSlideId, enabled, warmUrl]);

  return warmSlide;
}
