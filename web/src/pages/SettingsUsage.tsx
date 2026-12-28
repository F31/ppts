import { useCallback, useEffect, useState } from 'react';
import { getPolicy, getQuota, getStorageUsage, getUsage, type ClientIdentity } from '../api';
import { describeApiError, settle } from '../apiError';
import { useI18n } from '../i18n';
import { can } from '../permissions';
import { LoadFailure } from '../components/LoadFailure';
import { EmptyState } from '../components/EmptyState';
import type { Role, StorageUsage, TenantPolicy, TenantQuota, TenantUsage } from '../types';

function fmtBytes(bytes: number): string {
  const b = Number(bytes) || 0;
  if (b <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let value = b;
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit += 1;
  }
  return `${value.toFixed(value >= 100 ? 0 : 1)} ${units[unit]}`;
}

function fmtMinutes(seconds: number): string {
  const s = Number(seconds) || 0;
  return s <= 0 ? '0' : `${Math.round((s / 60) * 10) / 10}`;
}

function fmtMoney(value: number): string {
  return (Number(value) || 0).toFixed(2);
}

export function SettingsUsage({ identity, role }: { identity: ClientIdentity; role?: Role }) {
  const { t } = useI18n();
  const canViewSupplierCost = can(role, 'usage.supplierCost');
  const [quota, setQuota] = useState<TenantQuota | null>(null);
  const [usage, setUsage] = useState<TenantUsage | null>(null);
  const [storage, setStorage] = useState<StorageUsage | null>(null);
  const [policy, setPolicy] = useState<TenantPolicy | null>(null);
  const [loading, setLoading] = useState(true);
  const [coreError, setCoreError] = useState('');
  const [storageError, setStorageError] = useState('');
  const [policyError, setPolicyError] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    setCoreError('');
    setStorageError('');
    setPolicyError('');
    const month = new Date().toISOString().slice(0, 7);
    const [quotaRes, usageRes, storageRes, policyRes] = await Promise.all([
      settle(() => getQuota(identity)),
      settle(() => getUsage(identity, month)),
      settle(() => getStorageUsage(identity)),
      settle(() => getPolicy(identity))
    ]);
    setQuota(quotaRes.data);
    setUsage(usageRes.data);
    setStorage(storageRes.data);
    setPolicy(policyRes.data);
    if (quotaRes.error || usageRes.error) {
      setCoreError(describeApiError(quotaRes.error ?? usageRes.error, t('usage.loadFailed'), t));
    }
    if (storageRes.error) {
      setStorageError(describeApiError(storageRes.error, t('usage.storageFailed'), t));
    }
    if (policyRes.error) {
      setPolicyError(describeApiError(policyRes.error, t('usage.policyFailed'), t));
    }
    setLoading(false);
  }, [identity, t]);

  useEffect(() => {
    void load();
  }, [load]);

  if (loading) {
    return (
      <div className="page-stack">
        <p className="empty-state">{t('common.loading')}</p>
      </div>
    );
  }

  const quotaSeconds = Number(quota?.monthlySeconds ?? 0);
  const usedSeconds = Number(usage?.secondsUsed ?? 0);
  const ratioPct = quotaSeconds > 0 ? Math.min(100, Math.round((usedSeconds / quotaSeconds) * 100)) : null;
  const remainSeconds = Math.max(0, quotaSeconds - usedSeconds);
  const totalBytes = Number(storage?.totalBytes ?? 0);
  const storageParts = storage ? [
    { key: 'source', label: t('usage.catSource'), objects: Number(storage.sourceObjects) || 0, bytes: Number(storage.sourceBytes) || 0, cls: 'source' },
    { key: 'artifact', label: t('usage.catArtifact'), objects: Number(storage.artifactObjects) || 0, bytes: Number(storage.artifactBytes) || 0, cls: 'artifact' },
    { key: 'other', label: t('usage.catOther'), objects: Number(storage.otherObjects) || 0, bytes: Number(storage.otherBytes) || 0, cls: 'other' }
  ] : [];
  const maxPartBytes = Math.max(1, ...storageParts.map((p) => p.bytes));

  return (
    <div className="page-stack usage-page">
      <section className="page-header-row">
        <div>
          <span className="eyebrow">{t('usage.eyebrow')}</span>
          <h1>{t('usage.title')}</h1>
          <small className="page-sub">{t('usage.subtitle')}</small>
        </div>
        <div className="page-actions">
          <button type="button" className="button-ghost" onClick={() => void load()}>
            {t('common.refresh')}
          </button>
        </div>
      </section>

      {coreError && (
        <LoadFailure error={coreError} onRetry={() => void load()} retryLabel={t('common.retry')} />
      )}

      <section className="panel usage-quota-card">
        <div className="usage-quota-head">
          <div>
            <span className="eyebrow">{t('usage.used')} · {t('usage.monthlyQuota')}</span>
            <strong className="usage-quota-numbers">
              {usage ? t('usage.minutes', { n: fmtMinutes(usedSeconds) }) : '—'}
              <small> / {quota ? t('usage.minutes', { n: fmtMinutes(quotaSeconds) }) : t('common.none')}</small>
            </strong>
          </div>
          <span className={`badge ${ratioPct !== null && ratioPct >= 90 ? 'amber' : 'green'}`}>
            {ratioPct !== null ? `${ratioPct}%` : '—'}
          </span>
        </div>
        <div className="usage-meter" aria-label={t('usage.ratio')}>
          <i style={{ width: `${ratioPct ?? 0}%` }} />
        </div>
        <div className="usage-quota-foot">
          <span>{t('usage.remaining')}: <strong>{quota ? t('usage.minutes', { n: fmtMinutes(remainSeconds) }) : '—'}</strong></span>
          <span>{t('usage.maxConcurrent')}: <strong>{quota ? String(quota.maxConcurrentJobs ?? 0) : '—'}</strong></span>
        </div>
      </section>

      <div className="usage-bento-grid">
        <section className="panel">
          <header className="table-head">
            <h2>{t('usage.storageTitle')}</h2>
            {storage && <span className="usage-total-chip">{t('usage.total')}: {fmtBytes(storage.totalBytes)}</span>}
          </header>
          {storageError ? (
            <LoadFailure error={storageError} onRetry={() => void load()} retryLabel={t('common.retry')} />
          ) : !storage ? (
            <EmptyState message={t('usage.storageUnavailable')} />
          ) : (
            <div className="storage-breakdown">
              <div className="storage-stack-bar" aria-hidden="true">
                {totalBytes > 0 && storageParts.map((part) => (
                  <i key={part.key} className={part.cls} style={{ width: `${(part.bytes / totalBytes) * 100}%` }} />
                ))}
              </div>
              <div className="storage-cat-head"><span>{t('usage.colCategory')}</span><span>{t('usage.colBytes')}</span></div>
              <div className="storage-cat-list">
                {storageParts.map((part) => (
                  <div key={part.key} className="storage-cat-item">
                    <div className="storage-cat-top">
                      <span className={`storage-dot ${part.cls}`} />{part.label}
                      <strong>{fmtBytes(part.bytes)}</strong>
                    </div>
                    <div className="storage-cat-meta">{t('usage.colObjects')}: {part.objects}</div>
                    <div className="storage-mini-bar"><i className={part.cls} style={{ width: `${(part.bytes / maxPartBytes) * 100}%` }} /></div>
                  </div>
                ))}
              </div>
            </div>
          )}
        </section>

        <section className="panel">
          <header className="table-head"><h2>{t('usage.costTitle')}</h2></header>
          <div className="usage-cost-list">
            <div className="usage-cost-item">
              <span>{t('usage.userAmount')}</span>
              <strong>{usage ? `${usage.currency} ${fmtMoney(usage.userAmount)}` : '—'}</strong>
              <small>{t('usage.byPricing')}</small>
            </div>
            {canViewSupplierCost && (
              <div className="usage-cost-item">
                <span>{t('usage.supplierCost')}</span>
                <strong>{usage ? `${usage.currency} ${fmtMoney(usage.supplierCost)}` : '—'}</strong>
                <small>{t('usage.splitBilling')}</small>
              </div>
            )}
            <div className="usage-cost-item">
              <span>{t('usage.costUnits')}</span>
              <strong>{usage ? String(usage.costUnits ?? 0) : '—'}</strong>
              <small>{t('usage.monthlyUnits')}</small>
            </div>
          </div>
        </section>
      </div>

      <section className="panel">
        <header className="table-head"><h2>{t('usage.policyTitle')}</h2></header>
        {policyError ? (
          <LoadFailure error={policyError} onRetry={() => void load()} retryLabel={t('common.retry')} />
        ) : !policy ? (
          <EmptyState message={t('usage.policyUnavailable')} />
        ) : (
          <dl className="detail-grid policy-detail-grid">
            <div><dt>{t('usage.backend')}</dt><dd>{policy.storageBackend || t('usage.defaultBackend')}</dd></div>
            <div><dt>{t('usage.region')}</dt><dd>{policy.storageRegion || t('usage.notSet')}</dd></div>
            <div><dt>{t('usage.retention')}</dt><dd>{policy.sourceRetentionDays > 0 ? t('usage.days', { n: policy.sourceRetentionDays }) : t('usage.notSet')}</dd></div>
            <div><dt>{t('usage.transition')}</dt><dd>{policy.storageTransitionDays > 0 ? t('usage.days', { n: policy.storageTransitionDays }) : t('usage.notIssued')}</dd></div>
            <div><dt>{t('usage.expiration')}</dt><dd>{policy.storageExpirationDays > 0 ? t('usage.days', { n: policy.storageExpirationDays }) : t('usage.notIssued')}</dd></div>
            <div><dt>{t('usage.envelope')}</dt><dd>{policy.envelopeEncryption ? t('usage.enabled') : t('usage.disabled')}</dd></div>
            <div><dt>{t('usage.deleteSource')}</dt><dd>{policy.deleteSourceAfterDefault ? t('usage.defaultDelete') : t('usage.defaultKeep')}</dd></div>
          </dl>
        )}
      </section>
    </div>
  );
}
