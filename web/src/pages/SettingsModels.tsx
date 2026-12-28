import { Suspense, lazy, useCallback, useEffect, useState } from 'react';
import { listGateways, listVoiceClones, type ClientIdentity } from '../api';
import { ModelGatewayManager } from '../components/ModelGatewayManager';
import { useI18n } from '../i18n';
import { Icon } from '../components/Icon';
import { navigate, useRoute } from '../router';

const SettingsVoiceClones = lazy(() => import('./SettingsVoiceClones').then((m) => ({ default: m.SettingsVoiceClones })));

type ModelHubTab = 'text' | 'tts' | 'voice';

export function SettingsModels({ identity }: { identity: ClientIdentity }) {
  const { t } = useI18n();
  const route = useRoute();
  const rawTab = route.query.get('tab');
  const tab: ModelHubTab = rawTab === 'tts' || rawTab === 'voice' ? rawTab : 'text';
  const [llmCount, setLlmCount] = useState<number | null>(null);
  const [ttsCount, setTtsCount] = useState<number | null>(null);
  const [voiceCount, setVoiceCount] = useState<number | null>(null);

  // 横向 Tab 切换用 replace：URL 可深链分享，且浏览器后退直接回到进入设置前的页面而不是逐个退 Tab。
  const setTab = (next: ModelHubTab) => navigate(`/settings/models?tab=${next}`, { replace: true });
  const onLlmCount = useCallback((n: number) => setLlmCount(n), []);
  const onTtsCount = useCallback((n: number) => setTtsCount(n), []);

  useEffect(() => {
    let cancelled = false;
    listGateways(identity)
      .then((list) => {
        if (cancelled) return;
        setLlmCount(list.filter((g) => g.kind === 'llm').length);
        setTtsCount(list.filter((g) => g.kind === 'tts' || g.kind === 'asr').length);
      })
      .catch(() => undefined);
    listVoiceClones(identity)
      .then((res) => { if (!cancelled) setVoiceCount(res.clones?.length ?? 0); })
      .catch(() => { if (!cancelled) setVoiceCount(null); });
    return () => { cancelled = true; };
  }, [identity, tab]);

  return (
    <div className="settings-panel models-panel">
      <div className="settings-panel-head">
        <h2>{t('models.hubTitle')}</h2>
        <p>{t('models.hubSubtitle')}</p>
      </div>

      <div className="model-tabs" role="tablist" aria-label={t('models.hubTitle')}>
        <button type="button" role="tab" data-model-tab="text" aria-selected={tab === 'text'} className={`model-tab${tab === 'text' ? ' active' : ''}`} onClick={() => setTab('text')}>
          <Icon name="edit" size={15} />
          <span>{t('models.tabText')}</span>
          {llmCount !== null && <span className="model-tab-count">{llmCount}</span>}
        </button>
        <button type="button" role="tab" data-model-tab="tts" aria-selected={tab === 'tts'} className={`model-tab${tab === 'tts' ? ' active' : ''}`} onClick={() => setTab('tts')}>
          <Icon name="mic" size={15} />
          <span>{t('models.tabTts')}</span>
          {ttsCount !== null && <span className="model-tab-count">{ttsCount}</span>}
        </button>
        <button type="button" role="tab" data-model-tab="voice" aria-selected={tab === 'voice'} className={`model-tab${tab === 'voice' ? ' active' : ''}`} onClick={() => setTab('voice')}>
          <Icon name="sparkles" size={15} />
          <span>{t('models.tabVoice')}</span>
          {voiceCount !== null && <span className="model-tab-count">{voiceCount}</span>}
        </button>
      </div>

      {tab === 'text' ? (
        <ModelGatewayManager identity={identity} kindFilter="llm" onCountChange={onLlmCount} />
      ) : tab === 'tts' ? (
        <ModelGatewayManager identity={identity} kindFilter="voice" onCountChange={onTtsCount} />
      ) : (
        <>
          <p className="model-tab-subhint">{t('models.tabVoiceHint')}</p>
          <Suspense fallback={<p className="empty-state">{t('common.loading')}</p>}>
            <SettingsVoiceClones identity={identity} embedded />
          </Suspense>
        </>
      )}
    </div>
  );
}
