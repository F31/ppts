import { useCallback, useEffect, useRef } from 'react';
import { pollingBackoffMs } from './polling';

export interface PollingOptions {
  /** 基础轮询间隔（毫秒） */
  intervalMs: number;
  /** 是否启用轮询，默认 true。false 时不持有任何定时器。 */
  enabled?: boolean;
  /** 挂载/依赖变化时是否立即执行一次，默认 true。 */
  immediate?: boolean;
  /** 失败指数退避上限（毫秒），默认 30_000。 */
  maxBackoffMs?: number;
}

export interface PollingController {
  /** 立即停止轮询（例如任务已达终态，无需继续）。依赖变化重新满足 enabled 时会自动重启。 */
  stop: () => void;
}

/**
 * 统一轮询 hook：
 * - 页面隐藏时暂停、恢复前台补一次；
 * - 回调 Promise 拒绝时按指数退避（调用方必须把 Promise 直接返回，不能用 `() => void fn()` 吞掉）；
 * - 单飞保护（上一次未完成时不再并发发起）；
 * - effect 关闭后用局部 disposed 标记阻止旧 Promise 的 finally 往新 effect 里排定时器。
 */
export function usePolling(
  fn: () => void | Promise<void>,
  options: PollingOptions,
): PollingController {
  const { intervalMs, enabled = true, immediate = true, maxBackoffMs = 30_000 } = options;

  const fnRef = useRef(fn);
  fnRef.current = fn;

  const stoppedRef = useRef(false);
  const timerRef = useRef<number | undefined>(undefined);

  const clear = useCallback(() => {
    if (timerRef.current !== undefined) {
      window.clearTimeout(timerRef.current);
      timerRef.current = undefined;
    }
  }, []);

  const stop = useCallback(() => {
    stoppedRef.current = true;
    clear();
  }, [clear]);

  useEffect(() => {
    if (!enabled) return;
    stoppedRef.current = false;
    let disposed = false;
    let running = false;
    let failures = 0;
    let nextDelay = intervalMs;

    const runOnce = async () => {
      if (disposed || stoppedRef.current || running) return;
      running = true;
      try {
        await fnRef.current();
        if (disposed) return;
        failures = 0;
        nextDelay = intervalMs;
      } catch {
        if (disposed) return;
        failures += 1;
        nextDelay = pollingBackoffMs(intervalMs, failures, maxBackoffMs);
      } finally {
        running = false;
      }
    };

    const schedule = () => {
      if (disposed || stoppedRef.current || document.hidden) return;
      clear();
      timerRef.current = window.setTimeout(() => {
        void runOnce().finally(schedule);
      }, nextDelay);
    };

    const onVisibility = () => {
      if (disposed || stoppedRef.current) return;
      if (document.hidden) {
        clear();
      } else {
        // 若上一次请求仍在途，runOnce 的单飞保护会直接返回；补一次 schedule 保证后续定时器存在。
        void runOnce().finally(schedule);
      }
    };

    if (immediate && !document.hidden) {
      void runOnce().finally(schedule);
    } else {
      schedule();
    }

    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      disposed = true;
      clear();
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [enabled, intervalMs, immediate, maxBackoffMs, clear]);

  return { stop };
}

export { pollingBackoffMs };
