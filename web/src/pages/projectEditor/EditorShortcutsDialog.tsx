import type { RefObject } from 'react';
import { useI18n } from '../../i18n';
import './editorShortcuts.css';

type Props = {
  dialogRef: RefObject<HTMLDivElement | null>;
  onClose: () => void;
};

// 编辑器快捷键帮助：只读说明，焦点陷阱/Esc 关闭由 useDialogA11y 提供。
export function EditorShortcutsDialog({ dialogRef, onClose }: Props) {
  const { t } = useI18n();
  const rows: Array<{ keys: string[]; label: string }> = [
    { keys: ['← ↑', '→ ↓'], label: t('editor.shortcutsNav') },
    { keys: ['Ctrl/⌘ Z', 'Ctrl/⌘ ⇧ Z'], label: t('editor.shortcutsUndo') },
    { keys: ['Ctrl/⌘ Enter'], label: t('editor.shortcutsNote') },
    { keys: ['Space'], label: t('editor.shortcutsPlay') },
    { keys: ['Esc'], label: t('editor.shortcutsEsc') },
    { keys: ['?'], label: t('editor.shortcutsHelp') },
  ];
  return (
    <div className="modal-backdrop" role="presentation" onClick={onClose}>
      <div
        ref={dialogRef}
        className="modal-card editor-shortcuts-card"
        role="dialog"
        aria-modal="true"
        aria-label={t('editor.shortcutsTitle')}
        onClick={(event) => event.stopPropagation()}
      >
        <header>
          <div>
            <h2>{t('editor.shortcutsTitle')}</h2>
          </div>
          <button type="button" onClick={onClose}>{t('common.close')}</button>
        </header>
        <dl className="editor-shortcuts-list">
          {rows.map((row) => (
            <div key={row.label}>
              <dt>
                {row.keys.map((key) => <kbd key={key}>{key}</kbd>)}
              </dt>
              <dd>{row.label}</dd>
            </div>
          ))}
        </dl>
      </div>
    </div>
  );
}
