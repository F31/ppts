import { useCallback, useEffect, useRef } from 'react';

type ConnectionLike = { saveData?: boolean; effectiveType?: string };
type WarmRecord = { img: HTMLImageElement; done: Promise<void> };

const MAX_WARMED_URLS = 64;
const WARM_TIMEOUT_MS = 8000;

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
 * 后台自动预热单张串行且 fetchPriority='low'：只用空闲带宽，绝不和当前舞台页大图抢带宽。
 * 悬停预热立即以普通优先级发起（用户点选意图明确）。省流/2G 模式关闭后台自动预热。
 */
export function useSlideImagePreload(
  slideIds: readonly string[],
  urls: Record<string, string>,
  activeSlideId: string,
  enabled: boolean
) {
  const recordsRef = useRef<Map<string, WarmRecord>>(new Map());
  const urlsRef = useRef(urls);
  urlsRef.current = urls;

  const warmUrl = useCallback((url: string, priority: 'low' | 'auto' = 'auto'): Promise<void> => {
    if (!url || typeof Image === 'undefined') return Promise.resolve();
    const records = recordsRef.current;
    const existing = records.get(url);
    if (existing) {
      if (priority === 'auto') existing.img.fetchPriority = 'auto';
      return existing.done;
    }
    const img = new Image();
    img.decoding = 'async';
    img.fetchPriority = priority;
    const done = new Promise<void>((resolve) => {
      let settled = false;
      const finish = () => {
        if (settled) return;
        settled = true;
        window.clearTimeout(timer);
        resolve();
      };
      const timer = window.setTimeout(finish, WARM_TIMEOUT_MS);
      img.onload = finish;
      img.onerror = finish;
    });
    records.set(url, { img, done });
    img.src = url;
    if (records.size > MAX_WARMED_URLS) {
      const oldest = records.keys().next().value;
      if (oldest && oldest !== url) records.delete(oldest);
    }
    return done;
  }, []);

  const warmSlide = useCallback((slideId: string) => {
    const url = urlsRef.current[slideId] ?? '';
    if (url) void warmUrl(url, 'auto');
  }, [warmUrl]);

  useEffect(() => {
    if (!enabled || !activeSlideId) return;
    const conn = (navigator as Navigator & { connection?: ConnectionLike }).connection;
    if (!shouldAutoPreload(conn)) return;
    let cancelled = false;
    const timer = window.setTimeout(() => {
      const targets = selectAdjacentSlideIds(slideIds, activeSlideId, 2);
      const run = async () => {
        for (const id of targets) {
          if (cancelled) break;
          const url = urlsRef.current[id];
          if (url) await warmUrl(url, 'low');
        }
      };
      void run();
    }, 160);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [slideIds, activeSlideId, enabled, warmUrl]);

  return warmSlide;
}
