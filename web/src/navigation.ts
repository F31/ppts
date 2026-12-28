import type { Capability } from './permissions';
import { can } from './permissions';
import type { Role } from './types';
import type { IconName } from './components/Icon';

export type NavItem = {
  key: string;
  to: string;
  labelKey: string;
  icon: IconName;
  need?: Capability;
  operatorOnly?: boolean;
};

export type SettingsNavItem = {
  key: string;
  to: string;
  labelKey: string;
  icon: IconName;
  need: Capability;
  hideForPersonal?: boolean;
  publicAreaOnly?: boolean;
};

// 原型主导航：工作台 / 项目 / 任务（设置与账号收在左下用户行，成品库/运营后台在命令面板与用户菜单可达）。
export const primaryNav: NavItem[] = [
  { key: 'home', to: '/home', labelKey: 'nav.workbench', icon: 'home' },
  { key: 'projects', to: '/projects', labelKey: 'nav.projectsShort', icon: 'folder' },
  { key: 'jobs', to: '/jobs', labelKey: 'nav.jobsShort', icon: 'tasks' }
];

// 命令面板完整导航（含不放在侧栏的成品库/运营后台/设置）。
export const commandNavItems: NavItem[] = [
  ...primaryNav,
  { key: 'library', to: '/library', labelKey: 'nav.library', icon: 'library', need: 'library.view' },
  { key: 'admin', to: '/admin', labelKey: 'nav.admin', icon: 'shield', operatorOnly: true },
  { key: 'settings', to: '/settings/models', labelKey: 'nav.settings', icon: 'settings' }
];

export const settingsMenus: SettingsNavItem[] = [
  { key: 'models', to: '/settings/models', labelKey: 'nav.settingsModels', icon: 'sparkles', need: 'gateway.manage' },
  { key: 'members', to: '/settings/members', labelKey: 'nav.settingsMembers', icon: 'users', need: 'member.manage', hideForPersonal: true },
  { key: 'usage', to: '/settings/usage', labelKey: 'nav.settingsUsage', icon: 'clock', need: 'project.read' },
  { key: 'dictionary', to: '/settings/dictionary', labelKey: 'nav.settingsDictionary', icon: 'book', need: 'project.read' },
  { key: 'context-rules', to: '/settings/context-rules', labelKey: 'nav.settingsContextRules', icon: 'sliders', need: 'project.read' },
  { key: 'tags', to: '/settings/tags', labelKey: 'nav.settingsTags', icon: 'tag', need: 'project.organize' },
  { key: 'messages', to: '/settings/messages', labelKey: 'nav.settingsMessages', icon: 'mail', need: 'message.manage' },
  { key: 'audit', to: '/settings/audit', labelKey: 'nav.settingsAudit', icon: 'list', need: 'audit.read' },
  { key: 'public', to: '/settings/public', labelKey: 'nav.settingsPublic', icon: 'globe', need: 'public.publish', publicAreaOnly: true }
];

export function visibleSettingsMenus(
  role: Role | undefined,
  roleReady: boolean,
  opts: { personalTenant?: boolean; publicAreaEnabled?: boolean } = {}
): SettingsNavItem[] {
  const publicAreaEnabled = opts.publicAreaEnabled !== false;
  return settingsMenus.filter(
    (item) =>
      roleReady &&
      can(role, item.need) &&
      !(item.hideForPersonal && opts.personalTenant) &&
      !(item.publicAreaOnly && !publicAreaEnabled)
  );
}

export function visibleCommandNav(role: Role | undefined, roleReady: boolean, operator: boolean): NavItem[] {
  return commandNavItems.filter(
    (item) => (!item.need || (roleReady && can(role, item.need))) && (!item.operatorOnly || operator)
  );
}
