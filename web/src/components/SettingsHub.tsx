import { Link } from '../router';
import { useI18n } from '../i18n';
import { useSession } from '../session';
import { visibleSettingsMenus } from '../navigation';
import { Icon } from './Icon';
import type { Role } from '../types';

export function SettingsHub({ activeKey, role, roleReady, children }: {
  activeKey: string;
  role?: Role;
  roleReady: boolean;
  children: React.ReactNode;
}) {
  const { t } = useI18n();
  const { identity, features } = useSession();
  const items = visibleSettingsMenus(role, roleReady, {
    personalTenant: identity?.tenantType === 'personal',
    publicAreaEnabled: features?.public_area !== false
  });

  return (
    <div className="page-stack settings-hub-page">
      <header className="page-head">
        <div>
          <span className="eyebrow">Preferences</span>
          <h1 className="page-title">{t('nav.settings')}</h1>
          <p className="page-sub">{t('settingsHub.subtitle')}</p>
        </div>
      </header>
      <div className="settings-layout">
        <nav className="settings-nav" aria-label={t('nav.settings')}>
          {items.map((item) => (
            <Link
              key={item.key}
              to={item.to}
              className={`settings-nav-item${activeKey === item.key ? ' active' : ''}`}
              aria-current={activeKey === item.key ? 'page' : undefined}
            >
              <Icon name={item.icon} size={15} />
              <span>{t(item.labelKey)}</span>
            </Link>
          ))}
        </nav>
        <div className="settings-content">{children}</div>
      </div>
    </div>
  );
}
