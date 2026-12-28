import { useCallback, useEffect, useState } from 'react';
import { createDictionary, deleteDictionary, listDictionaries, updateDictionary, type ClientIdentity } from '../api';
import { useI18n } from '../i18n';
import { useConfirmDialog } from '../components/ConfirmDialog';
import { Icon } from '../components/Icon';
import type { PronunciationDictionary, PronunciationRule } from '../types';

type EditorState = {
  id: string;
  name: string;
  rules: PronunciationRule[];
};

const emptyRule: PronunciationRule = { pattern: '', replacement: '', enabled: true };

export function SettingsDictionary({ identity }: { identity: ClientIdentity }) {
  const { t } = useI18n();
  const confirmDialog = useConfirmDialog();
  const { ask: confirmAsk, dialog: confirmDialogEl } = confirmDialog;
  const [dictionaries, setDictionaries] = useState<PronunciationDictionary[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [editor, setEditor] = useState<EditorState | null>(null);
  const [query, setQuery] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      setDictionaries(await listDictionaries(identity));
    } catch (err) {
      setError(err instanceof Error ? err.message : t('dict.loadFailed'));
    } finally {
      setLoading(false);
    }
  }, [identity, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const startNew = () => {
    setError('');
    setEditor({ id: '', name: '', rules: [{ ...emptyRule }] });
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  const startEdit = (dict: PronunciationDictionary) => {
    setError('');
    setEditor({ id: dict.id, name: dict.name, rules: dict.rules.length ? dict.rules.map((r) => ({ ...r })) : [{ ...emptyRule }] });
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  const save = async () => {
    if (!editor) return;
    const name = editor.name.trim();
    const rules = editor.rules.filter((rule) => rule.pattern.trim() && rule.replacement.trim());
    if (!name || rules.length === 0) {
      setError(t('dict.invalid'));
      return;
    }
    setError('');
    try {
      if (editor.id) {
        await updateDictionary(identity, editor.id, { name, rules });
        setNotice(t('dict.updated'));
      } else {
        await createDictionary(identity, { name, rules });
        setNotice(t('dict.created'));
      }
      setEditor(null);
      void load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('dict.saveFailed'));
    }
  };

  const onDelete = async (dict: PronunciationDictionary) => {
    const ok = await confirmAsk({ kind: 'confirm', titleKey: 'dict.deleteTitle', messageKey: 'dict.deleteConfirm', messageValues: { name: dict.name }, confirmKey: 'common.delete', danger: true });
    if (!ok) return;
    setError('');
    try {
      await deleteDictionary(identity, dict.id);
      setNotice(t('dict.deleted'));
      void load();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('dict.deleteFailed'));
    }
  };

  const setRule = (index: number, patch: Partial<PronunciationRule>) => {
    setEditor((current) =>
      current
        ? { ...current, rules: current.rules.map((rule, i) => (i === index ? { ...rule, ...patch } : rule)) }
        : current
    );
  };

  const q = query.trim().toLowerCase();
  const filtered = dictionaries.filter((dict) =>
    !q || dict.name.toLowerCase().includes(q) || dict.rules.some((r) => r.pattern.toLowerCase().includes(q) || r.replacement.toLowerCase().includes(q))
  );
  const totalRules = dictionaries.reduce((sum, dict) => sum + dict.rules.length, 0);

  return (
    <div className="page-stack dict-page">
      <section className="page-header-row">
        <div>
          <span className="eyebrow">{t('dict.eyebrow')}</span>
          <h1>{t('dict.title')}</h1>
          <small className="page-sub">{t('dict.subtitle')}</small>
        </div>
        <div className="page-actions">
          <button type="button" className="button-primary" onClick={startNew}>
            {t('dict.new')}
          </button>
          <button type="button" className="button-ghost" onClick={() => void load()}>
            {t('common.refresh')}
          </button>
        </div>
      </section>

      {error && <p className="form-error" role="alert">{error}</p>}
      {notice && <p className="floating-notice" role="status">{notice}</p>}

      {editor && (
        <section className="panel editor-form dict-editor-panel">
          <header className="table-head">
            <div className="panel-title-with-icon">
              <button type="button" className="icon-btn plain" onClick={() => setEditor(null)} aria-label={t('common.cancel')}><Icon name="arrow-left" size={17} /></button>
              <div>
                <h2>{editor.id ? t('dict.editorEdit') : t('dict.editorNew')}</h2>
                <small className="cell-sub">{t('dict.rulesCountSummary', { n: editor.rules.length })}</small>
              </div>
            </div>
          </header>
          <div className="form-stack">
            <label className="field-label dict-name-field">
              {t('dict.nameLabel')}
              <input
                value={editor.name}
                placeholder={t('dict.namePlaceholder')}
                onChange={(e) => setEditor((c) => (c ? { ...c, name: e.target.value } : c))}
              />
            </label>
            <div className="dict-rule-head" aria-hidden="true">
              <span>{t('dict.patternPlaceholder')}</span>
              <span>{t('dict.replacementPlaceholder')}</span>
              <span>{t('common.enable')}</span>
              <span />
            </div>
            {editor.rules.map((rule, index) => (
              <div key={index} className="dict-rule-row dict-rule-card-row">
                <input value={rule.pattern} placeholder={t('dict.patternPlaceholder')} onChange={(e) => setRule(index, { pattern: e.target.value })} />
                <input value={rule.replacement} placeholder={t('dict.replacementPlaceholder')} onChange={(e) => setRule(index, { replacement: e.target.value })} />
                <label className="check-inline">
                  <input type="checkbox" checked={rule.enabled} onChange={(e) => setRule(index, { enabled: e.currentTarget.checked })} />
                  <span className="dict-check-text">{t('common.enable')}</span>
                </label>
                <button type="button" className="danger" onClick={() => setEditor((c) => (c ? { ...c, rules: c.rules.filter((_, i) => i !== index) } : c))}>
                  {t('dict.deleteRow')}
                </button>
              </div>
            ))}
            <div className="row-actions dict-editor-actions">
              <button type="button" className="button-ghost" onClick={() => setEditor((c) => (c ? { ...c, rules: [...c.rules, { ...emptyRule }] } : c))}>
                <Icon name="plus" size={14} />{t('dict.addRule')}
              </button>
              <div className="row-actions">
                <button type="button" className="button-ghost" onClick={() => setEditor(null)}>
                  {t('common.cancel')}
                </button>
                <button type="button" className="button-primary" onClick={() => void save()}>
                  {t('common.save')}
                </button>
              </div>
            </div>
          </div>
        </section>
      )}

      <section className="panel dict-list-panel">
        <header className="table-head member-list-toolbar">
          <div className="panel-title-with-count">
            <h2>{t('dict.listTitle')}</h2>
            <span className="count-pill">{dictionaries.length}</span>
            <span className="cell-sub dict-total-rules">{totalRules}</span>
          </div>
          <label className="mg-search dict-search">
            <Icon name="search" size={15} />
            <input value={query} placeholder={t('dict.searchPlaceholder')} aria-label={t('dict.searchPlaceholder')} onChange={(e) => setQuery(e.target.value)} />
          </label>
        </header>
        {loading ? (
          <p className="empty-state">{t('common.loading')}</p>
        ) : dictionaries.length === 0 ? (
          <p className="empty-state">{t('dict.empty')}</p>
        ) : filtered.length === 0 ? (
          <div className="mg-empty">
            <p>{t('dict.noResults')}</p>
            <button type="button" className="button-ghost" onClick={() => setQuery('')}>{t('members.clearSearch')}</button>
          </div>
        ) : (
          <div className="table-scroll">
            <table className="data-table">
              <thead>
                <tr>
                  <th>{t('dict.colName')}</th>
                  <th>{t('dict.colRules')}</th>
                  <th>{t('dict.colEnabled')}</th>
                  <th className="col-actions">{t('dict.colActions')}</th>
                </tr>
              </thead>
              <tbody>
                {filtered.map((dict) => {
                  const enabled = dict.rules.filter((rule) => rule.enabled).length;
                  return (
                    <tr key={dict.id}>
                      <td>
                        <strong>{dict.name || t('dict.unnamed')}</strong>
                        <div className="dict-preview-tags">
                          {dict.rules.slice(0, 2).map((rule, idx) => (
                            <span key={idx} className="dict-mini-tag">{rule.pattern} → {rule.replacement}</span>
                          ))}
                          {dict.rules.length > 2 && <span className="cell-sub">+{dict.rules.length - 2}</span>}
                        </div>
                      </td>
                      <td>{dict.rules.length}</td>
                      <td><span className="badge green no-dot">{enabled}</span></td>
                      <td className="col-actions">
                        <div className="row-actions">
                          <button type="button" onClick={() => startEdit(dict)}>
                            {t('common.edit')}
                          </button>
                          <button type="button" className="danger" onClick={() => void onDelete(dict)}>
                            {t('common.delete')}
                          </button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>
      {confirmDialogEl}
    </div>
  );
}
