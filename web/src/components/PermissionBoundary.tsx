import type { ReactNode } from 'react';
import { useI18n } from '../i18n';
import { Link } from '../router';
import { can, type Capability } from '../permissions';
import type { Role } from '../types';

type Props = {
  role: Role | undefined;
  need: Capability;
  granted?: readonly string[];
  ready?: boolean;
  pendingFallback?: ReactNode;
  fallback?: ReactNode;
  children: ReactNode;
};

// PermissionBoundary：优先按服务端下发的 capabilities 门控，未下发时回退角色等级；
// 服务端 requireRole 与项目 ACL 仍是最终防线，本组件只消除"看得见但点不动"的假能力。
export function PermissionBoundary({ role, need, granted, ready = true, pendingFallback = null, fallback = null, children }: Props) {
  if (!ready) return <>{pendingFallback}</>;
  return <>{can(role, need, granted) ? children : fallback}</>;
}

export function NoPermissionNotice() {
  const { t } = useI18n();
  return (
    <section className="panel no-permission" role="alert">
      <span className="eyebrow">{t('perm.eyebrow')}</span>
      <h2>{t('perm.title')}</h2>
      <p>{t('perm.body')}</p>
      <div className="perm-actions">
        <Link to="/home" className="button-ghost">
          {t('perm.backHome')}
        </Link>
      </div>
    </section>
  );
}

export function RolePendingNotice() {
  const { t } = useI18n();
  return <section className="panel no-permission muted-panel">{t('perm.pending')}</section>;
}
