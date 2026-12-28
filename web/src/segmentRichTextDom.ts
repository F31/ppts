import type { EffectivePronunciationRule } from './scriptPronunciation';

export function renderHighlightedDOM(root: HTMLElement | null, text: string, rules: EffectivePronunciationRule[], tooltipPrefix: string) {
  if (!root) return;
  if (!text) {
    root.replaceChildren(document.createElement('br'));
    return;
  }
  if (rules.length === 0) {
    root.replaceChildren(document.createTextNode(text));
    return;
  }
  const fragment = document.createDocumentFragment();
  let i = 0;
  while (i < text.length) {
    const hit = rules.find((rule) => text.startsWith(rule.pattern, i));
    if (!hit) {
      fragment.append(document.createTextNode(text[i]));
      i += 1;
      continue;
    }
    const mark = document.createElement('mark');
    mark.className = `pronunciation-hit ${hit.source}`;
    mark.dataset.reading = `${tooltipPrefix}${hit.replacement}`;
    mark.dataset.pattern = hit.pattern;
    mark.dataset.replacement = hit.replacement;
    mark.dataset.source = hit.source;
    mark.textContent = hit.pattern;
    fragment.append(mark);
    i += hit.pattern.length;
  }
  root.replaceChildren(fragment);
}

export function getEditableSelection(root: HTMLElement | null): { start: number; end: number } {
  const selection = window.getSelection();
  if (!root || !selection || selection.rangeCount === 0) return { start: 0, end: 0 };
  const range = selection.getRangeAt(0);
  if (!root.contains(range.startContainer) || !root.contains(range.endContainer)) return { start: 0, end: 0 };
  const startRange = range.cloneRange();
  startRange.selectNodeContents(root);
  startRange.setEnd(range.startContainer, range.startOffset);
  const endRange = range.cloneRange();
  endRange.selectNodeContents(root);
  endRange.setEnd(range.endContainer, range.endOffset);
  return { start: startRange.toString().length, end: endRange.toString().length };
}

export function setEditableSelection(root: HTMLElement | null, start: number, end: number) {
  if (!root) return;
  const selection = window.getSelection();
  if (!selection) return;
  const range = document.createRange();
  const startPos = findTextPosition(root, start);
  const endPos = findTextPosition(root, end);
  range.setStart(startPos.node, startPos.offset);
  range.setEnd(endPos.node, endPos.offset);
  selection.removeAllRanges();
  selection.addRange(range);
}

export function isEditableFocused(root: HTMLElement | null): boolean {
  const active = document.activeElement;
  return !!root && active === root;
}

function findTextPosition(root: HTMLElement, offset: number): { node: Node; offset: number } {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  let remaining = Math.max(0, offset);
  let last: Text | null = null;
  while (walker.nextNode()) {
    const node = walker.currentNode as Text;
    last = node;
    if (remaining <= node.data.length) return { node, offset: remaining };
    remaining -= node.data.length;
  }
  if (last) return { node: last, offset: last.data.length };
  return { node: root, offset: 0 };
}
