// 组织成员邮箱邀请：管理端创建/列表/撤销 + 受邀人公开查询与凭邀请注册。
import { requestJSON } from '../core';
import { getJSON, postJSON } from './http';
import type { ClientIdentity } from './identity';

export type TenantInvitation = {
  id: string;
  email: string;
  role: string;
  status: 'pending' | 'accepted' | 'revoked' | 'expired' | string;
  url?: string;
  expiresAt: string;
};

export type CreateInvitationResult = {
  id?: string;
  status: 'invited' | 'already_member' | 'added';
  email: string;
  role: string;
  url?: string;
  expiresAt?: string;
  emailSent?: boolean;
};

export type PublicInvitation = {
  email: string;
  role: string;
  tenantName: string;
  tenantType?: string;
  expiresAt: string;
};

export type InvitationAuthResult = {
  access_token: string;
  tenant_id: string;
  tenant_name?: string;
  tenant_type?: string;
  user_id: string;
  account?: string;
  account_kind?: string;
  email_verified?: boolean;
  operator?: boolean;
};

export async function createTenantInvite(
  identity: ClientIdentity,
  email: string,
  role: string,
  signal?: AbortSignal
): Promise<CreateInvitationResult> {
  return postJSON<CreateInvitationResult>(identity, '/tenant-invitations', { email, role }, signal);
}

export async function listTenantInvites(identity: ClientIdentity, signal?: AbortSignal): Promise<TenantInvitation[]> {
  const data = await getJSON<{ invitations?: TenantInvitation[] }>(identity, '/tenant-invitations', undefined, signal);
  return data.invitations ?? [];
}

export async function revokeTenantInvite(identity: ClientIdentity, id: string): Promise<void> {
  await postJSON(identity, `/tenant-invitations/${encodeURIComponent(id)}/revoke`, {});
}

export async function getPublicInvitation(token: string, signal?: AbortSignal): Promise<PublicInvitation> {
  return requestJSON<PublicInvitation>({
    method: 'GET',
    url: `/public-invitations/${encodeURIComponent(token)}`,
    label: 'GET public invitation',
    signal
  });
}

export async function registerByInvitation(
  token: string,
  body: { password: string; username?: string; fullName?: string }
): Promise<InvitationAuthResult> {
  return requestJSON<InvitationAuthResult>({
    method: 'POST',
    url: `/public-invitations/${encodeURIComponent(token)}/register`,
    headers: { 'Content-Type': 'application/json' },
    body: { password: body.password, username: body.username, full_name: body.fullName },
    label: 'POST invitation register'
  });
}
