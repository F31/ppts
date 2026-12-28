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

const kindTagKey = (kind: ModelGateway['kind']): string =>
  kind === 'tts' ? 'gateway.kindTts' : kind === 'llm' ? 'gateway.kindLlm' : 'gateway.kindAsr';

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

export function GatewayCard({ gw, result, testing, protocolLabel, t, runTest, startEdit, makeDefault, toggleEnabled, remove }: GatewayCardProps) {
  const health = gatewayHealth(gw, result);
  const cloneCapable = gw.kind === 'tts' && gatewaySupportsVoiceClone(gw);
  const shared = isPlatformShared(gw);
  return (
              <article className={`mg-card${shared ? ' shared' : ''}`}>
                <div className="mg-card-main">
                  <div className="mg-card-identity">
                    <span className={`mg-logo ${gw.kind}`}>{gw.kind === 'llm' ? 'LLM' : gw.kind === 'asr' ? 'ASR' : 'TTS'}</span>
                    <div>
                      <div className="mg-title-row">
                        <strong>{gw.name}</strong>
                        {gw.isDefault && <span className="default-tag">{t('gateway.default')}</span>}
                        <span className={`health-tag ${health}`}>{t(`gateway.health${healthKeySuffix[health]}`)}</span>
                      </div>
                      <div className="mg-subline">
                        <span>{t(kindTagKey(gw.kind))}</span><i>·</i><span>{protocolLabel}</span>
                        {gw.kind === 'tts' && <><i>·</i><span>{cloneCapable ? t('gateway.cloneSupported') : t('gateway.cloneUnsupported')}</span></>}
                        {gw.kind === 'asr' && <><i>·</i><span>{t('gateway.transcribeSupported')}</span></>}
                        {shared && <><i>·</i><span>{t('gateway.sharedFromPlatform')}</span></>}
                      </div>
                    </div>
                  </div>

                  <div className="mg-facts">
                    <div><span>{t('gateway.modelLabel')}</span><strong title={gw.model}>{gw.model}</strong></div>
                    {gw.kind === 'llm' ? (
                      <div><span>{t('gateway.visionLabel')}</span><strong>{gw.visionModel || '—'}</strong></div>
                    ) : (
                      <div><span>{t('models.sampleRate')}</span><strong>{gw.sampleRate ? `${gw.sampleRate} Hz` : '—'}</strong></div>
                    )}
                    <div><span>{t('models.colLastTest')}</span><strong>{result ? `${result.latencyMs} ms` : t(`gateway.health${healthKeySuffix[health]}`)}</strong></div>
                  </div>
                </div>

                <div className="mg-card-foot">
                  <span className="mg-key-line">
                    {gw.keyUnreadable ? t('gateway.keyUnreadable') : gw.hasKey ? t('gateway.keyMasked', { masked: gw.keyMasked }) : isLoopbackBaseURL(gw.baseUrl) ? t('gateway.localNoAuth') : t('gateway.noKey')}
                  </span>
                  {shared ? (
                    <div className="mg-actions">
                      <span className="mg-readonly-note">{t('gateway.platformReadOnly')}</span>
                      <button type="button" data-action="test-gateway" disabled={testing} onClick={() => runTest(gw)}>
                        {testing ? t('gateway.testing') : t('gateway.test')}
                      </button>
                    </div>
                  ) : (
                    <div className="mg-actions">
                      <button type="button" className="mg-test-link" data-action="test-gateway" disabled={testing} onClick={() => runTest(gw)}>
                        {testing ? t('gateway.testing') : t('gateway.test')}
                      </button>
                      <button type="button" data-action="edit-gateway" onClick={() => startEdit(gw)}>
                        {t('models.editWord')}
                      </button>
                      {!gw.isDefault && (
                        <button type="button" disabled={!gw.enabled} title={!gw.enabled ? t('gateway.enableBeforeDefault') : undefined} onClick={() => makeDefault(gw)}>{t('gateway.setDefault')}</button>
                      )}
                      <button type="button" data-action="toggle-gateway-enabled" onClick={() => toggleEnabled(gw)}>{gw.enabled ? t('gateway.disableAction') : t('gateway.enableAction')}</button>
                      <button type="button" className="mg-danger-btn" data-action="delete-gateway" onClick={() => remove(gw)}>{t('common.delete')}</button>
                    </div>
                  )}
                </div>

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
                {!result && gw.enabled && hasUsableCredential(gw) && !gw.keyUnreadable && (
                  <p className="mg-untested-hint">{t('gateway.untestedNote')}</p>
                )}
              </article>
  );
}
