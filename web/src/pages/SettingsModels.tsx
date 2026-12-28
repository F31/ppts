import { Suspense, lazy } from 'react';
import type { ClientIdentity } from '../api';
import { ModelGatewayManager } from '../components/ModelGatewayManager';
import { useI18n } from '../i18n';
import { Icon } from '../components/Icon';
import { navigate, useRoute } from '../router';
import './settingsModels.css';

const SettingsVoiceClones = lazy(() => import('./SettingsVoiceClones').then((m) => ({ default: m.SettingsVoiceClones })));

type ModelHubTab = 'text' | 'tts' | 'voice';

export function SettingsModels({ identity }: { identity: ClientIdentity }) {
  const { t } = useI18n();
  const route = useRoute();
  const rawTab = route.query.get('tab');
  const tab: ModelHubTab = rawTab === 'tts' || rawTab === 'voice' ? rawTab : 'text';
  // 横向 Tab 切换用 replace：URL 可深链分享，且浏览器后退直接回到进入设置前的页面而不是逐个退 Tab。
  const setTab = (next: ModelHubTab) => navigate(`/settings/models?tab=${next}`, { replace: true });
  return (
    <div className="page-stack settings-models-page">
      <section className="page-header-row">
        <div>
          <span className="eyebrow">{t('models.eyebrow')}</span>
          <h1>{t('models.title')}</h1>
          <small className="page-sub">{t('models.subtitle')}</small>
        </div>
      </section>

      <div className="model-hub-tabs" role="tablist" aria-label={t('models.title')}>
        <button type="button" role="tab" data-model-tab="text" aria-selected={tab === 'text'} className={tab === 'text' ? 'active' : ''} onClick={() => setTab('text')}>
          <Icon name="edit" size={16} />
          <span>{t('models.tabText')}</span>
        </button>
        <button type="button" role="tab" data-model-tab="tts" aria-selected={tab === 'tts'} className={tab === 'tts' ? 'active' : ''} onClick={() => setTab('tts')}>
          <Icon name="mic" size={16} />
          <span>{t('models.tabTts')}</span>
        </button>
        <button type="button" role="tab" data-model-tab="voice" aria-selected={tab === 'voice'} className={tab === 'voice' ? 'active' : ''} onClick={() => setTab('voice')}>
          <Icon name="sparkles" size={16} />
          <span>{t('models.tabVoice')}</span>
        </button>
      </div>
      <p className="model-hub-hint">
        {tab === 'text' ? t('models.tabTextHint') : tab === 'tts' ? t('models.tabTtsHint') : t('models.tabVoiceHint')}
      </p>

      {tab === 'text' ? (
        <ModelGatewayManager identity={identity} kindFilter="llm" />
      ) : tab === 'tts' ? (
        <ModelGatewayManager identity={identity} kindFilter="voice" />
      ) : (
        <Suspense fallback={<p className="empty-state">{t('common.loading')}</p>}>
          <SettingsVoiceClones identity={identity} embedded />
        </Suspense>
      )}
    </div>
  );
}
