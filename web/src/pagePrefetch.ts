const chunkLoaders: Record<string, () => Promise<unknown>> = {
  editor: () => import('./pages/ProjectEditor'),
  projects: () => import('./pages/Projects'),
  jobs: () => import('./pages/Jobs')
};

const inflightOrLoaded = new Map<string, Promise<unknown>>();

// preloadRouteChunk 预取路由代码分包（重复悬停/聚焦与空闲预取共享同一个 import Promise，不重复触发加载）。
export function preloadRouteChunk(key: string): void {
  const load = chunkLoaders[key];
  if (!load || inflightOrLoaded.has(key)) return;
  const p = load().catch((err) => {
    inflightOrLoaded.delete(key); // 失败允许下次悬停重试
    throw err;
  });
  inflightOrLoaded.set(key, p);
  // 预取失败由下一次交互重试，这里挂 catch 避免未处理拒绝噪音。
  void p.catch(() => {});
}
