import type { GatewayKind, GatewayOptions } from '../../api';
import type { Translate } from '../../pages/projectEditor/model';

export function CustomHttpFields({
  kind,
  options,
  setOption,
  t
}: {
  kind: GatewayKind;
  options: GatewayOptions;
  setOption: (patch: Partial<GatewayOptions>) => void;
  t: Translate;
}) {
  return (
              <section className="panel mg-section">
                <details className="mg-advanced" open>
                  <summary>{t('gateway.customSection')}</summary>
                  <div className="mg-field-grid mg-advanced-body">
                    <label className="field">
                      <span>{t('gateway.customMethodLabel')}</span>
                      <select value={options.method ?? 'POST'} onChange={(e) => setOption({ method: e.target.value })}>
                        <option value="POST">POST</option><option value="PUT">PUT</option><option value="PATCH">PATCH</option><option value="GET">GET</option>
                      </select>
                    </label>
                    <label className="field">
                      <span>{t('gateway.customPathLabel')}</span>
                      <input value={options.path ?? ''} placeholder={t('gateway.customPathPlaceholder')} required onChange={(e) => setOption({ path: e.target.value })} />
                    </label>
                    <label className="field">
                      <span>{t('gateway.customRequestFormatLabel')}</span>
                      <select value={options.requestFormat ?? 'json'} onChange={(e) => setOption({ requestFormat: e.target.value })}>
                        <option value="json">{t('gateway.customFormatJson')}</option>
                        {kind === 'asr' && <option value="multipart">{t('gateway.customFormatMultipart')}</option>}
                      </select>
                    </label>
                    <label className="field">
                      <span>{t('gateway.customResponseTypeLabel')}</span>
                      <select value={options.responseType ?? (kind === 'tts' ? 'binary' : 'json_text')} onChange={(e) => setOption({ responseType: e.target.value })}>
                        {kind === 'tts' ? (
                          <><option value="binary">{t('gateway.customRespBinary')}</option><option value="json_base64">{t('gateway.customRespBase64')}</option><option value="json_url">{t('gateway.customRespUrl')}</option></>
                        ) : <option value="json_text">{t('gateway.customRespText')}</option>}
                      </select>
                    </label>
                    <label className="field">
                      <span>{t('gateway.customResponsePathLabel')}</span>
                      <input value={options.responsePath ?? ''} placeholder={t('gateway.customResponsePathPlaceholder')} required={kind === 'asr' || options.responseType === 'json_base64' || options.responseType === 'json_url'} onChange={(e) => setOption({ responsePath: e.target.value })} />
                    </label>
                    <label className="field">
                      <span>{t('gateway.customTimeoutLabel')}</span>
                      <input type="number" min={1} max={300} value={options.timeoutSeconds ?? ''} placeholder="60" onChange={(e) => setOption({ timeoutSeconds: e.target.value ? Number(e.target.value) : undefined })} />
                    </label>
                    {kind === 'asr' && (options.requestFormat ?? 'multipart') === 'multipart' && (
                      <label className="field">
                        <span>{t('gateway.customFileFieldLabel')}</span>
                        <input value={options.fileField ?? 'file'} placeholder="file" onChange={(e) => setOption({ fileField: e.target.value })} />
                      </label>
                    )}
                    <label className="field full">
                      <span>{t('gateway.customTemplateLabel')}</span>
                      <textarea rows={4} spellCheck={false} className="mono-textarea" value={options.requestTemplate ?? ''} required onChange={(e) => setOption({ requestTemplate: e.target.value })} />
                      <small className="field-hint">{kind === 'tts' ? t('gateway.customTemplateHintTts') : t('gateway.customTemplateHintAsr')}</small>
                    </label>
                    {kind === 'tts' && (
                      <div className="mg-subsection full">
                        <strong>{t('gateway.customCloneTitle')}</strong>
                        <div className="mg-field-grid">
                          <label className="field">
                            <span>{t('gateway.customClonePathLabel')}</span>
                            <input value={options.clonePath ?? ''} placeholder={t('gateway.customClonePathPlaceholder')} onChange={(e) => setOption({ clonePath: e.target.value || undefined })} />
                          </label>
                          <label className="field">
                            <span>{t('gateway.customCloneMethodLabel')}</span>
                            <select value={options.cloneMethod ?? 'POST'} onChange={(e) => setOption({ cloneMethod: e.target.value })}>
                              <option value="POST">POST</option><option value="PUT">PUT</option><option value="PATCH">PATCH</option>
                            </select>
                          </label>
                          <label className="field">
                            <span>{t('gateway.customCloneResponsePathLabel')}</span>
                            <input value={options.cloneResponsePath ?? ''} onChange={(e) => setOption({ cloneResponsePath: e.target.value || undefined })} />
                          </label>
                          <label className="field">
                            <span>{t('gateway.customCloneFileFieldLabel')}</span>
                            <input value={options.cloneFileField ?? 'file'} placeholder="file" onChange={(e) => setOption({ cloneFileField: e.target.value || undefined })} />
                          </label>
                          {options.clonePath && (
                            <label className="field full">
                              <span>{t('gateway.customCloneTemplateLabel')}</span>
                              <textarea rows={2} spellCheck={false} className="mono-textarea" value={options.cloneRequestTemplate ?? ''} placeholder='{"model":"{{model}}","customName":"{{name}}","text":"{{text}}"}' onChange={(e) => setOption({ cloneRequestTemplate: e.target.value })} />
                            </label>
                          )}
                        </div>
                      </div>
                    )}
                    <label className="field">
                      <span>{t('gateway.customAuthHeaderLabel')}</span>
                      <input value={options.authHeader ?? ''} placeholder="Authorization" onChange={(e) => setOption({ authHeader: e.target.value })} />
                    </label>
                    <label className="field">
                      <span>{t('gateway.customAuthPrefixLabel')}</span>
                      <input value={options.authPrefix ?? ''} placeholder="Bearer " onChange={(e) => setOption({ authPrefix: e.target.value })} />
                    </label>
                  </div>
                </details>
              </section>
  );
}
