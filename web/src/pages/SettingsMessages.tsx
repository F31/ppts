import { useCallback, useEffect, useState } from 'react';
import {
  getMessageChannels,
  saveEmailChannel,
  saveSmsChannel,
  testEmailChannel,
  type ClientIdentity,
  type MessageChannels
} from '../api';
import { describeApiError } from '../apiError';
import { useI18n } from '../i18n';
import { Icon } from '../components/Icon';

type Tab = 'email' | 'sms';
type Scope = 'tenant' | 'platform';

// SettingsMessages 是「消息服务」设置页：发件箱服务配置 + 短信网关配置两个 Tab。
// 发件箱配置可选平台默认（仅运营商），用于新用户注册/验证邮件兜底。
export function SettingsMessages({ identity }: { identity: ClientIdentity }) {
  const { t } = useI18n();
  const [tab, setTab] = useState<Tab>('email');
  const [channels, setChannels] = useState<MessageChannels | null>(null);
  const [loadError, setLoadError] = useState('');

  const load = useCallback(async () => {
    setLoadError('');
    try {
      setChannels(await getMessageChannels(identity));
    } catch (err) {
      setLoadError(describeApiError(err, t('messages.loadFailed'), t));
    }
  }, [identity, t]);

  useEffect(() => {
    void load();
  }, [load]);

  return (
    <div className="page-stack msg-page">
      <section className="page-header-row">
        <div>
          <span className="eyebrow">{t('messages.eyebrow')}</span>
          <h1>{t('messages.title')}</h1>
          <small className="page-sub">{t('messages.subtitle')}</small>
        </div>
      </section>
      <div className="model-hub-tabs msg-tabs" role="tablist">
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'email'}
          className={tab === 'email' ? 'active' : ''}
          onClick={() => setTab('email')}
        >
          {t('messages.tabEmail')}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'sms'}
          className={tab === 'sms' ? 'active' : ''}
          onClick={() => setTab('sms')}
        >
          {t('messages.tabSms')}
        </button>
      </div>
      {loadError && <p className="form-error" role="alert">{loadError}</p>}
      {channels &&
        (tab === 'email' ? (
          <EmailChannel identity={identity} channels={channels} onSaved={load} />
        ) : (
          <SmsChannel identity={identity} channels={channels} onSaved={load} />
        ))}
    </div>
  );
}

function EmailChannel({
  identity,
  channels,
  onSaved
}: {
  identity: ClientIdentity;
  channels: MessageChannels;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const isOperator = channels.is_operator;
  const [scope, setScope] = useState<Scope>('tenant');
  const [enabled, setEnabled] = useState(false);
  const [host, setHost] = useState('');
  const [port, setPort] = useState('587');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [fromAddress, setFromAddress] = useState('');
  const [fromName, setFromName] = useState('');
  const [tlsMode, setTlsMode] = useState('starttls');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);
  const [testTo, setTestTo] = useState('');
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<{ ok: boolean; error?: string } | null>(null);

  // 作用域切换时把对应已保存配置填入表单（运营商可切到平台默认）。
  useEffect(() => {
    const cfg = scope === 'platform' ? channels.platform_email : channels.email;
    setEnabled(cfg?.enabled ?? false);
    setHost(cfg?.host ?? '');
    setPort(String(cfg?.port ?? 587));
    setUsername(cfg?.username ?? '');
    setPassword('');
    setFromAddress(cfg?.from_address ?? '');
    setFromName(cfg?.from_name ?? '');
    setTlsMode(cfg?.tls_mode || 'starttls');
    setSaved(false);
    setError('');
    setTestResult(null);
  }, [scope, channels]);

  const save = async () => {
    setSaving(true);
    setError('');
    setSaved(false);
    try {
      await saveEmailChannel(identity, {
        enabled,
        host,
        port: Number(port) || 0,
        username,
        from_address: fromAddress,
        from_name: fromName,
        tls_mode: tlsMode,
        password: password || undefined,
        platform_default: scope === 'platform'
      });
      setPassword('');
      setSaved(true);
      onSaved();
    } catch (err) {
      setError(describeApiError(err, t('messages.saveFailed'), t));
    } finally {
      setSaving(false);
    }
  };

  const sendTest = async () => {
    setTesting(true);
    setTestResult(null);
    try {
      const res = await testEmailChannel(identity, testTo.trim(), scope === 'platform');
      setTestResult(res);
    } catch (err) {
      setTestResult({ ok: false, error: describeApiError(err, t('messages.testFailed'), t) });
    } finally {
      setTesting(false);
    }
  };

  const current = scope === 'platform' ? channels.platform_email : channels.email;

  return (
    <section className="panel msg-card">
      <header className="msg-card-head"><Icon name="mail" size={17} /><h2>{t('messages.tabEmail')}</h2></header>
      {isOperator && (
        <div className="field">
          <span className="field-label">{t('messages.scope')}</span>
          <div className="radio-row">
            <label>
              <input type="radio" checked={scope === 'tenant'} onChange={() => setScope('tenant')} /> {t('messages.scopeTenant')}
            </label>
            <label>
              <input type="radio" checked={scope === 'platform'} onChange={() => setScope('platform')} /> {t('messages.scopePlatform')}
            </label>
          </div>
          {scope === 'platform' && <small className="field-hint">{t('messages.scopePlatformHint')}</small>}
        </div>
      )}
      <label className="checkbox-row">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.currentTarget.checked)} /> {t('messages.enabled')}
      </label>
      <div className="field-grid">
        <label className="field">
          <span className="field-label">SMTP {t('messages.host')}</span>
          <input value={host} onChange={(e) => setHost(e.currentTarget.value)} placeholder="smtp.example.com" />
        </label>
        <label className="field">
          <span className="field-label">{t('messages.port')}</span>
          <input
            value={port}
            onChange={(e) => {
              const v = e.currentTarget.value;
              setPort(v);
              // 端口变化时自动匹配加密方式，避免 465+STARTTLS 这类不匹配（126/163 常见坑）。
              const n = Number(v);
              if (n === 465 || n === 994) setTlsMode('tls');
              else if (n === 587) setTlsMode('starttls');
              else if (n === 25) setTlsMode('none');
            }}
            placeholder="465 / 587"
          />
        </label>
        <label className="field">
          <span className="field-label">{t('messages.username')}</span>
          <input value={username} onChange={(e) => setUsername(e.currentTarget.value)} autoComplete="off" />
        </label>
        <label className="field">
          <span className="field-label">{t('messages.password')}</span>
          <input
            type="password"
            value={password}
            autoComplete="new-password"
            placeholder={current?.has_password ? current.password_masked : ''}
            onChange={(e) => setPassword(e.currentTarget.value)}
          />
          <small className="field-hint">{t('messages.passwordHint')}</small>
        </label>
        <label className="field">
          <span className="field-label">{t('messages.fromName')}</span>
          <input value={fromName} onChange={(e) => setFromName(e.currentTarget.value)} placeholder="PPTS" />
        </label>
        <label className="field">
          <span className="field-label">{t('messages.fromAddress')}</span>
          <input value={fromAddress} onChange={(e) => setFromAddress(e.currentTarget.value)} placeholder="no-reply@example.com" />
        </label>
        <label className="field">
          <span className="field-label">{t('messages.tlsMode')}</span>
          <select
            value={tlsMode}
            onChange={(e) => {
              const v = e.currentTarget.value;
              setTlsMode(v);
              // 加密方式 ↔ 端口联动：切换加密方式时同步到该方式的常用端口。
              if (v === 'tls') setPort('465');
              else if (v === 'starttls') setPort('587');
              else if (v === 'none') setPort('25');
            }}
          >
            <option value="starttls">STARTTLS (587)</option>
            <option value="tls">TLS (465)</option>
            <option value="none">None (25)</option>
          </select>
          <small className="field-hint">{t('messages.smtpHint')}</small>
        </label>
      </div>
      {error && <p className="form-error" role="alert">{error}</p>}
      {saved && <p className="form-success" role="status">{t('messages.saved')}</p>}
      <div className="actions-row">
        <button type="button" className="primary button-primary" disabled={saving} onClick={() => void save()}>
          {saving ? t('messages.saving') : t('messages.save')}
        </button>
      </div>

      <div className="msg-test-box">
        <div className="msg-test-head"><strong>{t('messages.testTitle')}</strong><small className="field-hint">{t('messages.testHint')}</small></div>
        <div className="actions-row msg-test-actions">
          <input value={testTo} placeholder={t('messages.testTo')} onChange={(e) => setTestTo(e.currentTarget.value)} />
          <button type="button" className="button-ghost" disabled={testing || !testTo.trim()} onClick={() => void sendTest()}>
            {testing ? t('messages.testing') : t('messages.test')}
          </button>
        </div>
        {testResult && (
          <div className={`mg-test-card ${testResult.ok ? 'ok' : 'fail'}`} role="status">
            {testResult.ok ? t('messages.testOk') : `${t('messages.testFail')}: ${testResult.error ?? ''}`}
          </div>
        )}
      </div>
    </section>
  );
}

function SmsChannel({
  identity,
  channels,
  onSaved
}: {
  identity: ClientIdentity;
  channels: MessageChannels;
  onSaved: () => void;
}) {
  const { t } = useI18n();
  const cfg = channels.sms;
  const [enabled, setEnabled] = useState(cfg?.enabled ?? false);
  const [provider, setProvider] = useState(cfg?.provider ?? '');
  const [endpoint, setEndpoint] = useState(cfg?.endpoint ?? '');
  const [signName, setSignName] = useState(cfg?.sign_name ?? '');
  const [templateCode, setTemplateCode] = useState(cfg?.template_code ?? '');
  const [accessKeyId, setAccessKeyId] = useState(cfg?.access_key_id ?? '');
  const [accessKeySecret, setAccessKeySecret] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [saved, setSaved] = useState(false);

  const save = async () => {
    setSaving(true);
    setError('');
    setSaved(false);
    try {
      await saveSmsChannel(identity, {
        enabled,
        provider,
        endpoint,
        sign_name: signName,
        template_code: templateCode,
        access_key_id: accessKeyId,
        access_key_secret: accessKeySecret || undefined
      });
      setAccessKeySecret('');
      setSaved(true);
      onSaved();
    } catch (err) {
      setError(describeApiError(err, t('messages.saveFailed'), t));
    } finally {
      setSaving(false);
    }
  };

  return (
    <section className="panel msg-card">
      <header className="msg-card-head"><Icon name="sliders" size={17} /><h2>{t('messages.tabSms')}</h2></header>
      <p className="notice msg-pending-note">{t('messages.smsPending')}</p>
      <label className="checkbox-row">
        <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.currentTarget.checked)} /> {t('messages.enabled')}
      </label>
      <div className="field-grid">
        <label className="field">
          <span className="field-label">{t('messages.provider')}</span>
          <input value={provider} onChange={(e) => setProvider(e.currentTarget.value)} placeholder="aliyun" />
        </label>
        <label className="field">
          <span className="field-label">{t('messages.endpoint')}</span>
          <input value={endpoint} onChange={(e) => setEndpoint(e.currentTarget.value)} placeholder="dysmsapi.aliyuncs.com" />
        </label>
        <label className="field">
          <span className="field-label">{t('messages.signName')}</span>
          <input value={signName} onChange={(e) => setSignName(e.currentTarget.value)} />
        </label>
        <label className="field">
          <span className="field-label">{t('messages.templateCode')}</span>
          <input value={templateCode} onChange={(e) => setTemplateCode(e.currentTarget.value)} />
        </label>
        <label className="field">
          <span className="field-label">{t('messages.accessKeyId')}</span>
          <input value={accessKeyId} onChange={(e) => setAccessKeyId(e.currentTarget.value)} autoComplete="off" />
        </label>
        <label className="field">
          <span className="field-label">{t('messages.accessKeySecret')}</span>
          <input
            type="password"
            value={accessKeySecret}
            autoComplete="new-password"
            placeholder={cfg?.has_secret ? cfg.secret_masked : ''}
            onChange={(e) => setAccessKeySecret(e.currentTarget.value)}
          />
          <small className="field-hint">{t('messages.passwordHint')}</small>
        </label>
      </div>
      {error && <p className="form-error" role="alert">{error}</p>}
      {saved && <p className="form-success" role="status">{t('messages.saved')}</p>}
      <div className="actions-row">
        <button type="button" className="primary button-primary" disabled={saving} onClick={() => void save()}>
          {saving ? t('messages.saving') : t('messages.save')}
        </button>
      </div>
    </section>
  );
}
