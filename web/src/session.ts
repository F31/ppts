import { createContext, useContext } from 'react';
import type { ClientIdentity } from './api';
import type { LocalIdentity } from './localAuth';
import type { Role } from './types';

export type SessionLimits = {
  maxUploadBytes: number;
  maxParsePages: number;
  supportedFormats: string[];
};

export type Session = {
  identity: ClientIdentity | null;
  local: boolean;
  loginDev: (identity: ClientIdentity) => void;
  loginLocal: (identity: LocalIdentity) => void;
  loginOIDC: () => void;
  loginEmail: (identity: ClientIdentity) => void;
  logout: () => void;
  // serverRole / capabilities / limits 来自 GET /auth/session 的权威下发（未返回时回退本地角色表/默认值）。
  serverRole?: Role;
  capabilities?: readonly string[];
  limits?: SessionLimits;
  features?: Record<string, boolean>;
  /** 重新从 /auth/session 拉取角色、能力与 features（403 权限变更同步时调用）。 */
  refreshSession?: () => Promise<void>;
  /** /auth/session 是否已完成本轮加载；完成前不提前用 listMembers 做并行兜底请求。 */
  sessionLoaded?: boolean;
};

export const SessionContext = createContext<Session | null>(null);

export function useSession(): Session {
  const session = useContext(SessionContext);
  if (!session) {
    throw new Error('useSession must be used within SessionContext');
  }
  return session;
}
