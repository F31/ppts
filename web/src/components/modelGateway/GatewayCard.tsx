import { useEffect, useRef, useState } from 'react';
import type { ModelGateway, GatewayTestResult } from '../../api';
import {
  gatewayHealth,
  gatewaySupportsVoiceClone,
  hasUsableCredential,
  healthKeySuffix,
  isLoopbackBaseURL,
  isPlatformShared
} from '../../gatewayState';
import { probeHasSpecificAdvice, probeResultText } from '../../gatewayProbeError';
import type { Translate } from '../../pages/projectEditor/model';

type GatewayCardProps = {
  gw: ModelGateway;
  result?: GatewayTestResult;
  testing: boolean;
  protocolLabel: string;
  t: Translate;
  runTest: (gw: ModelGateway) => unknown;
  startEdit: (gw: ModelGateway) => void;
  makeDefault: (gw: ModelGateway) => unknown;
  toggleEnabled: (gw: ModelGateway) => unknown;
  remove: (gw: ModelGateway) => unknown;
};

function initialsOf(name: string): string {
  const cleaned = (name || '').trim();
  if (!cleaned) return 'AI';
  const words = cleaned.split(/\s+/).filter(Boolean);
  if (words.length >= 2) return (words[0][0] + words[1][0]).toUpperCase();
  return cleaned.slice(0, 2).toUpperCase();
}

export function GatewayCard({ gw, result, testing, protocolLabel, t, runTest, startEdit, makeDefault, toggleEnabled, remove }: GatewayCardProps) {
  const health = gatewayHealth(gw, result);
  const cloneCapable = gw.kind === 'tts' && gatewaySupportsVoiceClone(gw);
  const shared = isPlatformShared(gw);
  const [moreOpen, setMoreOpen] = useState(false);
  const moreRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!moreOpen) return;
    const onDoc = (e: MouseEvent) => {
      if (moreRef.current && !moreRef.current.contains(e.target as Node)) setMoreOpen(false);
    };
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setMoreOpen(false); };
    document.addEventListener('mousedown', onDoc);
    document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDoc); document.removeEventListener('keydown', onKey); };
  }, [moreOpen]);

  const badgeTone = !gw.enabled ? 'neutral' : health === 'unreadable' || result?.ok === false ? 'amber' : health === 'untested' ? 'neutral' : 'green';

  return (
    <article className={`model-card${shared ? ' shared' : ''}`}>
      <div className="model-card-main">
        <span className={`model-avatar ${gw.kind === 'tts' ? 'tts' : ''}`} aria-hidden="true">{initialsOf(gw.name)}</span>
        <div className="model-card-id">
          <div className="model-title-line">
            <strong>{gw.name}</strong>
            {gw.isDefault && <span className="p-badge green no-dot">{t('gateway.default')}</span>}
            <span className={`p-badge ${badgeTone}`}>{!gw.enabled ? t('gateway.disabledTag') : t(`gateway.health${healthKeySuffix[health]}`)}</span>
          </div>
          <div className="model-subline">
            <span className="mono">{gw.model || '—'}</span>
            <span>·</span>
            <span>{protocolLabel}</span>
            {gw.kind === 'tts' && <><span>·</span><span>{cloneCapable ? t('gateway.cloneSupported') : t('gateway.cloneUnsupported')}</span></>}
            {gw.kind === 'asr' && <><span>·</span><span>{t('gateway.transcribeSupported')}</span></>}
            {shared && <><span>·</span><span>{t('gateway.sharedFromPlatform')}</span></>}
            {!shared && (
              <>
                <span>·</span>
                <span>{gw.keyUnreadable ? t('gateway.keyUnreadable') : gw.hasKey ? t('gateway.keyMasked', { masked: gw.keyMasked }) : isLoopbackBaseURL(gw.baseUrl) ? t('gateway.localNoAuth') : t('gateway.noKey')}</span>
              </>
            )}
          </div>
        </div>
      </div>

      <div className="model-facts">
        <div>
          <span>{t('gateway.typeLabel')}</span>
          <strong>{t(kindTagKey(gw.kind))}</strong>
        </div>
        <div>
          <span>{gw.kind === 'llm' ? t('gateway.visionLabel') : t('models.sampleRate')}</span>
          <strong title={gw.kind === 'llm' ? gw.visionModel : undefined}>
            {gw.kind === 'llm' ? (gw.visionModel || '—') : (gw.sampleRate ? `${gw.sampleRate} Hz` : '—')}
          </strong>
        </div>
        <div>
          <span>{t('models.colLastTest')}</span>
          <strong>{result ? `${result.latencyMs} ms` : t(`gateway.health${healthKeySuffix[health]}`)}</strong>
        </div>
      </div>

      {shared ? (
        <div className="model-card-actions">
          <span className="cell-sub">{t('gateway.platformReadOnly')}</span>
          <button type="button" className="button-ghost" data-action="test-gateway" disabled={testing} onClick={() => runTest(gw)}>
            {testing ? t('gateway.testing') : t('gateway.test')}
          </button>
        </div>
      ) : (
        <div className="model-card-actions">
          <button type="button" className="button-ghost" data-action="test-gateway" disabled={testing} onClick={() => runTest(gw)}>
            {testing ? t('gateway.testing') : t('gateway.test')}
          </button>
          <button type="button" className="button-ghost" data-action="edit-gateway" onClick={() => startEdit(gw)}>
            {t('models.editWord')}
          </button>
          <button type="button" className="button-ghost p-danger-ghost" data-action="delete-gateway" onClick={() => remove(gw)}>
            {t('common.delete')}
          </button>
          <div className="gateway-more" ref={moreRef}>
            <button type="button" className="button-ghost gateway-more-btn" aria-expanded={moreOpen} aria-label={t('gateway.moreActions')} title={t('gateway.moreActions')} onClick={() => setMoreOpen((v) => !v)}>
              ···
            </button>
            {moreOpen && (
              <div className="gateway-more-menu" role="menu">
                {!gw.isDefault && (
                  <button type="button" role="menuitem" data-action="set-default-gateway" disabled={!gw.enabled} onClick={() => { setMoreOpen(false); void makeDefault(gw); }}>
                    {t('gateway.setDefault')}
                  </button>
                )}
                <button type="button" role="menuitem" data-action="toggle-gateway-enabled" onClick={() => { setMoreOpen(false); void toggleEnabled(gw); }}>
                  {gw.enabled ? t('gateway.disableAction') : t('gateway.enableAction')}
                </button>
              </div>
            )}
          </div>
        </div>
      )}

      {!result && gw.enabled && hasUsableCredential(gw) && !gw.keyUnreadable && (
        <p className="mg-untested-hint model-card-untested">{t('gateway.untestedNote')}</p>
      )}
      {result && (
        <div className="mg-row-test">
          <p className={`test-result ${result.ok ? 'ok' : 'fail'}`}>
            {probeResultText(result, t)}
            {result.ok && gw.kind === 'tts' ? ` · ${cloneCapable ? t('gateway.cloneSupported') : t('gateway.cloneUnsupported')}` : ''}
          </p>
          {!result.ok && (probeHasSpecificAdvice(result.probeCode)
            ? (result.error ? <details className="test-detail"><summary>{t('gateway.testFailDetail')}</summary><code>{result.error}</code></details> : null)
            : <p className="test-fix">{gw.keyUnreadable ? t('gateway.fixHintUnreadable') : t('gateway.fixHint')}</p>)}
        </div>
      )}
    </article>
  );
}

function kindTagKey(kind: ModelGateway['kind']): string {
  return kind === 'tts' ? 'gateway.kindTts' : kind === 'llm' ? 'gateway.kindLlm' : 'gateway.kindAsr';
}
