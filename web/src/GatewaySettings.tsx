import { useCallback, useEffect, useState } from 'react';
import {
  createGateway,
  deleteGateway,
  listGatewayCatalog,
  listGateways,
  setDefaultGateway,
  testGateway,
  updateGateway,
  type ClientIdentity,
  type GatewayKind,
  type GatewayOptions,
  type GatewayProtocol,
  type GatewayScope,
  type GatewayTestResult,
  type ModelGateway
} from './api';
import { useDialogA11y } from './a11y';
import { useConfirmDialog } from './components/ConfirmDialog';
import { effectiveGatewayProtocol, gatewayHealth, gatewayKey, gatewaySupportsVoiceClone, hasUsableCredential, healthKeySuffix, inheritedOnly, isLoopbackBaseURL, isPlatformShared, serviceKeySuffix, serviceState } from './gatewayState';
import { probeHasSpecificAdvice, probeResultText } from './gatewayProbeError';
import { useI18n } from './i18n';

type FormState = {
  kind: GatewayKind;
  name: string;
  provider: string;
  baseUrl: string;
  apiKey: string;
  model: string;
  visionModel: string;
  voice: string;
  options: GatewayOptions;
  isDefault: boolean;
};

// 协议目录由后端 /api/model-gateways/catalog 下发；这里只保留一份与后端一致的兜底副本，
// 用于目录接口请求失败（旧后端/网络异常）时页面仍可操作，不让用户卡在空下拉。
const fallbackProtocols: GatewayProtocol[] = [
  {
    id: 'cosyvoice', kind: 'tts', labelKey: 'gateway.providerCosyVoice', hintKey: 'gateway.providerCosyVoiceHint',
    capabilities: ['tts.synthesize', 'voice_clone.reference'],
    defaults: { baseUrl: 'http://127.0.0.1:50000', model: 'Fun-CosyVoice3-0.5B', voice: '' }
  },
  {
    id: 'custom_http', kind: 'tts', labelKey: 'gateway.providerCustomHttp', hintKey: 'gateway.providerCustomHttpHint',
    capabilities: ['tts.synthesize'],
    defaults: {
      baseUrl: '', model: '', voice: '',
      options: {
        path: '/v1/audio/speech', method: 'POST', requestFormat: 'json',
        requestTemplate: '{"model":"{{model}}","input":"{{text}}","voice":"{{voice}}","response_format":"wav","speed":"{{speed}}"}',
        responseType: 'binary', responsePath: ''
      }
    }
  },
  {
    id: 'openai_compatible', kind: 'llm', labelKey: 'gateway.protocolLlmOpenAI', hintKey: 'gateway.protocolLlmOpenAIHint',
    capabilities: ['llm.generate', 'llm.vision'], defaults: { baseUrl: '', model: 'Qwen/Qwen2.5-7B-Instruct', voice: '' }
  },
  {
    id: 'custom_http', kind: 'asr', labelKey: 'gateway.protocolAsrCustomHttp', hintKey: 'gateway.protocolAsrCustomHttpHint',
    capabilities: ['asr.transcribe'],
    defaults: {
      baseUrl: '', model: '', voice: '',
      options: {
        path: '/v1/audio/transcriptions', method: 'POST', requestFormat: 'multipart',
        requestTemplate: '{"model":"{{model}}"}', fileField: 'file',
        responseType: 'json_text', responsePath: 'text'
      }
    }
  }
];

const defaultModelByKind: Record<GatewayKind, string> = {
  tts: 'FunAudioLLM/CosyVoice2-0.5B',
  llm: 'Qwen/Qwen2.5-7B-Instruct',
  asr: 'FunAudioLLM/SenseVoiceSmall'
};

const kindTagKey = (kind: GatewayKind): string => (kind === 'tts' ? 'gateway.kindTts' : kind === 'llm' ? 'gateway.kindLlm' : 'gateway.kindAsr');

function findProtocol(protocols: GatewayProtocol[], kind: GatewayKind, id: string): GatewayProtocol | undefined {
  const fallbackId = kind === 'llm' ? 'openai_compatible' : 'custom_http';
  return protocols.find((p) => p.kind === kind && p.id === id)
    ?? protocols.find((p) => p.kind === kind && p.id === fallbackId)
    ?? protocols.find((p) => p.kind === kind);
}

function protocolDefaults(protocols: GatewayProtocol[], kind: GatewayKind, id: string): GatewayProtocol['defaults'] {
  return findProtocol(protocols, kind, id)?.defaults ?? { baseUrl: '', model: defaultModelByKind[kind], voice: '', options: undefined };
}

function emptyFormFor(kind: GatewayKind, protocols: GatewayProtocol[]): FormState {
  const desired = kind === 'llm' ? 'openai_compatible' : 'custom_http';
  const proto = findProtocol(protocols, kind, desired) ?? { id: kind === 'llm' ? 'openai_compatible' : 'custom_http', defaults: { baseUrl: '', model: '', voice: '', options: undefined } };
  const defaults = proto.defaults;
  return {
    kind, name: '', provider: proto.id,
    baseUrl: defaults.baseUrl,
    apiKey: '',
    model: defaults.model || defaultModelByKind[kind],
    visionModel: '', voice: '', options: { ...(defaults.options ?? {}) }, isDefault: true
  };
}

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
  const [protocols, setProtocols] = useState<GatewayProtocol[]>(fallbackProtocols);
  const [loading, setLoading] = useState(true);
  const dialogRef = useDialogA11y<HTMLDivElement>(() => onClose?.());
  const confirmDialog = useConfirmDialog();
  const { ask: confirmAsk, dialog: confirmDialogEl } = confirmDialog;
  const [error, setError] = useState('');
  const [form, setForm] = useState<FormState | null>(null);
  const [editing, setEditing] = useState<{ kind: GatewayKind; name: string; version: number } | null>(null);
  const [testing, setTesting] = useState<string | null>(null);
  const [testResult, setTestResult] = useState<Record<string, GatewayTestResult>>({});

  const load = useCallback(async () => {
    setLoading(true);
    setError('');
    try {
      // 协议目录与网关列表并行加载：目录失败时保留内置兜底副本，不阻断网关列表展示。
      const [gws, catalog] = await Promise.all([
        listGateways(identity, undefined, scope),
        listGatewayCatalog(identity).catch(() => [] as GatewayProtocol[])
      ]);
      setGateways(gws);
      if (catalog.length > 0) setProtocols(catalog);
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

  const protocolsFor = (kind: GatewayKind): GatewayProtocol[] => protocols.filter((p) => p.kind === kind);

  const protocolLabelOf = (kind: GatewayKind, id: string): string => {
    const desc = protocols.find((p) => p.kind === kind && p.id === id);
    return desc ? t(desc.labelKey) : id;
  };

  const protocolHintOf = (kind: GatewayKind, id: string): string => {
    const desc = protocols.find((p) => p.kind === kind && p.id === id) ?? findProtocol(protocols, kind, id);
    return desc?.hintKey ? t(desc.hintKey) : '';
  };

  // 切换协议时联动预填默认地址与模型；用户自定义过的地址/模型不覆盖。
  const selectProtocol = (kind: GatewayKind, protocolId: string) => {
    setForm((f) => {
      if (!f) return f;
      const currentBase = f.baseUrl.trim().replace(/\/+$/, '');
      const currentModel = f.model.trim();
      const knownBases = new Set(['', ...protocolsFor(kind).map((p) => p.defaults.baseUrl.trim().replace(/\/+$/, '')).filter(Boolean)]);
      const knownModels = new Set(['', ...protocolsFor(kind).map((p) => p.defaults.model.trim()).filter(Boolean), defaultModelByKind[kind]]);
      const next = { ...f, provider: protocolId };
      const def = protocolDefaults(protocols, kind, protocolId);
      if (def.baseUrl && knownBases.has(currentBase)) next.baseUrl = def.baseUrl;
      if (def.model && knownModels.has(currentModel)) next.model = def.model;
      // 切换协议时重置高级请求映射：custom_http 用目录下发的默认模板，其它协议清空。
      next.options = { ...(def.options ?? {}) };
      return next;
    });
  };

  const submit = async () => {
    if (!form) return;
    setError('');
    const options = form.provider === 'custom_http' ? form.options : undefined;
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
          options,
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
          options,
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

  const startEdit = (gw: ModelGateway) => {
    setEditing({ kind: gw.kind, name: gw.name, version: gw.version });
    const protocol = effectiveGatewayProtocol(gw);
    const defaultOptions = protocolDefaults(protocols, gw.kind, protocol).options ?? {};
    setForm({
      kind: gw.kind,
      name: gw.name,
      provider: protocol,
      baseUrl: gw.baseUrl,
      apiKey: '',
      model: gw.model,
      visionModel: gw.visionModel,
      voice: gw.voice,
      options: { ...defaultOptions, ...(gw.options ?? {}) },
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
    const options = protocolsFor(form.kind);
    const selectedKnown = options.some((p) => p.id === form.provider);
    const defaults = protocolDefaults(protocols, form.kind, form.provider);
    const isCustomHttp = form.provider === 'custom_http';
    const setOption = (patch: Partial<GatewayOptions>) => setForm((f) => f && ({ ...f, options: { ...f.options, ...patch } }));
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
                const kind = e.target.value as GatewayKind;
                setForm((f) => {
                  if (!f) return f;
                  const fresh = emptyFormFor(kind, protocols);
                  return { ...fresh, name: f.name, apiKey: f.apiKey, isDefault: f.isDefault };
                });
              }}
            >
              <option value="tts">{t('gateway.kindTtsFull')}</option>
              <option value="asr">{t('gateway.kindAsrFull')}</option>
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
            <select value={form.provider} onChange={(e) => selectProtocol(form.kind, e.target.value)}>
              {!selectedKnown && <option value={form.provider}>{protocolLabelOf(form.kind, form.provider)}</option>}
              {options.map((p) => (
                <option key={`${p.kind}:${p.id}`} value={p.id}>{protocolLabelOf(p.kind, p.id)}</option>
              ))}
            </select>
            <span className="form-hint">{protocolHintOf(form.kind, form.provider)}</span>
          </label>
          <label>
            {t('gateway.baseUrlLabel')}
            <input
              value={form.baseUrl}
              placeholder={defaults.baseUrl || 'https://api.example.com'}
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
              placeholder={defaults.model || defaultModelByKind[form.kind]}
              onChange={(e) => setForm((f) => f && { ...f, model: e.target.value })}
              required
            />
          </label>
        </div>
        {form.kind !== 'asr' && (
          <div className="form-row">
            {form.kind === 'tts' ? (
              <label>
                {t('gateway.voiceLabel')}
                <input
                  value={form.voice}
                  placeholder={t('gateway.voicePlaceholder')}
                  onChange={(e) => setForm((f) => f && { ...f, voice: e.target.value })}
                />
                {gatewaySupportsVoiceClone({
                  kind: form.kind,
                  provider: form.provider,
                  baseUrl: form.baseUrl,
                  capabilities: protocols.find((p) => p.kind === form.kind && p.id === form.provider)?.capabilities
                }) && (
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
        )}
        {isCustomHttp && (
          <div className="custom-http-section">
            <p className="form-hint">{t('gateway.customSection')}</p>
            <div className="form-row">
              <label>
                {t('gateway.customMethodLabel')}
                <select value={form.options.method ?? 'POST'} onChange={(e) => setOption({ method: e.target.value })}>
                  <option value="POST">POST</option>
                  <option value="PUT">PUT</option>
                  <option value="PATCH">PATCH</option>
                  <option value="GET">GET</option>
                </select>
              </label>
              <label>
                {t('gateway.customPathLabel')}
                <input
                  value={form.options.path ?? ''}
                  placeholder={t('gateway.customPathPlaceholder')}
                  onChange={(e) => setOption({ path: e.target.value })}
                  required
                />
              </label>
            </div>
            <div className="form-row">
              <label>
                {t('gateway.customRequestFormatLabel')}
                <select value={form.options.requestFormat ?? 'json'} onChange={(e) => setOption({ requestFormat: e.target.value })}>
                  <option value="json">{t('gateway.customFormatJson')}</option>
                  {form.kind === 'asr' && <option value="multipart">{t('gateway.customFormatMultipart')}</option>}
                </select>
              </label>
              <label>
                {t('gateway.customResponseTypeLabel')}
                <select
                  value={form.options.responseType ?? (form.kind === 'tts' ? 'binary' : 'json_text')}
                  onChange={(e) => setOption({ responseType: e.target.value })}
                >
                  {form.kind === 'tts' ? (
                    <>
                      <option value="binary">{t('gateway.customRespBinary')}</option>
                      <option value="json_base64">{t('gateway.customRespBase64')}</option>
                      <option value="json_url">{t('gateway.customRespUrl')}</option>
                    </>
                  ) : (
                    <option value="json_text">{t('gateway.customRespText')}</option>
                  )}
                </select>
              </label>
            </div>
            <div className="form-row">
              <label>
                {t('gateway.customResponsePathLabel')}
                <input
                  value={form.options.responsePath ?? ''}
                  placeholder={t('gateway.customResponsePathPlaceholder')}
                  onChange={(e) => setOption({ responsePath: e.target.value })}
                  required={form.kind === 'asr' || form.options.responseType === 'json_base64' || form.options.responseType === 'json_url'}
                />
              </label>
              <label>
                {t('gateway.customTimeoutLabel')}
                <input
                  type="number"
                  min={1}
                  max={300}
                  value={form.options.timeoutSeconds ?? ''}
                  placeholder="60"
                  onChange={(e) => setOption({ timeoutSeconds: e.target.value ? Number(e.target.value) : undefined })}
                />
              </label>
            </div>
            {form.kind === 'asr' && (form.options.requestFormat ?? 'multipart') === 'multipart' && (
              <div className="form-row">
                <label>
                  {t('gateway.customFileFieldLabel')}
                  <input
                    value={form.options.fileField ?? 'file'}
                    placeholder="file"
                    onChange={(e) => setOption({ fileField: e.target.value })}
                  />
                </label>
              </div>
            )}
            <label className="field-label">
              {t('gateway.customTemplateLabel')}
              <textarea
                rows={3}
                spellCheck={false}
                value={form.options.requestTemplate ?? ''}
                onChange={(e) => setOption({ requestTemplate: e.target.value })}
                required
              />
              <span className="form-hint">
                {form.kind === 'tts' ? t('gateway.customTemplateHintTts') : t('gateway.customTemplateHintAsr')}
              </span>
            </label>
            {form.kind === 'tts' && (
              <div className="custom-http-section">
                <p className="form-hint">{t('gateway.customCloneTitle')}</p>
                <div className="form-row">
                  <label>
                    {t('gateway.customClonePathLabel')}
                    <input
                      value={form.options.clonePath ?? ''}
                      placeholder={t('gateway.customClonePathPlaceholder')}
                      onChange={(e) => setOption({ clonePath: e.target.value || undefined })}
                    />
                  </label>
                  <label>
                    {t('gateway.customCloneMethodLabel')}
                    <select value={form.options.cloneMethod ?? 'POST'} onChange={(e) => setOption({ cloneMethod: e.target.value })}>
                      <option value="POST">POST</option>
                      <option value="PUT">PUT</option>
                      <option value="PATCH">PATCH</option>
                    </select>
                  </label>
                </div>
                <div className="form-row">
                  <label>
                    {t('gateway.customCloneResponsePathLabel')}
                    <input
                      value={form.options.cloneResponsePath ?? ''}
                      placeholder={t('gateway.customCloneResponsePathPlaceholder')}
                      onChange={(e) => setOption({ cloneResponsePath: e.target.value || undefined })}
                    />
                  </label>
                  <label>
                    {t('gateway.customCloneFileFieldLabel')}
                    <input
                      value={form.options.cloneFileField ?? 'file'}
                      placeholder="file"
                      onChange={(e) => setOption({ cloneFileField: e.target.value || undefined })}
                    />
                  </label>
                </div>
                {form.options.clonePath && (
                  <label className="field-label">
                    {t('gateway.customCloneTemplateLabel')}
                    <textarea
                      rows={2}
                      spellCheck={false}
                      value={form.options.cloneRequestTemplate ?? ''}
                      placeholder='{"model":"{{model}}","customName":"{{name}}","text":"{{text}}"}'
                      onChange={(e) => setOption({ cloneRequestTemplate: e.target.value })}
                    />
                    <span className="form-hint">{t('gateway.customCloneTemplateHint')}</span>
                  </label>
                )}
              </div>
            )}
            <div className="form-row">
              <label>
                {t('gateway.customAuthHeaderLabel')}
                <input
                  value={form.options.authHeader ?? ''}
                  placeholder="Authorization"
                  onChange={(e) => setOption({ authHeader: e.target.value })}
                />
              </label>
              <label>
                {t('gateway.customAuthPrefixLabel')}
                <input
                  value={form.options.authPrefix ?? ''}
                  placeholder="Bearer "
                  onChange={(e) => setOption({ authPrefix: e.target.value })}
                />
              </label>
            </div>
          </div>
        )}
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
              const effProvider = effectiveGatewayProtocol(gw);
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
                    <span className={`kind-tag ${gw.kind}`}>{t(kindTagKey(gw.kind))}</span>
                    {gw.kind === 'tts' && (
                      <span className={`clone-cap-tag ${cloneCapable ? 'yes' : 'no'}`}>
                        {cloneCapable ? t('gateway.cloneSupported') : t('gateway.cloneUnsupported')}
                      </span>
                    )}
                    {gw.kind === 'asr' && (
                      <span className="clone-cap-tag yes">{t('gateway.transcribeSupported')}</span>
                    )}
                    {shared && <span className="shared-tag">{t('gateway.sharedFromPlatform')}</span>}
                    {gw.isDefault && <span className="default-tag">{t('gateway.default')}</span>}
                    <span className={`health-tag ${health}`}>{t(`gateway.health${healthKeySuffix[health]}`)}</span>
                    <small>
                      {gw.baseUrl} · {gw.model}
                      {gw.kind === 'llm' && gw.visionModel ? ` · ${gw.visionModel}` : ''}
                    </small>
                    <small>
                      {t('gateway.providerLabel')}: {protocolLabelOf(gw.kind, effProvider)}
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
                          : result.ok && gw.kind === 'asr'
                            ? ` · ${t('gateway.transcribeSupported')}`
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
                setForm(emptyFormFor('tts', protocols));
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
