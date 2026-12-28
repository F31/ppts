import { useCallback, useEffect, useState } from 'react';
import {
  createGateway,
  deleteGateway,
  listGatewayCatalog,
  listGatewaysDetailed,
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
} from '../api';
import { describeApiError } from '../apiError';
import { defaultGatewayModelByKind, fallbackProtocols } from '../gatewayProtocols';
import { useI18n } from '../i18n';
import {
  effectiveGatewayProtocol,
  gatewayKey,
  inheritedOnly,
  isPlatformShared,
  serviceKeySuffix,
  serviceState
} from '../gatewayState';
import { probeResultText } from '../gatewayProbeError';
import { Icon } from './Icon';
import { GatewayCard } from './modelGateway/GatewayCard';
import './modelGateway/modelGateway.css';
import { CustomHttpFields } from './modelGateway/CustomHttpFields';
import type { GatewayFormState } from './modelGateway/types';
import { useConfirmDialog } from './ConfirmDialog';

type FormState = GatewayFormState;

type EditTarget = { kind: GatewayKind; name: string; version: number };

type Props = {
  identity: ClientIdentity;
  kindFilter: 'llm' | 'voice';
  onCountChange?: (count: number) => void;
};


function findProtocol(protocols: GatewayProtocol[], kind: GatewayKind, id: string): GatewayProtocol | undefined {
  const fallbackId = kind === 'llm' ? 'openai_compatible' : 'custom_http';
  return protocols.find((p) => p.kind === kind && p.id === id)
    ?? protocols.find((p) => p.kind === kind && p.id === fallbackId)
    ?? protocols.find((p) => p.kind === kind);
}

function protocolDefaults(protocols: GatewayProtocol[], kind: GatewayKind, id: string): GatewayProtocol['defaults'] {
  return findProtocol(protocols, kind, id)?.defaults ?? { baseUrl: '', model: defaultGatewayModelByKind[kind], voice: '', options: undefined };
}

function emptyFormFor(kind: GatewayKind, protocols: GatewayProtocol[]): FormState {
  const desired = kind === 'llm' ? 'openai_compatible' : 'custom_http';
  const proto = findProtocol(protocols, kind, desired) ?? { id: desired, defaults: { baseUrl: '', model: '', voice: '', options: undefined } };
  const defaults = proto.defaults;
  return {
    kind,
    name: '',
    provider: proto.id,
    baseUrl: defaults.baseUrl,
    apiKey: '',
    model: defaults.model || defaultGatewayModelByKind[kind],
    visionModel: '',
    voice: '',
    options: { ...(defaults.options ?? {}) },
    isDefault: true,
    enabled: true
  };
}

export function ModelGatewayManager({ identity, kindFilter, onCountChange }: Props) {
  const { t } = useI18n();
  const [scope, setScope] = useState<GatewayScope>('tenant');
  const effectiveScope: GatewayScope = identity.operator ? scope : 'tenant';

  const [gateways, setGateways] = useState<ModelGateway[]>([]);
  const [effectiveDefaults, setEffectiveDefaults] = useState<Record<string, { name: string; source: 'tenant' | 'platform' } | null>>({});
  const [protocols, setProtocols] = useState<GatewayProtocol[]>(fallbackProtocols);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [search, setSearch] = useState('');

  const [mode, setMode] = useState<'list' | 'add' | 'edit'>('list');
  const [editingTarget, setEditingTarget] = useState<EditTarget | null>(null);
  const [form, setForm] = useState<FormState | null>(null);
  const [formError, setFormError] = useState('');
  const [saving, setSaving] = useState(false);
  const [formTestRunning, setFormTestRunning] = useState(false);
  const [formTestResult, setFormTestResult] = useState<GatewayTestResult | null>(null);

  const [testing, setTesting] = useState<string | null>(null);
  const [testResult, setTestResult] = useState<Record<string, GatewayTestResult>>({});
  const confirmDialog = useConfirmDialog();
  const { ask: confirmAsk, dialog: confirmDialogEl } = confirmDialog;

  const matchesFilter = useCallback(
    (kind: GatewayKind) => kindFilter === 'voice' ? (kind === 'tts' || kind === 'asr') : kind === kindFilter,
    [kindFilter]
  );

  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    setError('');
    try {
      const [overview, catalog] = await Promise.all([
        listGatewaysDetailed(identity, undefined, effectiveScope),
        listGatewayCatalog(identity).catch(() => [] as GatewayProtocol[])
      ]);
      setGateways(overview.gateways);
      setEffectiveDefaults(overview.effectiveDefaults ?? {});
      if (catalog.length > 0) setProtocols(catalog);
    } catch (err) {
      const msg = err instanceof Error ? err.message : '';
      setError(msg.includes('feature_disabled') || msg.includes('model gateway disabled') ? t('gateway.featureDisabled') : describeApiError(err, t('gateway.errLoad'), t));
    } finally {
      if (!silent) setLoading(false);
    }
  }, [identity, effectiveScope, t]);

  useEffect(() => {
    void load();
  }, [load]);

  const protocolsFor = (kind: GatewayKind) => protocols.filter((p) => p.kind === kind);
  const protocolLabelOf = (kind: GatewayKind, id: string) => {
    const desc = protocols.find((p) => p.kind === kind && p.id === id);
    return desc ? t(desc.labelKey) : id;
  };
  const protocolHintOf = (kind: GatewayKind, id: string) => {
    const desc = protocols.find((p) => p.kind === kind && p.id === id) ?? findProtocol(protocols, kind, id);
    return desc?.hintKey ? t(desc.hintKey) : '';
  };

  const selectProtocol = (kind: GatewayKind, protocolId: string) => {
    setForm((current) => {
      if (!current) return current;
      const currentBase = current.baseUrl.trim().replace(/\/+$/, '');
      const currentModel = current.model.trim();
      const knownBases = new Set(['', ...protocolsFor(kind).map((p) => p.defaults.baseUrl.trim().replace(/\/+$/, '')).filter(Boolean)]);
      const knownModels = new Set(['', ...protocolsFor(kind).map((p) => p.defaults.model.trim()).filter(Boolean), defaultGatewayModelByKind[kind]]);
      const def = protocolDefaults(protocols, kind, protocolId);
      const next = { ...current, provider: protocolId };
      if (def.baseUrl && knownBases.has(currentBase)) next.baseUrl = def.baseUrl;
      if (def.model && knownModels.has(currentModel)) next.model = def.model;
      next.options = { ...(def.options ?? {}) };
      return next;
    });
  };

  const closeForm = () => {
    if (saving || formTestRunning) return;
    setMode('list');
    setForm(null);
    setEditingTarget(null);
    setFormError('');
    setFormTestResult(null);
  };

  const startAdd = () => {
    const kind: GatewayKind = kindFilter === 'llm' ? 'llm' : 'tts';
    setError('');
    setFormError('');
    setFormTestResult(null);
    setEditingTarget(null);
    setForm(emptyFormFor(kind, protocols));
    setMode('add');
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  const startEdit = (gw: ModelGateway) => {
    setError('');
    setFormError('');
    setFormTestResult(null);
    setEditingTarget({ kind: gw.kind, name: gw.name, version: gw.version });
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
      isDefault: gw.isDefault,
      enabled: gw.enabled
    });
    setMode('edit');
    window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  const submitForm = async (testAfter: boolean) => {
    if (!form) return;
    setFormError('');
    if (form.isDefault && !form.enabled) {
      setFormError(t('gateway.enableBeforeDefault'));
      return;
    }
    const options = form.provider === 'custom_http' ? form.options : undefined;
    setSaving(true);
    let saved: ModelGateway | null = null;
    try {
      if (editingTarget) {
        saved = await updateGateway(identity, editingTarget.name, {
          kind: form.kind,
          originalKind: editingTarget.kind,
          version: editingTarget.version,
          provider: form.provider || undefined,
          baseUrl: form.baseUrl,
          apiKey: form.apiKey,
          model: form.model,
          visionModel: form.kind === 'llm' ? form.visionModel || undefined : undefined,
          voice: form.kind === 'tts' ? form.voice || undefined : undefined,
          options,
          isDefault: form.isDefault,
          enabled: form.enabled
        }, effectiveScope);
      } else {
        saved = await createGateway(identity, {
          kind: form.kind,
          name: form.name || 'gateway',
          provider: form.provider || undefined,
          baseUrl: form.baseUrl,
          apiKey: form.apiKey,
          model: form.model,
          visionModel: form.kind === 'llm' ? form.visionModel || undefined : undefined,
          voice: form.kind === 'tts' ? form.voice || undefined : undefined,
          options,
          isDefault: form.isDefault,
          enabled: form.enabled
        }, effectiveScope);
      }
      await load(true);
      setSaving(false);
      if (!testAfter) {
        setMode('list');
        setForm(null);
        setEditingTarget(null);
        setFormTestResult(null);
        setNotice(t('models.saveSuccess'));
        return;
      }
    } catch (err) {
      setFormError(describeApiError(err, t('gateway.errSave'), t));
      setSaving(false);
      return;
    }

    if (!saved) {
      setSaving(false);
      return;
    }
    setEditingTarget({ kind: saved.kind, name: saved.name, version: saved.version });
    setMode('edit');
    setForm((current) => current ? { ...current, kind: saved.kind, name: saved.name, apiKey: '' } : current);
    setFormTestRunning(true);
    try {
      const result = await testGateway(identity, saved.name, saved.kind, effectiveScope, isPlatformShared(saved) ? 'platform' : undefined);
      setFormTestResult(result);
      setTestResult((current) => ({ ...current, [gatewayKey(saved!)]: result }));
    } catch (err) {
      const result: GatewayTestResult = { ok: false, latencyMs: 0, error: describeApiError(err, t('gateway.errTest'), t) };
      setFormTestResult(result);
      setTestResult((current) => ({ ...current, [gatewayKey(saved!)]: result }));
    } finally {
      setFormTestRunning(false);
      void load(true);
    }
  };

  const runTest = async (gw: ModelGateway) => {
    const key = gatewayKey(gw);
    setTesting(key);
    try {
      const result = await testGateway(identity, gw.name, gw.kind, effectiveScope, isPlatformShared(gw) ? 'platform' : undefined);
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

  const toggleEnabled = async (gw: ModelGateway) => {
    setError('');
    try {
      await updateGateway(identity, gw.name, { kind: gw.kind, version: gw.version, enabled: !gw.enabled }, effectiveScope);
      await load(true);
    } catch (err) {
      setError(describeApiError(err, t('gateway.errSave'), t));
    }
  };

  const remove = async (gw: ModelGateway) => {
    const ok = await confirmAsk({ kind: 'confirm', titleKey: 'gateway.deleteTitle', messageKey: gw.isDefault ? 'gateway.deleteDefaultConfirm' : 'gateway.deleteConfirm', messageValues: { name: gw.name, kind: gw.kind }, confirmKey: 'common.delete', danger: true });
    if (!ok) return;
    setError('');
    try {
      const res = await deleteGateway(identity, gw.name, gw.kind, effectiveScope);
      await load(true);
      setNotice(res.replacementDefault
        ? t('gateway.deletedWithReplacement', { name: res.replacementDefault })
        : res.fallbackToPlatform ? t('gateway.deletedFallbackPlatform') : t('models.deleteSuccess'));
    } catch (err) {
      setError(describeApiError(err, t('gateway.errDelete'), t));
    }
  };

  const makeDefault = async (gw: ModelGateway) => {
    setError('');
    try {
      await setDefaultGateway(identity, gw.name, gw.kind, effectiveScope);
      await load(true);
    } catch (err) {
      setError(describeApiError(err, t('gateway.errSetDefault'), t));
    }
  };

  const kindTotalCount = gateways.filter((gw) => matchesFilter(gw.kind)).length;
  useEffect(() => { onCountChange?.(kindTotalCount); }, [kindTotalCount, onCountChange]);

  if (mode !== 'list' && form) {
    const isEdit = mode === 'edit';
    const pageTitle = isEdit
      ? (form.kind === 'llm' ? t('models.editText') : t('models.editTts'))
      : (kindFilter === 'llm' ? t('gateway.newText') : t('gateway.newTts'));
    const tabTitle = kindFilter === 'llm' ? t('models.tabText') : t('models.tabTts');
    const isCustomHttp = form.provider === 'custom_http';
    const setOption = (patch: Partial<GatewayOptions>) => setForm((current) => current ? { ...current, options: { ...current.options, ...patch } } : current);
    const options = protocolsFor(form.kind);
    const selectedKnown = protocolsFor(form.kind).some((p) => p.id === form.provider);

    return (
      <div className="mg-form-page page-stack">
        <div className="mg-form-top">
          <button type="button" className="mg-back-btn" onClick={closeForm} disabled={saving || formTestRunning} aria-label={t('models.backToList')}>
            <Icon name="arrow-left" size={18} />
          </button>
          <div>
            <div className="mg-breadcrumb">
              <button type="button" onClick={closeForm}>{t('models.title')}</button>
              <span>/</span>
              <button type="button" onClick={closeForm}>{tabTitle}</button>
              <span>/</span>
              <strong>{isEdit ? t('common.edit') : t('models.newWord')}</strong>
            </div>
            <h2>{pageTitle}</h2>
            <p>{kindFilter === 'llm' ? t('models.tabTextHint') : t('models.tabTtsHint')}</p>
          </div>
        </div>

        {formError && <p className="form-error" role="alert">{formError}</p>}

        <form className="mg-form-layout" onSubmit={(e) => { e.preventDefault(); void submitForm((e.nativeEvent as SubmitEvent).submitter?.getAttribute('data-intent') === 'test'); }}>
          <div className="mg-form-sections">
            <section className="panel mg-section">
              <header className="mg-section-head">
                <h3>{t('models.basicInfo')}</h3>
                <span>{t('models.basicInfoSub')}</span>
              </header>
              <div className="mg-field-grid">
                <label className="field">
                  <span>{t('gateway.typeLabel')}</span>
                  {kindFilter === 'llm' ? (
                    <input value={t('gateway.kindLlmFull')} disabled readOnly />
                  ) : (
                    <select value={form.kind} disabled={!!editingTarget} onChange={(e) => {
                      const nextKind = e.target.value as GatewayKind;
                      setForm((current) => current ? { ...emptyFormFor(nextKind, protocols), name: current.name, apiKey: current.apiKey, isDefault: current.isDefault } : current);
                    }}>
                      {matchesFilter('tts') && <option value="tts">{t('gateway.kindTtsFull')}</option>}
                      {matchesFilter('asr') && <option value="asr">{t('gateway.kindAsrFull')}</option>}
                    </select>
                  )}
                </label>
                <label className="field">
                  <span>{t('gateway.nameLabel')}</span>
                  <input value={form.name} placeholder={t('gateway.namePlaceholder')} disabled={!!editingTarget} required onChange={(e) => setForm((c) => c ? { ...c, name: e.target.value } : c)} />
                  {editingTarget && <small className="field-hint">{t('gateway.immutableWhenEditing')}</small>}
                </label>
                <label className="field">
                  <span>{t('gateway.providerLabel')}</span>
                  <select value={form.provider} onChange={(e) => selectProtocol(form.kind, e.target.value)}>
                    {!selectedKnown && <option value={form.provider}>{protocolLabelOf(form.kind, form.provider)}</option>}
                    {options.map((p) => <option key={`${p.kind}:${p.id}`} value={p.id}>{protocolLabelOf(p.kind, p.id)}</option>)}
                  </select>
                  <small className="field-hint">{protocolHintOf(form.kind, form.provider)}</small>
                </label>
                <label className="field">
                  <span>{t('gateway.baseUrlLabel')}</span>
                  <input value={form.baseUrl} placeholder={protocolDefaults(protocols, form.kind, form.provider).baseUrl || 'https://api.example.com'} required onChange={(e) => setForm((c) => c ? { ...c, baseUrl: e.target.value } : c)} />
                </label>
                <label className="field">
                  <span>{t('gateway.apiKeyLabel')}</span>
                  <input type="password" value={form.apiKey} placeholder="sk-…" onChange={(e) => setForm((c) => c ? { ...c, apiKey: e.target.value } : c)} />
                </label>
                <label className="field">
                  <span>{t('gateway.modelLabel')}</span>
                  <input value={form.model} placeholder={protocolDefaults(protocols, form.kind, form.provider).model || defaultGatewayModelByKind[form.kind]} required onChange={(e) => setForm((c) => c ? { ...c, model: e.target.value } : c)} />
                </label>
                {form.kind === 'llm' ? (
                  <label className="field full">
                    <span>{t('gateway.visionLabel')}</span>
                    <input value={form.visionModel} placeholder="Qwen/Qwen3-VL-8B-Instruct" onChange={(e) => setForm((c) => c ? { ...c, visionModel: e.target.value } : c)} />
                    <small className="field-hint">{t('gateway.visionHint')}</small>
                  </label>
                ) : form.kind === 'tts' ? (
                  <label className="field full">
                    <span>{t('gateway.voiceLabel')}</span>
                    <input value={form.voice} placeholder={t('gateway.voicePlaceholder')} onChange={(e) => setForm((c) => c ? { ...c, voice: e.target.value } : c)} />
                  </label>
                ) : null}
              </div>
            </section>

            {isCustomHttp && <CustomHttpFields kind={form.kind} options={form.options} setOption={setOption} t={t} />}

            <section className="panel mg-section">
              <header className="mg-section-head"><h3>{t('models.defaultState')}</h3></header>
              <label className="mg-switch-row">
                <div>
                  <strong>{t('gateway.enabledLabel')}</strong>
                  <span>{t('gateway.enableBeforeDefault')}</span>
                </div>
                <input type="checkbox" data-field="gateway-enabled" checked={form.enabled} onChange={(e) => setForm((c) => c ? { ...c, enabled: e.target.checked } : c)} />
              </label>
              <label className="mg-switch-row">
                <div>
                  <strong>{t('gateway.setAsDefault')}</strong>
                  <span>{t('models.defaultSwitchHint')}</span>
                </div>
                <input type="checkbox" checked={form.isDefault} onChange={(e) => setForm((c) => c ? { ...c, isDefault: e.target.checked } : c)} />
              </label>
            </section>

            {formTestResult && (
              <section className={`mg-test-card ${formTestResult.ok ? 'ok' : 'fail'}`} role="status">
                <div className="mg-test-card-head">
                  <strong>{formTestResult.ok ? t('models.testOk') : t('models.testFail')}</strong>
                  <span>{formTestResult.ok ? `${formTestResult.latencyMs} ms` : ''}</span>
                </div>
                <p>{probeResultText(formTestResult, t)}</p>
                {!formTestResult.ok && formTestResult.error && (
                  <details className="test-detail">
                    <summary>{t('gateway.testFailDetail')}</summary>
                    <code>{formTestResult.error}</code>
                  </details>
                )}
              </section>
            )}

            <div className="mg-form-actions">
              <button type="button" className="button-ghost" data-action="cancel-gateway-form" onClick={closeForm} disabled={saving || formTestRunning}>{t('common.cancel')}</button>
              <button type="submit" data-intent="test" className="button-ghost mg-test-btn" disabled={saving || formTestRunning}>
                {formTestRunning ? t('gateway.testing') : t('gateway.test')}
              </button>
              <button type="submit" className="button-primary" data-action="save-gateway" disabled={saving || formTestRunning}>
                {saving ? t('common.saving') : isEdit ? t('gateway.saveEdit') : t('gateway.save')}
              </button>
            </div>
          </div>
        </form>
        {confirmDialogEl}
      </div>
    );
  }

  const ttsState = serviceState(gateways, 'tts', testResult);
  const ttsInheritedOnly = inheritedOnly(gateways, 'tts');
  const q = search.trim().toLowerCase();
  const visible = gateways.filter((gw) => matchesFilter(gw.kind) && (!q || `${gw.name} ${gw.model} ${gw.baseUrl} ${gw.provider}`.toLowerCase().includes(q)));
  const allKindVisibleCount = gateways.filter((gw) => matchesFilter(gw.kind)).length;

  return (
    <div className="mg-list-page page-stack">
      {error && <p className="form-error" role="alert">{error}</p>}
      {notice && <p className="floating-notice" role="status">{notice}</p>}

      {kindFilter === 'voice' && !loading && !error && (
        <div className={`service-banner ${ttsState}`} role="status">
          <strong>{t('gateway.serviceTitle')}</strong>
          <span>{ttsInheritedOnly ? t('gateway.serviceInherited') : t(`gateway.service${serviceKeySuffix[ttsState]}`)}</span>
        </div>
      )}

      {!loading && !error && (
        <p className="cell-sub gateway-effective-line" data-testid="gateway-effective-default">
          {t('gateway.effectiveLabel')}：
          {kindFilter === 'llm' ? (
            effectiveDefaults.llm ? `${effectiveDefaults.llm.name}（${effectiveDefaults.llm.source === 'platform' ? t('gateway.effectiveSourcePlatform') : t('gateway.effectiveSourceTenant')}）` : t('gateway.noEffectiveDefault')
          ) : (
            <>
              {t('gateway.kindTts')}：{effectiveDefaults.tts ? `${effectiveDefaults.tts.name}（${effectiveDefaults.tts.source === 'platform' ? t('gateway.effectiveSourcePlatform') : t('gateway.effectiveSourceTenant')}）` : t('gateway.noEffectiveDefault')}
              {' · '}
              {t('gateway.kindAsr')}：{effectiveDefaults.asr ? `${effectiveDefaults.asr.name}（${effectiveDefaults.asr.source === 'platform' ? t('gateway.effectiveSourcePlatform') : t('gateway.effectiveSourceTenant')}）` : t('gateway.noEffectiveDefault')}
            </>
          )}
        </p>
      )}

      <section className="crud-toolbar">
        <div className="crud-summary">
          <strong>{kindFilter === 'llm' ? t('models.tabText') : t('models.tabTts')}</strong>
          <span>{kindFilter === 'llm' ? t('models.tabTextHint') : t('models.tabTtsHint')}</span>
        </div>
        <div className="crud-toolbar-actions">
          <label className="p-search-box">
            <Icon name="search" size={15} />
            <input type="search" value={search} placeholder={kindFilter === 'llm' ? t('models.searchText') : t('models.searchTts')} aria-label={kindFilter === 'llm' ? t('models.searchText') : t('models.searchTts')} onChange={(e) => setSearch(e.target.value)} />
          </label>
          {identity.operator && (
            <label className="mg-scope">
              <span>{t('gateway.scopeLabel')}</span>
              <select value={effectiveScope} disabled={saving || !!testing} onChange={(e) => { setMode('list'); setForm(null); setEditingTarget(null); setScope(e.target.value as GatewayScope); }}>
                <option value="tenant">{t('gateway.scopeTenant')}</option>
                <option value="platform">{t('gateway.scopePlatform')}</option>
              </select>
            </label>
          )}
          <button type="button" className="button-primary" data-action="add-gateway" onClick={startAdd}>
            <Icon name="plus" size={15} />
            {kindFilter === 'llm' ? t('gateway.newText') : t('gateway.newTts')}
          </button>
        </div>
      </section>

      {loading ? (
        <p className="empty-state">{t('common.loading')}</p>
      ) : visible.length === 0 ? (
        <div className="mg-empty panel">
          <p>{allKindVisibleCount === 0 ? t('gateway.empty') : t('models.noResults')}</p>
          {q && <button type="button" className="button-ghost" onClick={() => setSearch('')}>{t('models.clearSearch')}</button>}
        </div>
      ) : (
        <div className="mg-list">
          {visible.map((gw) => (
            <GatewayCard
              key={gatewayKey(gw)}
              gw={gw}
              result={testResult[gatewayKey(gw)]}
              testing={testing === gatewayKey(gw)}
              protocolLabel={protocolLabelOf(gw.kind, effectiveGatewayProtocol(gw))}
              t={t}
              runTest={runTest}
              startEdit={startEdit}
              makeDefault={makeDefault}
              toggleEnabled={toggleEnabled}
              remove={remove}
            />
          ))}
        </div>
      )}
      {confirmDialogEl}
    </div>
  );
}
