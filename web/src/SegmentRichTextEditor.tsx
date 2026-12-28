import { forwardRef, memo, useImperativeHandle, useLayoutEffect, useRef } from 'react';
import type { FormEvent, MouseEvent as ReactMouseEvent } from 'react';
import type { EffectivePronunciationRule } from './scriptPronunciation';
import { getEditableSelection, isEditableFocused, renderHighlightedDOM, setEditableSelection } from './segmentRichTextDom';

export type SegmentEditorHandle = {
  focus: () => void;
  getSelection: () => { start: number; end: number };
  setSelectionRange: (start: number, end: number) => void;
  value: () => string;
};

export type SegmentRichTextEditorProps = {
  segmentId: string;

  value: string;
  readOnly: boolean;
  rules: EffectivePronunciationRule[];
  tooltipPrefix: string;
  onTooltip: (tooltip: { text: string; x: number; y: number } | null) => void;
  onPronunciationHit?: (pattern: string, replacement: string, source: 'local' | 'dictionary') => void;
  onFocus: (segmentId: string) => void;
  onCaretChange: (segmentId: string, pos: number) => void;
  onChange: (segmentId: string, value: string) => void;
  onPlainEdit: (segmentId: string) => void;
  onCompositionStart: (segmentId: string) => void;
  onCompositionEnd: (segmentId: string) => void;
  onCompositionCancel: (segmentId: string) => void;
};

export const SegmentRichTextEditor = memo(forwardRef<SegmentEditorHandle, SegmentRichTextEditorProps>(function SegmentRichTextEditor({
  segmentId,
  value,
  readOnly,
  rules,
  tooltipPrefix,
  onTooltip,
  onPronunciationHit,
  onFocus,
  onCaretChange,
  onChange,
  onPlainEdit,
  onCompositionStart,
  onCompositionEnd,
  onCompositionCancel
}, ref) {
  const rootRef = useRef<HTMLDivElement | null>(null);
  const pendingCaretRef = useRef<number | null>(null);
  const lastCaretRef = useRef(0);

  useImperativeHandle(ref, () => ({
    focus: () => rootRef.current?.focus(),
    getSelection: () => getEditableSelection(rootRef.current),
    setSelectionRange: (start, end) => setEditableSelection(rootRef.current, start, end),
    value: () => rootRef.current?.textContent ?? value,
  }), [value]);

  useLayoutEffect(() => {
    renderHighlightedDOM(rootRef.current, value, rules, tooltipPrefix);
    if (!isEditableFocused(rootRef.current)) return;
    const pos = pendingCaretRef.current ?? lastCaretRef.current;
    pendingCaretRef.current = null;
    const clamped = Math.max(0, Math.min(pos, value.length));
    lastCaretRef.current = clamped;
    setEditableSelection(rootRef.current, clamped, clamped);
  }, [value, rules, tooltipPrefix]);

  const rememberCaret = () => {
    const selection = getEditableSelection(rootRef.current);
    lastCaretRef.current = selection.start;
    onCaretChange(segmentId, selection.start);
    return selection;
  };

  const applyPlainEdit = (selection: { start: number; end: number }, replacement: string) => {
    const start = Math.max(0, Math.min(selection.start, selection.end, value.length));
    const end = Math.max(0, Math.min(Math.max(selection.start, selection.end), value.length));
    const next = value.slice(0, start) + replacement + value.slice(end);
    const caret = start + replacement.length;
    pendingCaretRef.current = caret;
    lastCaretRef.current = caret;
    onCaretChange(segmentId, caret);
    onChange(segmentId, next);
  };

  const handleBeforeInput = (event: FormEvent<HTMLDivElement>) => {
    const native = event.nativeEvent as InputEvent;
    const selection = getEditableSelection(rootRef.current);
    if (native.inputType === 'deleteContentBackward') {
      event.preventDefault();
      onPlainEdit(segmentId);
      if (selection.start !== selection.end) applyPlainEdit(selection, '');
      else if (selection.start > 0) applyPlainEdit({ start: selection.start - 1, end: selection.end }, '');
      return;
    }
    if (native.inputType === 'deleteContentForward') {
      event.preventDefault();
      onPlainEdit(segmentId);
      if (selection.start !== selection.end) applyPlainEdit(selection, '');
      else if (selection.end < value.length) applyPlainEdit({ start: selection.start, end: selection.end + 1 }, '');
      return;
    }
    if (native.inputType === 'insertParagraph' || native.inputType === 'insertLineBreak') {
      event.preventDefault();
      onPlainEdit(segmentId);
      applyPlainEdit(selection, '\n');
      return;
    }
    if (native.inputType === 'insertText' && native.data !== null) {
      event.preventDefault();
      onPlainEdit(segmentId);
      applyPlainEdit(selection, native.data);
    }
  };

  const handleTooltipMove = (event: ReactMouseEvent<HTMLDivElement>) => {
    const hit = (event.target as HTMLElement).closest<HTMLElement>('.pronunciation-hit');
    if (!hit || !rootRef.current?.contains(hit)) {
      onTooltip(null);
      return;
    }
    const text = hit.dataset.reading;
    if (text) onTooltip({ text, x: event.clientX + 12, y: event.clientY + 12 });
  };

  return (
    <div
      ref={rootRef}
      className="script-rich-editor"
      contentEditable={!readOnly}
      suppressContentEditableWarning
      role="textbox"
      aria-multiline="true"
      tabIndex={readOnly ? -1 : 0}
      onFocus={() => {
        onFocus(segmentId);
        rememberCaret();
      }}
      onClick={(event) => {
        const hit = (event.target as HTMLElement).closest<HTMLElement>('.pronunciation-hit');
        if (hit) {
          const pattern = hit.dataset.pattern;
          const replacement = hit.dataset.replacement;
          const source = hit.dataset.source === 'dictionary' ? 'dictionary' as const : 'local' as const;
          if (pattern && replacement && onPronunciationHit) {
            onPronunciationHit(pattern, replacement, source);
            return;
          }
        }
        rememberCaret();
      }}
      onKeyUp={rememberCaret}
      onMouseUp={rememberCaret}
      onMouseMove={handleTooltipMove}
      onMouseLeave={() => onTooltip(null)}
      onBlur={() => onCompositionCancel(segmentId)}
      onBeforeInput={handleBeforeInput}
      onInput={(event) => {
        const selection = getEditableSelection(rootRef.current);
        pendingCaretRef.current = selection.start;
        lastCaretRef.current = selection.start;
        onCaretChange(segmentId, selection.start);
        onChange(segmentId, event.currentTarget.textContent ?? '');
      }}
      onCompositionStart={() => onCompositionStart(segmentId)}
      onCompositionEnd={(event) => {
        const selection = getEditableSelection(rootRef.current);
        pendingCaretRef.current = selection.start;
        lastCaretRef.current = selection.start;
        onCompositionEnd(segmentId);
        onChange(segmentId, event.currentTarget.textContent ?? '');
      }}
    />
  );
}
));
