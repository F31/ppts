// 登录身份与「请求头」构造（语言 / 源版本显式随 identity 传递，不再使用跨页面全局单例）

export type ClientIdentity = {
  tenantId: string;
  userId: string;
  accessToken?: string;
  cookieSession?: boolean;
  account?: string;
  accountKind?: string;
  emailVerified?: boolean;
  operator?: boolean;
  tenantName?: string;
  tenantType?: string;
  // scriptLanguage / sourceRevision 仅由需要版本/语言隔离的编辑器子树显式附带；
  // 其他页面不携带这两个字段，避免离开编辑器后全局请求仍残留旧项目的源版本/语言头。
  scriptLanguage?: string;
  sourceRevision?: number;
};

export function identityHeaders(identity: ClientIdentity): Record<string, string> {
  if (identity.cookieSession) {
    return {};
  }
  if (identity.accessToken) {
    return { Authorization: `Bearer ${identity.accessToken}` };
  }
  return {
    'X-PPTS-Tenant-ID': identity.tenantId,
    'X-PPTS-User-ID': identity.userId
  };
}

// languageHeader 根据传入 identity 上的显式字段生成语言与源版本请求头；无字段则返回空对象。
export function languageHeader(identity?: ClientIdentity): Record<string, string> {
  const headers: Record<string, string> = {};
  if (identity?.scriptLanguage && identity.scriptLanguage.trim()) {
    headers['X-PPTS-Language'] = identity.scriptLanguage.trim();
    headers['Accept-Language'] = identity.scriptLanguage.trim();
  }
  if (identity?.sourceRevision && identity.sourceRevision > 0) {
    headers['X-PPTS-Source-Revision'] = String(identity.sourceRevision);
  }
  return headers;
}
