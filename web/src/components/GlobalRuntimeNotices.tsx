import { useEffect, useRef, useState } from 'react';
import { setPermissionDeniedHandler, setRetryStatusListener, type RetryStatus } from '../core';
import { useI18n } from '../i18n';
import { useSession } from '../session';

export function GlobalRuntimeNotices() {
  const { t } = useI18n();
  const { identity, refreshSession } = useSession();
  const [retryInfo, setRetryInfo] = useState<RetryStatus>(null);
  const [permNotice, setPermNotice] = useState(false);
  const lastRefreshRef = useRef(0);
  const noticeTimerRef = useRef<number | undefined>(undefined);
  const refreshRef = useRef(refreshSession);
  refreshRef.current = refreshSession;

  useEffect(() => {
    setRetryStatusListener((info) => setRetryInfo(info));
    return () => setRetryStatusListener(null);
  }, []);

  useEffect(() => {
    if (!identity) {
      setPermissionDeniedHandler(null);
      return;
    }
    setPermissionDeniedHandler(() => {
      const now = Date.now();
      if (now - lastRefreshRef.current < 30_000) return;
      lastRefreshRef.current = now;
      void refreshRef.current?.().then(() => {
        setPermNotice(true);
        if (noticeTimerRef.current !== undefined) window.clearTimeout(noticeTimerRef.current);
        noticeTimerRef.current = window.setTimeout(() => setPermNotice(false), 6000);
      }).catch(() => undefined);
    });
    return () => setPermissionDeniedHandler(null);
  }, [identity]);

  useEffect(() => () => {
    if (noticeTimerRef.current !== undefined) window.clearTimeout(noticeTimerRef.current);
  }, []);

  if (!retryInfo && !permNotice) return null;
  return (
    <div className="runtime-notice-stack">
      {retryInfo && (
        <div className="runtime-notice" role="status" data-testid="retry-status-notice">
          {t('app.retryWaiting', { seconds: Math.max(1, Math.ceil(retryInfo.delayMs / 1000)), attempt: retryInfo.attempt })}
        </div>
      )}
      {permNotice && (
        <div className="runtime-notice" role="status" data-testid="permission-refreshed-notice">
          {t('app.permissionRefreshed')}
          <button type="button" className="icon-btn plain" onClick={() => setPermNotice(false)} aria-label={t('common.close')}>×</button>
        </div>
      )}
    </div>
  );
}
