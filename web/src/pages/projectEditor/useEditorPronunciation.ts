import { useCallback, useEffect, useState } from 'react';
import {
  createDictionary,
  deleteDictionary,
  listDictionaries,
  updateDictionary,
  type ClientIdentity
} from '../../api';
import type { PronunciationRule } from '../../types';
import type { Translate } from './model';

/** 讲稿编辑器内的发音词典读写与提示状态：单点负责加载、增改删与词典提示自动消隐。 */
export function useEditorPronunciation(identity: ClientIdentity, t: Translate) {
  const [pronunciationRules, setPronunciationRules] = useState<PronunciationRule[] | null>(null);
  const [dictNotice, setDictNotice] = useState<string>('');

  useEffect(() => {
    if (!dictNotice) return;
    const timer = window.setTimeout(() => setDictNotice(''), 4000);
    return () => window.clearTimeout(timer);
  }, [dictNotice]);

  // M4 ⑤：读音调整弹窗「添加到租户词典」——构造单条规则（原词→读音）并写入当前租户发音词典。
  const ensurePronunciationRules = useCallback(async () => {
    if (pronunciationRules !== null) return;
    try {
      const dictionaries = await listDictionaries(identity);
      setPronunciationRules(dictionaries.flatMap((dict) => dict.rules ?? []).filter((rule) => rule.enabled && rule.pattern && rule.replacement));
    } catch {
      setPronunciationRules([]);
    }
  }, [identity, pronunciationRules]);

  const addToDictionary = useCallback(
    async (word: string, reading: string) => {
      try {
        await createDictionary(identity, {
          name: t('editor.dictName', { word }),
          rules: [{ pattern: word, replacement: reading, enabled: true }]
        });
        setPronunciationRules((current) => [...(current ?? []), { pattern: word, replacement: reading, enabled: true }]);
        setDictNotice(t('editor.dictAdded', { word }));
      } catch (error) {
        const message = error instanceof Error ? error.message : String(error);
        setDictNotice(`${t('editor.dictAddFailed')}：${message}`);
      }
    },
    [identity, t]
  );

  // 编辑词典来源读音：定位包含该 pattern 的辞书并更新其规则。
  const editDictionaryEntry = useCallback(
    async (word: string, reading: string) => {
      try {
        const dictionaries = await listDictionaries(identity);
        const dict = dictionaries.find((d) => d.rules?.some((r) => r.pattern === word));
        if (dict) {
          const rules = dict.rules?.map((r) => (r.pattern === word ? { ...r, replacement: reading } : r)) ?? [];
          if (!rules.some((r) => r.pattern === word)) rules.push({ pattern: word, replacement: reading, enabled: true });
          await updateDictionary(identity, dict.id, { name: dict.name, rules });
        } else {
          await createDictionary(identity, {
            name: t('editor.dictName', { word }),
            rules: [{ pattern: word, replacement: reading, enabled: true }]
          });
        }
        setPronunciationRules((current) => {
          const rest = (current ?? []).filter((r) => r.pattern !== word);
          return [...rest, { pattern: word, replacement: reading, enabled: true }];
        });
        setDictNotice(t('editor.dictUpdated', { word }));
      } catch (error) {
        const message = error instanceof Error ? error.message : String(error);
        setDictNotice(`${t('editor.dictUpdateFailed')}：${message}`);
      }
    },
    [identity, t]
  );

  // 删除词典来源读音：从辞书中移除该 pattern；辞书变为空则整体删除。
  const removeDictionaryEntry = useCallback(
    async (word: string) => {
      try {
        const dictionaries = await listDictionaries(identity);
        for (const dict of dictionaries) {
          if (!dict.rules?.some((r) => r.pattern === word)) continue;
          const rules = dict.rules.filter((r) => r.pattern !== word);
          if (rules.length === 0) {
            await deleteDictionary(identity, dict.id);
          } else {
            await updateDictionary(identity, dict.id, { name: dict.name, rules });
          }
        }
        setPronunciationRules((current) => (current ?? []).filter((r) => r.pattern !== word));
        setDictNotice(t('editor.dictRemoved', { word }));
      } catch (error) {
        const message = error instanceof Error ? error.message : String(error);
        setDictNotice(`${t('editor.dictRemoveFailed')}：${message}`);
      }
    },
    [identity, t]
  );

  return {
    pronunciationRules,
    dictNotice,
    ensurePronunciationRules,
    addToDictionary,
    editDictionaryEntry,
    removeDictionaryEntry
  };
}
