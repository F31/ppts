import { useCallback, useEffect, useState } from 'react';
import {
  createGateway,
  deleteGateway,
  listGateways,
  setDefaultGateway,
  testGateway,
  updateGateway,
  type ClientIdentity,
  type GatewayScope,
  type GatewayTestResult,
  type ModelGateway
} from './api';
import { useDialogA11y } from './a11y';
import { useConfirmDialog } from './components/ConfirmDialog';
import { effectiveGatewayProvider, gatewayHealth, gatewayKey, gatewaySupportsVoiceClone, hasUsableCredential, healthKeySuffix, inheritedOnly, isLoopbackBaseURL, isPlatformShared, serviceKeySuffix, serviceState } from './gatewayState';
import { probeHasSpecificAdvice, probeResultText } from './gatewayProbeError';
import { useI18n } from './i18n';

type FormState = {
  kind: 'tts' | 'llm';
  name: string;
  provider: string;
  baseUrl: string;
  apiKey: string;
  model: string;
  visionModel: string;
  voice: string;
  isDefault: boolean;
};

const defaultProvider = 'openai_compatible';
const defaultTtsProvider = 'siliconflow';

const defaultTtsBaseUrl = 'https://api.siliconflow.cn';
const defaultTtsModel = 'FunAudioLLM/CosyVoice2-0.5B';
const cosyVoiceBaseUrl = 'http://127.0.0.1:50000';
const cosyVoiceModel = 'Fun-CosyVoice3-0.5B';

const emptyForm: FormState = {
  kind: 'tts',
  name: '',
  provider: defaultTtsProvider,
  baseUrl: 'https://api.siliconflow.cn',
  apiKey: '',
  model: 'FunAudioLLM/CosyVoice2-0.5B',
  visionModel: '',
  voice: '',
  isDefault: true
};

type GatewaySettingsProps = {
  identity: ClientIdentity;
  onSaved?: () => void | Promise<void>;
  onClose?: () => void;
  inline?: boolean;
};

export function GatewaySettings(props: GatewaySettingsProps) {
  const [scope, setScope] = useState<GatewayScope>('tenant');
  const effectiveScope = props.identity.operator ? scope : 'tenant';
  // 范围切换后重建表单与测试状态，避免同名网关或旧请求污染另一范围。
  return <ScopedGatewaySettings key={`${props.identity.tenantId}:${effectiveScope}`} {...props} scope={effectiveScope} onScopeChange={setScope} />;
}

function ScopedGatewaySettings({
  identity,
  onSaved,
  onClose,
  inline = true,
  scope,
  onScopeChange
}: GatewaySettingsProps & { scope: GatewayScope; onScopeChange: (scope: GatewayScope) => void }) {
  const { t } = useI18n();
  const [gateways, setGateways] = useState<ModelGateway[]>([]);
  const [loading, setLoading] = useState(true);
  const dialogRef = useDialogA11y<HTMLDivElement>(() => onClose?.());
  const confirmDialog = useConfirmDialog();
  const { ask: confirmAsk, dialog: confirmDialogEl } = confirmDialog;
  const [error, setError] = useState('');
  const [form, setForm] = useState<FormState | null>(null);
  const [editing, setEditing] = useState<{ kind: 'tts' | 'llm'; name: string; version: number } | null>(null);
  const [testing, setTesting] = useState<string | null>(null);
  const [testResult, setTestResult] = useState<Record<string, GatewayTestResult>>({});

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      setGateways(await listGateways(identity, undefined, scope));
    } catch (err) {
      const msg = err instanceof Error ? err.message : '';
      // 网关功能在后端未启用（缺 AES 密钥）时返回 503 feature_disabled，给出友好提示而非原始报错。
      if (msg.includes('feature_disabled') || msg.includes('model gateway disabled')) {
        setError(t('gateway.featureDisabled'));
      } else {
        setError(msg || t('gateway.errLoad'));
      }
    } finally {
      setLoading(false);
    }
  }, [identity, scope, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const submit = async () => {
    if (!form) return;
    setError('');
    try {
      if (editing) {
        await updateGateway(identity, editing.name, {
          kind: form.kind,
          originalKind: editing.kind,
          version: editing.version,
          provider: form.provider || undefined,
          baseUrl: form.baseUrl,
          apiKey: form.apiKey,
          model: form.model,
          visionModel: form.kind === 'llm' ? form.visionModel || undefined : undefined,
          voice: form.kind === 'tts' ? form.voice || undefined : undefined,
          isDefault: form.isDefault
        }, scope);
      } else {
        await createGateway(identity, {
          kind: form.kind,
          name: form.name || 'gateway',
          provider: form.provider || undefined,
          baseUrl: form.baseUrl,
          apiKey: form.apiKey,
          model: form.model,
          visionModel: form.kind === 'llm' ? form.visionModel || undefined : undefined,
          voice: form.kind === 'tts' ? form.voice || undefined : undefined,
          isDefault: form.isDefault
        }, scope);
      }
      setForm(null);
      setEditing(null);
      await load();
      await onSaved?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('gateway.errSave'));
    }
  };

  const providerLabelOf = (provider: string): string => {
    if (provider === 'siliconflow') return t('gateway.providerSiliconFlow');
    if (provider === 'cosyvoice') return t('gateway.providerCosyVoice');
    return t('gateway.providerOpenAI');
  };

  const providerHintOf = (provider: string): string => {
    if (provider === 'siliconflow') return t('gateway.providerSiliconFlowHint');
    if (provider === 'cosyvoice') return t('gateway.providerCosyVoiceHint');
    return t('gateway.providerOpenAIHint');
  };

  // 切换 TTS 协议时联动预填默认地址与模型；用户自定义过的地址/模型不覆盖。
  const selectTtsProvider = (provider: string) => {
    setForm((f) => {
      if (!f) return f;
      const currentBase = f.baseUrl.trim().replace(/\/+$/, '');
      const knownBases = ['', defaultTtsBaseUrl, cosyVoiceBaseUrl, 'http://localhost:50000'];
      const currentModel = f.model.trim();
      const knownModels = ['', defaultTtsModel, cosyVoiceModel];
      const next = { ...f, provider };
      if (provider === 'siliconflow') {
        if (knownBases.includes(currentBase)) next.baseUrl = defaultTtsBaseUrl;
        if (knownModels.includes(currentModel)) next.model = defaultTtsModel;
      } else if (provider === 'cosyvoice') {
        if (knownBases.includes(currentBase)) next.baseUrl = cosyVoiceBaseUrl;
        if (knownModels.includes(currentModel)) next.model = cosyVoiceModel;
      }
      return next;
    });
  };

  const startEdit = (gw: ModelGateway) => {
    setEditing({ kind: gw.kind, name: gw.name, version: gw.version });
    setForm({
      kind: gw.kind,
      name: gw.name,
      provider: gw.kind === 'tts' ? effectiveGatewayProvider(gw) : (gw.provider || defaultProvider),
      baseUrl: gw.baseUrl,
      apiKey: '',
      model: gw.model,
      visionModel: gw.visionModel,
      voice: gw.voice,
      isDefault: gw.isDefault
    });
  };

  const runTest = async (gw: ModelGateway) => {
    const key = gatewayKey(gw);
    setTesting(key);
    try {
      // 平台共享行在租户作用域是只读，但「不能改」不等于「不能验证」：
      // 后端按 source=platform 校验该行确实可见后，用平台租户解析凭据再探活。
      const result = await testGateway(identity, gw.name, gw.kind, scope, isPlatformShared(gw) ? 'platform' : undefined);
      setTestResult((current) => ({ ...current, [key]: result }));
    } catch (err) {
      setTestResult((current) => ({
        ...current,
        [key]: { ok: false, latencyMs: 0, error: err instanceof Error ? err.message : t('gateway.errTest') }
      }));
    } finally {
      setTesting(null);
    }
  };

  const remove = async (gw: ModelGateway) => {
    const ok = await confirmAsk({ kind: 'confirm', titleKey: 'gateway.deleteTitle', messageKey: 'gateway.deleteConfirm', messageValues: { name: gw.name, kind: gw.kind }, confirmKey: 'common.delete', danger: true });
    if (!ok) return;
    try {
      await deleteGateway(identity, gw.name, gw.kind, scope);
      await load();
      await onSaved?.();
    } catch (err) {
      setError(err instanceof Error ? err.message : t('gateway.errDelete'));
    }
  };

  // 语音合成服务的总体可用性（A23）：未配置 / 当前不可用 / 未检测 / 可用。
  // 列表已含平台共享行，因此「平台配了、租户没配」不会再被误报成 unconfigured。
  const ttsState = serviceState(gateways, 'tts', testResult);
  const sharedCount = gateways.filter(isPlatformShared).length;
  // 全靠平台共享时横幅用专用文案说明「无需重复接入」；平台行现在可自行测试连接，
  // 因此文案不再声称「连通性只能由平台侧检测」。
  const ttsInheritedOnly = inheritedOnly(gateways, 'tts');

  // 编辑/新增表单。编辑时内联渲染在被编辑的那一项原位（见下方 list），新增时渲染在列表下方。
  const renderForm = () => {
    if (!form) return null;
    return (
      <form
        className="gateway-form"
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        <div className="form-row">
          <label>
            {t('gateway.typeLabel')}
            <select
              value={form.kind}
              onChange={(e) => {
                const kind = e.target.value as 'tts' | 'llm';
                setForm((f) => f && {
                  ...f,
                  kind,
                  provider: kind === 'tts' ? defaultTtsProvider : defaultProvider,
                  model: kind === 'tts' ? defaultTtsModel : 'Qwen/Qwen2.5-7B-Instruct'
                });
              }}
            >
              <option value="tts">{t('gateway.kindTtsFull')}</option>
              <option value="llm">{t('gateway.kindLlmFull')}</option>
            </select>
          </label>
          <label>
            {t('gateway.nameLabel')}
            <input
              value={form.name}
              placeholder={t('gateway.namePlaceholder')}
              disabled={!!editing}
              title={editing ? t('gateway.immutableWhenEditing') : ''}
              onChange={(e) => setForm((f) => f && { ...f, name: e.target.value })}
              required
            />
          </label>
        </div>
        <div className="form-row">
          <label>
            {t('gateway.providerLabel')}
            {form.kind === 'tts' ? (
              <>
                <select
                  value={form.provider === 'siliconflow' || form.provider === 'cosyvoice' ? form.provider : 'openai_compatible'}
                  onChange={(e) => selectTtsProvider(e.target.value)}
                >
                  <option value="siliconflow">{t('gateway.providerSiliconFlow')}</option>
                  <option value="cosyvoice">{t('gateway.providerCosyVoice')}</option>
                  <option value="openai_compatible">{t('gateway.providerOpenAI')}</option>
                </select>
                <span className="form-hint">{providerHintOf(form.provider)}</span>
              </>
            ) : (
              <input
                value={form.provider}
                placeholder={defaultProvider}
                onChange={(e) => setForm((f) => f && { ...f, provider: e.target.value })}
              />
            )}
          </label>
          <label>
            {t('gateway.baseUrlLabel')}
            <input
              value={form.baseUrl}
              placeholder="https://api.siliconflow.cn"
              onChange={(e) => setForm((f) => f && { ...f, baseUrl: e.target.value })}
              required
            />
          </label>
        </div>
        <div className="form-row">
          <label>
            {t('gateway.apiKeyLabel')}
            <input
              type="password"
              value={form.apiKey}
              placeholder="sk-…"
              onChange={(e) => setForm((f) => f && { ...f, apiKey: e.target.value })}
            />
          </label>
          <label>
            {t('gateway.modelLabel')}
            <input
              value={form.model}
              onChange={(e) => setForm((f) => f && { ...f, model: e.target.value })}
              required
            />
          </label>
        </div>
        <div className="form-row">
          {form.kind === 'tts' ? (
            <label>
              {t('gateway.voiceLabel')}
              <input
                value={form.voice}
                placeholder={t('gateway.voicePlaceholder')}
                onChange={(e) => setForm((f) => f && { ...f, voice: e.target.value })}
              />
              {form.provider === 'siliconflow' && (
                <span className="form-hint">{t('gateway.voiceCloneHint')}</span>
              )}
            </label>
          ) : (
            <label>
              {t('gateway.visionLabel')}
              <input
                value={form.visionModel}
                placeholder="Qwen/Qwen3-VL-8B-Instruct"
                onChange={(e) => setForm((f) => f && { ...f, visionModel: e.target.value })}
              />
              <span className="form-hint">{t('gateway.visionHint')}</span>
            </label>
          )}
        </div>
        <label className="checkbox-row">
          <input
            type="checkbox"
            checked={form.isDefault}
            onChange={(e) => setForm((f) => f && { ...f, isDefault: e.target.checked })}
          />
          {t('gateway.setAsDefault')}
        </label>
        <div className="draft-actions">
          <button type="submit">{editing ? t('gateway.saveEdit') : t('gateway.save')}</button>
          <button
            type="button"
            onClick={() => {
              setForm(null);
              setEditing(null);
            }}
          >
            {t('common.cancel')}
          </button>
        </div>
      </form>
    );
  };

  const content = (
    <>
      <header>
        <div>
          <span className="eyebrow">{t('gateway.eyebrow')}</span>
          <h2>{t('gateway.title')}</h2>
        </div>
        {onClose && !inline && (
          <button type="button" onClick={onClose}>
            {t('common.close')}
          </button>
        )}
      </header>
        <div className="form-row">
          <label>
            {t('gateway.scopeLabel')}
            <select value={scope} disabled={!!form || !!testing} onChange={(e) => onScopeChange(e.target.value as GatewayScope)}>
              <option value="tenant">{t('gateway.scopeTenant')}</option>
              {identity.operator && <option value="platform">{t('gateway.scopePlatform')}</option>}
            </select>
          </label>
        </div>
        <p className="test-hint">{scope === 'platform' ? t('gateway.scopePlatformHint') : t('gateway.scopeTenantHint')}</p>
        {error && <p className="form-error" role="alert">{error}</p>}
        {!loading && !error && (
          <div className={`service-banner ${ttsState}`} role="status">
            <strong>{t('gateway.serviceTitle')}</strong>
            <span>{ttsInheritedOnly ? t('gateway.serviceInherited') : t(`gateway.service${serviceKeySuffix[ttsState]}`)}</span>
          </div>
        )}
        {!loading && !error && sharedCount > 0 && (
          <p className="test-hint">{t('gateway.inheritedNote', { count: sharedCount })}</p>
        )}
        {loading ? (
          <p className="empty-state">{t('common.loading')}</p>
        ) : (
          <ul className="gateway-list">
            {gateways.length === 0 && <li className="empty-state">{t('gateway.empty')}</li>}
            {gateways.map((gw) => {
              const key = gatewayKey(gw);
              const result = testResult[key];
              const health = gatewayHealth(gw, result);
              const effProvider = gw.kind === 'tts' ? effectiveGatewayProvider(gw) : (gw.provider || defaultProvider);
              const cloneCapable = gw.kind === 'tts' && gatewaySupportsVoiceClone(gw);
              const shared = isPlatformShared(gw);
              // 平台行只在平台作用域可编辑；租户作用域点编辑会被后端 404。
              const isEditingThis = !shared && !!editing && editing.kind === gw.kind && editing.name === gw.name;
              return (
                <li key={key} className={`gateway-item${shared ? ' shared' : ''}`}>
                  {isEditingThis ? (
                    renderForm()
                  ) : (
                    <>
                  <div className="gateway-head">
                    <strong>{gw.name}</strong>
                    <span className={`kind-tag ${gw.kind}`}>{gw.kind === 'tts' ? t('gateway.kindTts') : t('gateway.kindLlm')}</span>
                    {gw.kind === 'tts' && (
                      <span className={`clone-cap-tag ${cloneCapable ? 'yes' : 'no'}`}>
                        {cloneCapable ? t('gateway.cloneSupported') : t('gateway.cloneUnsupported')}
                      </span>
                    )}
                    {shared && <span className="shared-tag">{t('gateway.sharedFromPlatform')}</span>}
                    {gw.isDefault && <span className="default-tag">{t('gateway.default')}</span>}
                    <span className={`health-tag ${health}`}>{t(`gateway.health${healthKeySuffix[health]}`)}</span>
                    <small>
                      {gw.baseUrl} · {gw.model}
                      {gw.kind === 'llm' && gw.visionModel ? ` · ${gw.visionModel}` : ''}
                    </small>
                    <small>
                      {t('gateway.providerLabel')}: {gw.kind === 'tts' ? providerLabelOf(effProvider) : (gw.provider || defaultProvider)}
                    </small>
                    <small>{gw.keyUnreadable ? t('gateway.keyUnreadable') : gw.hasKey ? t('gateway.keyMasked', { masked: gw.keyMasked }) : isLoopbackBaseURL(gw.baseUrl) ? t('gateway.localNoAuth') : t('gateway.noKey')}</small>
                  </div>
                  {shared ? (
                    <>
                    <p className="test-hint">{t('gateway.platformReadOnly')}</p>
                    <div className="draft-actions">
                      <button type="button" disabled={testing === key} onClick={() => void runTest(gw)}>
                        {testing === key ? t('gateway.testing') : health === 'untested' ? t('gateway.testNow') : t('gateway.test')}
                      </button>
                    </div>
                    </>
                  ) : (
                  <div className="draft-actions">
                    <button type="button" disabled={testing === key} onClick={() => void runTest(gw)}>
                      {testing === key ? t('gateway.testing') : health === 'untested' ? t('gateway.testNow') : t('gateway.test')}
                    </button>
                    <button type="button" onClick={() => startEdit(gw)}>
                      {t('common.edit')}
                    </button>
                    {!gw.isDefault && (
                      <button
                        type="button"
                        onClick={async () => {
                          try {
                            await setDefaultGateway(identity, gw.name, gw.kind, scope);
                            await load();
                            await onSaved?.();
                          } catch (err) {
                            setError(err instanceof Error ? err.message : t('gateway.errSetDefault'));
                          }
                        }}
                      >
                        {t('gateway.setDefault')}
                      </button>
                    )}
                    <button type="button" className="danger" onClick={() => void remove(gw)}>
                      {t('common.delete')}
                    </button>
                  </div>
                  )}
                  {result && (
                    <>
                      <p className={`test-result ${result.ok ? 'ok' : 'fail'}`}>
                        {probeResultText(result, t)}
                        {result.ok && gw.kind === 'tts'
                          ? ` · ${cloneCapable ? t('gateway.cloneSupported') : t('gateway.cloneUnsupported')}`
                          : ''}
                      </p>
                      {!result.ok && (
                        probeHasSpecificAdvice(result.probeCode) ? (
                          result.error ? (
                            <details className="test-detail">
                              <summary>{t('gateway.testFailDetail')}</summary>
                              <code>{result.error}</code>
                            </details>
                          ) : null
                        ) : (
                          <p className="test-fix">{gw.keyUnreadable ? t('gateway.fixHintUnreadable') : t('gateway.fixHint')}</p>
                        )
                      )}
                    </>
                  )}
                  {!result && gw.enabled && hasUsableCredential(gw) && !gw.keyUnreadable && (
                    <p className="test-hint">{t('gateway.untestedNote')}</p>
                  )}
                    </>
                  )}
                </li>
              );
            })}
          </ul>
        )}
        {form === null && (
          <div className="draft-actions">
            <button
              type="button"
              onClick={() => {
                setEditing(null);
                setForm({ ...emptyForm });
              }}
            >
              {t('gateway.new')}
            </button>
          </div>
        )}
        {form !== null && !editing && renderForm()}
    </>
  );

  if (inline) {
    return (
      <>
        <section className="panel gateway-panel">{content}</section>
        {confirmDialogEl}
      </>
    );
  }
  return (
    <div className="modal-backdrop" role="dialog" aria-modal="true" aria-label={t('gateway.eyebrow')} ref={dialogRef}>
      <section className="modal-card gateway-panel">{content}</section>
      {confirmDialogEl}
    </div>
  );
}
