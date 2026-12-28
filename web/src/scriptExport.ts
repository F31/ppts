import type { ScriptRevision, SlideSummary } from './types';

export type ScriptExportSlide = {
  index: number;
  slideId: string;
  title: string;
  text: string;
};

// 按页面顺序汇总当前版本的讲稿；缺讲稿的页保留标题并输出占位，避免导出内容与页序对不上。
export function collectScriptSlides(
  slides: readonly SlideSummary[],
  scripts: Record<string, ScriptRevision>
): ScriptExportSlide[] {
  return slides.map((slide, i) => {
    const rev = scripts[slide.slideId];
    const text = (rev?.segments ?? [])
      .map((segment) => (segment.displayText || segment.spokenText || '').trim())
      .filter(Boolean)
      .join('\n\n');
    return {
      index: i + 1,
      slideId: slide.slideId,
      title: (slide.title || slide.slideId).trim(),
      text
    };
  });
}

export function buildScriptMarkdown(projectTitle: string, slides: readonly ScriptExportSlide[]): string {
  const title = projectTitle.trim() || '未命名项目';
  const parts: string[] = [`# ${title}`, '', `共 ${slides.length} 页。`, ''];
  for (const slide of slides) {
    parts.push(`## ${slide.index}. ${slide.title}`, '');
    parts.push(slide.text || '_本页暂无讲稿_', '');
  }
  return `${parts.join('\n').trimEnd()}\n`;
}

export function buildScriptJson(projectTitle: string, slides: readonly ScriptExportSlide[], exportedAt = new Date().toISOString()): string {
  return `${JSON.stringify({
    projectTitle: projectTitle.trim() || '未命名项目',
    exportedAt,
    slides
  }, null, 2)}\n`;
}

export function scriptExportFilename(projectTitle: string, projectId: string, ext = 'md'): string {
  const base =
    (projectTitle.trim() || projectId.trim())
      .replace(/[\\/:*?"<>|\u0000-\u001f]+/g, '-')
      .replace(/\s+/g, ' ')
      .replace(/^\.+/, '')
      .slice(0, 60) || 'project';
  return `${base}-script.${ext}`;
}

export function downloadTextFile(filename: string, content: string, mime: string): void {
  const blob = new Blob([content], { type: mime });
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = filename;
  document.body.appendChild(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 0);
}
