import type { Role } from './types';

// 角色等级（与服务端 internal/api/roles.go 的 roleRank 一致）：
// viewer=0 < reviewer=1 < editor=2 < admin=3 < owner=4。
// 当后端通过 /auth/session 下发 capabilities 时，can() 优先使用服务端能力清单；role 表仅作降级回退。
const rank: Record<Role, number> = {
  ROLE_VIEWER: 0,
  ROLE_REVIEWER: 1,
  ROLE_EDITOR: 2,
  ROLE_ADMIN: 3,
  ROLE_OWNER: 4
};

export type Capability =
  | 'project.read'
  | 'project.create'
  | 'project.archive'
  | 'script.edit'
  | 'script.review'
  | 'narration.read'
  | 'narration.generate'
  | 'artifact.list'
  | 'export.create'
  | 'artifact.download'
  | 'job.control'
  | 'gateway.manage'
  | 'message.manage'
  | 'member.manage'
  | 'audit.read'
  | 'public.publish'
  | 'public.manage'
  | 'public.recall'
  | 'tenant.danger'
  | 'library.view'
  | 'artifact.delete'
  | 'project.organize'
  | 'project.share'
  | 'usage.supplierCost';

export const minRole: Record<Capability, Role> = {
  'project.read': 'ROLE_VIEWER',
  'project.create': 'ROLE_EDITOR',
  'project.archive': 'ROLE_ADMIN',
  'script.edit': 'ROLE_EDITOR',
  'script.review': 'ROLE_REVIEWER',
  'narration.read': 'ROLE_EDITOR',
  'narration.generate': 'ROLE_EDITOR',
  'artifact.list': 'ROLE_VIEWER',
  'export.create': 'ROLE_EDITOR',
  'artifact.download': 'ROLE_VIEWER',
  'job.control': 'ROLE_EDITOR',
  'gateway.manage': 'ROLE_ADMIN',
  'message.manage': 'ROLE_ADMIN',
  'member.manage': 'ROLE_ADMIN',
  'audit.read': 'ROLE_ADMIN',
  'public.publish': 'ROLE_VIEWER',
  'public.manage': 'ROLE_ADMIN',
  'public.recall': 'ROLE_ADMIN',
  'tenant.danger': 'ROLE_OWNER',
  'library.view': 'ROLE_OWNER',
  'artifact.delete': 'ROLE_OWNER',
  'project.organize': 'ROLE_EDITOR',
  'project.share': 'ROLE_EDITOR',
  'usage.supplierCost': 'ROLE_ADMIN'
};

export function roleRank(role: Role | undefined): number {
  return role === undefined ? -1 : rank[role];
}

// can：role 为 undefined（成员体系未配置）时放行以兼容私有化部署；
// 传入服务端下发的 granted 能力数组时以服务端清单为准（服务端接口本身仍有 requireRole 兜底）。
export function can(role: Role | undefined, capability: Capability, granted?: readonly string[]): boolean {
  if (granted) return granted.includes(capability);
  if (role === undefined) return true;
  return roleRank(role) >= rank[minRole[capability]];
}
