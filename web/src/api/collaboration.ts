// 项目级协作者与私密分享链接管理（对应后端 collab.go 的原生 REST 端点）。
import { deleteJSON, getJSON, postJSON, putJSON } from './http';
import type { ClientIdentity } from './identity';

export type ProjectCollaborator = {
  userId: string;
  role: string;
  email?: string;
  username?: string;
  fullName?: string;
  invitedBy?: string;
  createdAt?: string;
};

export type ProjectShareLink = {
  id: string;
  projectId: string;
  token: string;
  url: string;
  accessMode: 'view_only' | 'view_and_comment' | string;
  passwordProtected: boolean;
  expiresAt: string;
  revoked: boolean;
  createdAt?: string;
};

export const collaboratorRoles = ['viewer', 'reviewer', 'editor', 'admin'] as const;

export async function listProjectCollaborators(identity: ClientIdentity, projectId: string): Promise<ProjectCollaborator[]> {
  const data = await getJSON<{ collaborators?: ProjectCollaborator[] }>(
    identity,
    `/projects/${encodeURIComponent(projectId)}/collaborators`
  );
  return data.collaborators ?? [];
}

export async function addProjectCollaborator(
  identity: ClientIdentity,
  projectId: string,
  email: string,
  role: string
): Promise<ProjectCollaborator> {
  const data = await postJSON<{ collaborator: ProjectCollaborator }>(
    identity,
    `/projects/${encodeURIComponent(projectId)}/collaborators`,
    { email, role }
  );
  return data.collaborator;
}

export async function updateProjectCollaboratorRole(
  identity: ClientIdentity,
  projectId: string,
  userId: string,
  role: string
): Promise<void> {
  await putJSON(identity, `/projects/${encodeURIComponent(projectId)}/collaborators/${encodeURIComponent(userId)}`, { role });
}

export async function removeProjectCollaborator(identity: ClientIdentity, projectId: string, userId: string): Promise<void> {
  await deleteJSON(identity, `/projects/${encodeURIComponent(projectId)}/collaborators/${encodeURIComponent(userId)}`);
}

export async function listProjectShareLinks(identity: ClientIdentity, projectId: string): Promise<ProjectShareLink[]> {
  const data = await getJSON<{ shareLinks?: ProjectShareLink[] }>(
    identity,
    `/projects/${encodeURIComponent(projectId)}/shares`
  );
  return data.shareLinks ?? [];
}

export async function createProjectShareLink(
  identity: ClientIdentity,
  projectId: string,
  body: { accessMode: 'view_only' | 'view_and_comment'; password?: string; expiresInDays?: number }
): Promise<ProjectShareLink> {
  const data = await postJSON<{ shareLink: ProjectShareLink }>(
    identity,
    `/projects/${encodeURIComponent(projectId)}/shares`,
    body as Record<string, unknown>
  );
  return data.shareLink;
}

export async function revokeProjectShareLink(identity: ClientIdentity, projectId: string, linkId: string): Promise<void> {
  await postJSON(identity, `/projects/${encodeURIComponent(projectId)}/shares/${encodeURIComponent(linkId)}/revoke`, {});
}
