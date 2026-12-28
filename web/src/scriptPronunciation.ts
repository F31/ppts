import type { PronunciationRule, ScriptSegment } from './types';

export type EffectivePronunciationRule = { pattern: string; replacement: string; source: 'local' | 'dictionary' };

export function buildEffectivePronunciationRules(
  rules: PronunciationRule[],
  localRules: Array<{ pattern: string; replacement: string }>,
): EffectivePronunciationRule[] {
  const out: EffectivePronunciationRule[] = [];
  const seen = new Set<string>();
  for (const rule of localRules) {
    const pattern = rule.pattern.trim();
    const replacement = rule.replacement.trim();
    if (!pattern || !replacement || seen.has(pattern)) continue;
    seen.add(pattern);
    out.push({ pattern, replacement, source: 'local' });
  }
  for (const rule of rules) {
    const pattern = rule.pattern.trim();
    const replacement = rule.replacement.trim();
    if (!rule.enabled || !pattern || !replacement || seen.has(pattern)) continue;
    seen.add(pattern);
    out.push({ pattern, replacement, source: 'dictionary' });
  }
  return out.sort((a, b) => b.pattern.length - a.pattern.length);
}

export function collectLocalPronunciationRules(segments: ScriptSegment[]): Array<{ pattern: string; replacement: string }> {
  const out: Array<{ pattern: string; replacement: string }> = [];
  const seen = new Set<string>();
  for (const segment of segments) {
    const text = segment.spokenText || segment.displayText;
    for (const rule of extractSpokenPronunciations(text)) {
      const pattern = rule.pattern.trim();
      if (!pattern || !rule.replacement.trim() || seen.has(pattern)) continue;
      seen.add(pattern);
      out.push({ pattern, replacement: rule.replacement.trim() });
    }
  }
  return out;
}

export function upsertLocalRule(current: Array<{ pattern: string; replacement: string }>, pattern: string, replacement: string): Array<{ pattern: string; replacement: string }> {
  const p = pattern.trim();
  if (!p || !replacement.trim()) return current;
  const next = current.filter((rule) => rule.pattern !== p);
  next.push({ pattern: p, replacement: replacement.trim() });
  return next;
}

function extractSpokenPronunciations(text: string): Array<{ pattern: string; replacement: string }> {
  const out: Array<{ pattern: string; replacement: string }> = [];
  let searchFrom = 0;
  while (searchFrom < text.length) {
    const markerStart = text.indexOf('〔读：', searchFrom);
    if (markerStart === -1) break;
    const markerEnd = text.indexOf('〕', markerStart + 3);
    if (markerEnd === -1) break;
    const replacement = text.slice(markerStart + 3, markerEnd).trim();
    const pattern = precedingPronunciationPattern(text.slice(0, markerStart));
    if (pattern && replacement) out.push({ pattern, replacement });
    searchFrom = markerEnd + 1;
  }
  return out;
}

function precedingPronunciationPattern(prefix: string): string {
  const trimmed = prefix.replace(/\s+$/u, '');
  const boundary = Math.max(
    trimmed.lastIndexOf('〔读：'),
    trimmed.lastIndexOf('\n'),
    trimmed.lastIndexOf('\t'),
    trimmed.lastIndexOf('，'),
    trimmed.lastIndexOf('。'),
    trimmed.lastIndexOf('；'),
    trimmed.lastIndexOf('：'),
    trimmed.lastIndexOf('、'),
    trimmed.lastIndexOf(' ')
  );
  const raw = trimmed.slice(boundary + 1).trim();
  return raw.length > 64 ? '' : raw;
}

export function annotatePronunciation(text: string, word: string, reading: string): string {
  if (!word || !reading) return text;
  const marker = `〔读：${reading}〕`;
  let out = '';
  let i = 0;
  while (i < text.length) {
    if (text.startsWith('〔读：', i)) {
      const close = text.indexOf('〕', i + 3);
      if (close === -1) {
        out += text.slice(i);
        break;
      }
      out += text.slice(i, close + 1);
      i = close + 1;
      continue;
    }
    if (text.startsWith(word, i)) {
      out += word;
      i += word.length;
      if (text.startsWith('〔读：', i)) {
        const close = text.indexOf('〕', i + 3);
        if (close !== -1) i = close + 1;
      }
      out += marker;
      continue;
    }
    out += text[i];
    i += 1;
  }
  return out;
}

// stripPronunciationMarker：移除文本中所有"word 后紧跟的 〔读：x〕"标记，保留 word 本身。
export function stripPronunciationMarker(text: string, word: string): string {
  if (!word) return text;
  let out = '';
  let i = 0;
  while (i < text.length) {
    if (text.startsWith('〔读：', i)) {
      const close = text.indexOf('〕', i + 3);
      if (close === -1) {
        out += text.slice(i);
        break;
      }
      out += text.slice(i, close + 1);
      i = close + 1;
      continue;
    }
    if (text.startsWith(word, i)) {
      out += word;
      i += word.length;
      if (text.startsWith('〔读：', i)) {
        const close = text.indexOf('〕', i + 3);
        if (close !== -1) i = close + 1;
      }
      continue;
    }
    out += text[i];
    i += 1;
  }
  return out;
}

// stripPronunciationMarkersByReading：移除文本中所有读音等于 reading 的 〔读：reading〕 标记（保留原词）。
export function stripPronunciationMarkersByReading(text: string, reading: string): string {
  if (!reading) return text;
  let out = '';
  let i = 0;
  while (i < text.length) {
    if (text.startsWith('〔读：', i)) {
      const close = text.indexOf('〕', i + 3);
      if (close === -1) {
        out += text.slice(i);
        break;
      }
      const content = text.slice(i + 3, close);
      if (content === reading) {
        i = close + 1;
        continue;
      }
      out += text.slice(i, close + 1);
      i = close + 1;
      continue;
    }
    out += text[i];
    i += 1;
  }
  return out;
}
