import { useState } from 'react';
import type { ClientIdentity } from '../api';
import { ModelGatewayManager } from '../components/ModelGatewayManager';
import { useI18n } from '../i18n';
import { Icon } from '../components/Icon';
import { SettingsVoiceClones } from './SettingsVoiceClones';
import './settingsModels.css';

type ModelHubTab = 'text' | 'tts' | 'voice';

export function SettingsModels({ identity }: { identity: ClientIdentity }) {
  const { t } = useI18n();
  const [tab, setTab] = useState<ModelHubTab>('text');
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
        <SettingsVoiceClones identity={identity} embedded />
      )}
    </div>
  );
}
