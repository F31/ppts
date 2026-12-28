import { useCallback, useEffect, useState } from 'react';
import { ConnectError, listAuditArchives, listAuditEvents, type ClientIdentity } from './api';
import { useI18n } from './i18n';
import type { AuditArchiveFile, AuditEvent } from './types';
import { Icon } from './components/Icon';

type Props = {
  identity: ClientIdentity;
};

type AuditState = {
  loading: boolean;
  error: string;
  events: AuditEvent[];
  archives: AuditArchiveFile[];
};

const emptyState: AuditState = { loading: false, error: '', events: [], archives: [] };

function formatTime(unix: number, locale: string) {
  if (!unix) return '-';
  return new Date(unix * 1000).toLocaleString(locale, {
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false
  });
}

function actorLabel(event: AuditEvent) {
  const account = event.actorAccount || event.actorUser || 'system';
  return event.actorName ? `${account} - ${event.actorName}` : account;
}

function actionLabel(event: AuditEvent) {
  const target = event.resourceType ? `${event.resourceType}${event.resourceId ? `/${event.resourceId}` : ''}` : (event.resourceId || '-');
  return `${event.action} · ${target}`;
}

function formatSize(bytes: number) {
  const b = Number(bytes) || 0;
  if (b < 1024) return `${b} B`;
  if (b < 1024 * 1024) return `${(b / 1024).toFixed(1)} KiB`;
  return `${(b / 1024 / 1024).toFixed(1)} MiB`;
}

export function AuditPanel({ identity }: Props) {
  const { t, lang } = useI18n();
  const locale = lang === 'zh' ? 'zh-CN' : 'en-US';
  const [action, setAction] = useState('');
  const [resourceType, setResourceType] = useState('');
  const [sinceHours, setSinceHours] = useState('24');
  const [state, setState] = useState<AuditState>({ ...emptyState, loading: true });

  const load = useCallback(async () => {
    setState((current) => ({ ...current, loading: true, error: '' }));
    try {
      const hours = Number.parseInt(sinceHours, 10);
      const sinceUnix = Number.isFinite(hours) && hours > 0 ? Math.floor(Date.now() / 1000) - hours * 3600 : 0;
      const [events, archives] = await Promise.all([
        listAuditEvents(identity, { action, resourceType, sinceUnix, pageSize: 50 }),
        listAuditArchives(identity, 20)
      ]);
      setState({ loading: false, error: '', events, archives });
    } catch (error) {
      const denied = error instanceof ConnectError && error.code === 'permission_denied';
      setState({
        loading: false,
        error: denied ? t('audit.denied') : error instanceof Error ? error.message : t('audit.loadFailed'),
        events: [],
        archives: []
      });
    }
  }, [identity, action, resourceType, sinceHours, t]);

  // 筛选条件变化即自动重查（文本输入防抖 300ms）。
  // A26：此前筛选只改本地 state、必须另点"刷新"才生效，观感上像"筛选已应用"的假交互。
  useEffect(() => {
    const timer = window.setTimeout(() => {
      void load();
    }, 300);
    return () => window.clearTimeout(timer);
  }, [load]);

  return (
    <section className="audit-panel modern-audit" aria-label={t('audit.aria')}>
      <header>
        <div>
          <span className="eyebrow">{t('audit.eyebrow')}</span>
          <h2>{t('audit.title')}</h2>
        </div>
        <button type="button" className="button-ghost" disabled={state.loading} onClick={() => void load()}>
          {state.loading ? t('audit.refreshing') : t('common.refresh')}
        </button>
      </header>
      <div className="audit-filters">
        <input value={action} onChange={(event) => setAction(event.target.value)} placeholder={t('audit.filterAction')} />
        <input value={resourceType} onChange={(event) => setResourceType(event.target.value)} placeholder={t('audit.filterResource')} />
        <select value={sinceHours} onChange={(event) => setSinceHours(event.target.value)}>
          <option value="1">{t('audit.last1h')}</option>
          <option value="24">{t('audit.last24h')}</option>
          <option value="168">{t('audit.last7d')}</option>
          <option value="0">{t('audit.all')}</option>
        </select>
      </div>
      {state.error && (
        <p className="api-status error" role="alert">
          {state.error}
        </p>
      )}
      <div className="audit-list">
        {/* 首次加载必须与"确实没有事件"区分：原先 loading 只用于禁用刷新按钮，
            于是首屏（含 300ms 防抖窗口）显示的是「暂无审计事件」。 */}
        {state.loading && state.events.length === 0 ? (
          <p className="empty-state">{t('common.loading')}</p>
        ) : state.events.length === 0 && !state.error ? (
          <p className="empty-state">{t('audit.empty')}</p>
        ) : (
          state.events.map((event) => (
            <article key={event.id}>
              <span className="audit-event-dot" aria-hidden="true" />
              <div className="audit-event-main">
              <div className="audit-event-top">
                <strong>{actorLabel(event)}</strong>
                <span>{formatTime(event.createdAtUnix, locale)}</span>
              </div>
              <p className="audit-event-action">{actionLabel(event)}</p>
              <small className="audit-event-ip">{t('audit.clientIp')}: {event.clientIp || '—'}</small>
              </div>
            </article>
          ))
        )}
      </div>
      <div className="archive-list">
        <strong>{t('audit.archives')}</strong>
        {state.loading && state.archives.length === 0 ? (
          <p>{t('common.loading')}</p>
        ) : state.archives.length === 0 ? (
          <p>{t('audit.noArchives')}</p>
        ) : (
          state.archives.map((file) => (
            <div key={file.objectKey}>
              <span className="audit-archive-name" title={file.objectKey}><Icon name="file" size={14} />{file.objectKey}</span>
              <small>{formatSize(file.sizeBytes)} · {formatTime(file.updatedAtUnix, locale)}</small>
            </div>
          ))
        )}
      </div>
    </section>
  );
}
