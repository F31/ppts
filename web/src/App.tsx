import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { getAuthConfig, getAuthSession, listMembers, logoutSession, type ClientIdentity } from './api';
import { AppShell } from './AppShell';
import { clearAllIdentity, completeOIDCCallback, storedAccessToken, storedDevIdentity, storedLocalIdentity, saveLocalIdentity, saveDevIdentity, storedIdentity, saveIdentity } from './auth';
import { navigate, useRoute } from './router';
import { preloadRouteChunk } from './pagePrefetch';
import { setSessionExpiredHandler } from './core';
import { GlobalRuntimeNotices } from './components/GlobalRuntimeNotices';
import { NavigationGuardDialog } from './components/NavigationGuardDialog';
import { Home } from './pages/Home';
import { SessionContext, useSession, type Session, type SessionLimits } from './session';
import { useI18n } from './i18n';
import type { Role } from './types';
import { NoPermissionNotice, PermissionBoundary, RolePendingNotice } from './components/PermissionBoundary';
import type { Capability } from './permissions';
import { PublicShell } from './PublicShell';
import { describeApiError } from './apiError';
import { localIdentityFromConfig, logoutOutcome, type LocalIdentity } from './localAuth';

// 路由级分包：登录/找回密码、非首屏控制台页与公开页按需加载，首屏只拉外壳与首页。
const Login = lazy(() => import('./pages/Login').then((m) => ({ default: m.Login })));
const AccountRecovery = lazy(() => import('./pages/AccountRecovery').then((m) => ({ default: m.AccountRecovery })));
const Jobs = lazy(() => import('./pages/Jobs').then((m) => ({ default: m.Jobs })));
const Admin = lazy(() => import('./pages/Admin').then((m) => ({ default: m.Admin })));
const Library = lazy(() => import('./pages/Library').then((m) => ({ default: m.Library })));
const ImportReportPage = lazy(() => import('./pages/ImportReport').then((m) => ({ default: m.ImportReportPage })));
const ProjectEditor = lazy(() => import('./pages/ProjectEditor').then((m) => ({ default: m.ProjectEditor })));
const Projects = lazy(() => import('./pages/Projects').then((m) => ({ default: m.Projects })));
const SettingsAudit = lazy(() => import('./pages/SettingsAudit').then((m) => ({ default: m.SettingsAudit })));
const SettingsDictionary = lazy(() => import('./pages/SettingsDictionary').then((m) => ({ default: m.SettingsDictionary })));
const SettingsContextRules = lazy(() => import('./pages/SettingsContextRules').then((m) => ({ default: m.SettingsContextRules })));
const SettingsMembers = lazy(() => import('./pages/SettingsMembers').then((m) => ({ default: m.SettingsMembers })));
const SettingsTags = lazy(() => import('./pages/SettingsTags').then((m) => ({ default: m.SettingsTags })));
const SettingsModels = lazy(() => import('./pages/SettingsModels').then((m) => ({ default: m.SettingsModels })));
const SettingsHub = lazy(() => import('./components/SettingsHub').then((m) => ({ default: m.SettingsHub })));
const SettingsMessages = lazy(() => import('./pages/SettingsMessages').then((m) => ({ default: m.SettingsMessages })));
const SettingsUsage = lazy(() => import('./pages/SettingsUsage').then((m) => ({ default: m.SettingsUsage })));
const Explore = lazy(() => import('./pages/Explore').then((m) => ({ default: m.Explore })));
const Watch = lazy(() => import('./pages/Watch').then((m) => ({ default: m.Watch })));
const SharedWatch = lazy(() => import('./pages/SharedWatch').then((m) => ({ default: m.SharedWatch })));
const PublicAdmin = lazy(() => import('./pages/PublicAdmin').then((m) => ({ default: m.PublicAdmin })));
const AcceptInvite = lazy(() => import('./pages/AcceptInvite').then((m) => ({ default: m.AcceptInvite })));

function AppContent() {
  const route = useRoute();
  const { t } = useI18n();
  const [identity, setIdentity] = useState<ClientIdentity | null>(() => {
    // 邮箱登录身份优先：含真实 tenantId/userId，刷新后直接恢复。
    const email = storedIdentity();
    if (email) return email;
    // 单租户本地模式（SQLite）：后端无登录，刷新后直接以固定本地身份进入。
    const local = storedLocalIdentity();
    if (local) return { tenantId: local.tenantId, userId: local.userId, tenantType: local.tenantType, tenantName: local.tenantName };
    const dev = storedDevIdentity();
    const token = storedAccessToken();
    if (dev) {
      return { tenantId: dev.tenantId, userId: dev.userId, accessToken: token || undefined };
    }
    if (token) {
      return { tenantId: '00000000-0000-0000-0000-000000000000', userId: 'oidc-user', accessToken: token };
    }
    return null;
  });
  const [oidcDone, setOidcDone] = useState(false);
  // localAuthDone：本地模式探测是否完成（避免探测期间闪现登录页）。
  const [localAuthDone, setLocalAuthDone] = useState(false);
  const [sessionProfile, setSessionProfile] = useState<{ role?: Role; capabilities?: string[]; limits?: SessionLimits; features?: Record<string, boolean> } | null>(null);
  const [sessionLoaded, setSessionLoaded] = useState(() => !identity);
  // localIdentity：服务端声明的本地固定身份。非空即「本实例没有账号体系」，
  // 此时不存在可完成的登出（见 localAuth.ts）。
  const [localIdentity, setLocalIdentity] = useState<LocalIdentity | null>(null);
  // localRef：401 处理器注册在挂载时，拿不到后续 state，用 ref 读最新值。
  const localRef = useRef<LocalIdentity | null>(null);
  const identityRef = useRef<ClientIdentity | null>(identity);
  identityRef.current = identity;

  // 单租户本地模式自动进入：探测 /auth/config，local=true 时以固定本地身份进入，无需登录。
  // PostgreSQL 多租户模式返回 email_password（无 local 字段），不触发自动进入。
  // 注意：必须无条件探测、不能因已有身份提前返回——否则从多租户模式切换到本地模式后，
  // 浏览器残留的旧邮箱身份（含旧 UUID）会继续生效，界面显示的不是用户名。
  useEffect(() => {
    let cancelled = false;
    getAuthConfig()
      .then((cfg) => {
        if (cancelled) return;
        const local = localIdentityFromConfig(cfg);
        if (local) {
          // 模式已切为本地单租户：丢弃旧邮箱/开发身份（含过期 token），换为固定本地身份。
          clearAllIdentity();
          saveLocalIdentity(local);
          localRef.current = local;
          setLocalIdentity(local);
          setIdentity(local);
        }
      })
      .catch(() => {
        // 探测失败（后端不可达/非本地模式）：退回登录页逻辑。
      })
      .finally(() => {
        if (!cancelled) setLocalAuthDone(true);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  // OIDC 回调：登录成功后优先按 OIDC 身份进入。
  useEffect(() => {
    let cancelled = false;
    completeOIDCCallback()
      .then((token) => {
        if (cancelled || !token) return;
        const dev = storedDevIdentity();
        if (dev) {
          setIdentity({ tenantId: dev.tenantId, userId: dev.userId, accessToken: token });
        } else {
          setIdentity({ tenantId: '00000000-0000-0000-0000-000000000000', userId: 'oidc-user', accessToken: token });
        }
      })
      .catch(() => {
        // 回调状态不符等失败：保留现有会话。
      })
      .finally(() => {
        if (!cancelled) setOidcDone(true);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  // 本地模式下身份一旦丢失（登出、401 触发的会话清理），必须立刻恢复固定身份。
  // 否则会落到登录页，而本地实例没有任何登录方式——用户只能看到「登录服务尚未配置」。
  useEffect(() => {
    if (!identity && localIdentity) {
      setIdentity(localIdentity);
    }
  }, [identity, localIdentity]);

  // 会话过期（AuthMiddleware 401）时清除本地身份并跳转登录页，而不是把"登录已失效"
  // 当作普通错误留在原页面。统一由 core.ts 的 connectErrorFrom 在 http_401 /
  // unauthenticated 时通知（登录失败 invalid_credentials / 口令错误 404 不触发）。
  useEffect(() => {
    setSessionExpiredHandler(() => {
      // 本地模式没有"重新登录"这一步：直接恢复固定身份，不跳登录页。
      if (localRef.current) {
        setIdentity(localRef.current);
        return;
      }
      clearAllIdentity();
      setIdentity(null);
      navigate('/login?reason=session_expired');
    });
    return () => setSessionExpiredHandler(null);
  }, []);

  // 会话恢复后从服务端核实权威角色、operator、能力与 limits（而非只信 localStorage 自报字段）。
  const refreshSessionProfile = useCallback(async () => {
    const info = await getAuthSession(identityRef.current ?? undefined);
    setSessionProfile({
      role: info.role,
      capabilities: info.capabilities,
      limits: {
        maxUploadBytes: info.limits?.max_upload_bytes || 100 * 1024 * 1024,
        maxParsePages: info.limits?.max_parse_pages || 100,
        supportedFormats: info.limits?.supported_formats || []
      },
      features: info.features
    });
    setIdentity((prev) => {
      if (!prev) return prev;
      const next: ClientIdentity = {
        ...prev,
        tenantId: info.tenant_id || prev.tenantId,
        userId: info.user_id || prev.userId,
        tenantName: info.tenant_name || prev.tenantName,
        tenantType: info.tenant_type || prev.tenantType,
        account: info.account || prev.account,
        emailVerified: info.email_verified,
        operator: info.operator
      };
      const unchanged = next.tenantId === prev.tenantId &&
        next.userId === prev.userId &&
        next.tenantName === prev.tenantName &&
        next.tenantType === prev.tenantType &&
        next.account === prev.account &&
        next.emailVerified === prev.emailVerified &&
        next.operator === prev.operator;
      return unchanged ? prev : next;
    });
  }, []);

  useEffect(() => {
    if (!identity) {
      setSessionProfile(null);
      setSessionLoaded(true);
      return;
    }
    setSessionLoaded(false);
    let cancelled = false;
    // /auth/session 未提供或网络失败：settled 后保留原有 listMembers 角色回退链路。
    refreshSessionProfile().catch(() => undefined).finally(() => { if (!cancelled) setSessionLoaded(true); });
    return () => { cancelled = true; };
    // 只随身份主键变化拉取，避免因 operator 等字段回填导致 identity 引用变化而循环。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [identity?.tenantId, identity?.userId, identity?.accessToken, identity?.cookieSession, Boolean(localIdentity), refreshSessionProfile]);

  const loginDev = useCallback((next: ClientIdentity) => {
    saveDevIdentity({ tenantId: next.tenantId, userId: next.userId });
    setIdentity({ tenantId: next.tenantId, userId: next.userId, accessToken: undefined });
  }, []);

  // loginLocal：登录页在本地模式下的「进入本机实例」。用的是服务端下发的固定身份，
  // 不是让用户自己编 tenant/user。
  const loginLocal = useCallback((local: LocalIdentity) => {
    saveLocalIdentity(local);
    localRef.current = local;
    setLocalIdentity(local);
    setIdentity(local);
  }, []);

  const loginEmail = useCallback((next: ClientIdentity) => {
    saveIdentity(next);
    setIdentity(next);
  }, []);

  const loginOIDC = useCallback(() => {
    // 由 Login 页触发 startOIDCLogin 跳转，授权码回调后 setIdentity。
  }, []);

  // logoutError：服务端会话清除失败的原因与重试入口（A26：不把失败压平成"已登出"）。
  const [logoutError, setLogoutError] = useState('');
  const logout = useCallback(async () => {
    setLogoutError('');
    // 本地单租户模式没有账号可退：身份是每个请求都带的开发头部，服务端不认"登出"，
    // 而登录页也没有任何可用登录方式（email_password=false、无 OIDC）。清空本地身份
    // 只会把用户留在一个走不通的页面上，所以这里保持会话。
    if (logoutOutcome(localIdentity) === 'local-reenter') {
      // 保持会话：界面不提供这个入口（AppShell 在本地模式下隐藏「退出登录」），
      // 这里只是防止旧缓存/程序化调用走到清空身份那一步。
      return;
    }
    try {
      await logoutSession();
    } catch (err) {
      // A26：服务端会话清除失败不得压平成"已登出"。本设备凭据照常清除（否则用户困在已登出假象里），
      // 但必须说明服务端会话可能仍然有效，并给重试入口。
      setLogoutError(describeApiError(err, t('app.logoutFailed'), t));
    }
    clearAllIdentity();
    setIdentity(null);
    navigate('/login');
  }, [t, localIdentity]);

  const session: Session = useMemo(
    () => ({
      identity, local: Boolean(localIdentity), loginDev, loginLocal, loginOIDC, loginEmail, logout,
      serverRole: sessionProfile?.role, capabilities: sessionProfile?.capabilities,
      limits: sessionProfile?.limits, features: sessionProfile?.features,
      refreshSession: refreshSessionProfile, sessionLoaded
    }),
    [identity, localIdentity, loginDev, loginLocal, loginOIDC, loginEmail, logout, sessionProfile, refreshSessionProfile, sessionLoaded]
  );

  // 未完成 OIDC 回调 / 本地模式探测判定前不闪登录页（深链接登录 A05）；
  // 已有本地会话身份时后台并行探测本地模式，不再拿 /auth/config 阻塞首屏挂载。
  if (!oidcDone || (!localAuthDone && !identity)) {
    return <div className="splash-screen">{t('app.restoring')}</div>;
  }
  // 公开区（作品广场 / 广场作品播放 / 私密分享播放）无需登录：必须在身份判定之前返回，
  // 否则匿名访客会被强制跳登录页。此前 isPublicRoute/PublicApp 从未被调用，导致
  // /explore 与 /watch/{id} 实际不可达（死代码），本轮随 #95 一并接回。
  if (isPublicRoute(route.parts)) {
    return (
      <SessionContext.Provider value={session}>
        <PublicApp parts={route.parts} />
      </SessionContext.Provider>
    );
  }

  // 无认证账号恢复页：邮箱验证 / 密码重置（通过邮件链接进入，无需登录）。
  if (route.parts[0] === 'verify-email') {
    return (
      <SessionContext.Provider value={session}>
        <Suspense fallback={<div className="splash-screen">{t('common.loading')}</div>}>
          <AccountRecovery mode="verify" token={route.query.get('token') ?? ''} />
        </Suspense>
      </SessionContext.Provider>
    );
  }
  if (route.parts[0] === 'reset-password') {
    return (
      <SessionContext.Provider value={session}>
        <Suspense fallback={<div className="splash-screen">{t('common.loading')}</div>}>
          <AccountRecovery mode="reset" token={route.query.get('token') ?? ''} />
        </Suspense>
      </SessionContext.Provider>
    );
  }
  if (route.parts[0] === 'invite' && route.parts[1]) {
    return (
      <SessionContext.Provider value={session}>
        <Suspense fallback={<div className="splash-screen">{t('common.loading')}</div>}>
          <AcceptInvite token={route.parts[1]} />
        </Suspense>
      </SessionContext.Provider>
    );
  }

  if (!identity) {
    return (
      <SessionContext.Provider value={session}>
        {/* 服务端会话清除失败：本设备已登出，但服务端 Cookie 可能仍有效——必须说清并允许重试，
            否则使用者会把"登出失败"读成"已登出"。 */}
        {logoutError && (
          <div className="load-failure" role="alert">
            <p className="form-error">{logoutError}</p>
            <button
              type="button"
              onClick={() => {
                void logout();
              }}
            >
              {t('common.retry')}
            </button>
          </div>
        )}
        <Suspense fallback={<div className="splash-screen">{t('common.loading')}</div>}>
          <Login />
        </Suspense>
      </SessionContext.Provider>
    );
  }
  return (
    <SessionContext.Provider value={session}>
      <AuthenticatedApp identity={identity} parts={route.parts} query={route.query} />
    </SessionContext.Provider>
  );
}

function AuthenticatedApp({ identity, parts, query }: { identity: ClientIdentity; parts: string[]; query: URLSearchParams }) {
  const { t } = useI18n();
  const { serverRole, capabilities: grantedCaps, sessionLoaded = true } = useSession();
  const [role, setRole] = useState<Role | undefined>(undefined);
  // B4-M1：角色是否已解析完成。未完成时不渲染越权路由的"无权"占位（避免闪现），
  // 也不提前暴露管理菜单，保证菜单与后端一致（A22）。
  const [roleReady, setRoleReady] = useState(false);
  // A26：角色读取失败时必须显式告知（并给重试），不能静默把权限判定放宽——
  // 否则会向低权限用户闪现管理入口，随后每个请求都 403。
  const [roleError, setRoleError] = useState('');
  const [roleReloadKey, setRoleReloadKey] = useState(0);

  // 优先采用 /auth/session 下发的权威角色；仅当本轮 /auth/session 已完成但未给出角色时才回退 listMembers。
  useEffect(() => {
    if (serverRole) {
      setRole(serverRole);
      setRoleError('');
      setRoleReady(true);
      return;
    }
    if (!sessionLoaded) {
      setRoleReady(false);
      return;
    }
    let cancelled = false;
    setRoleError('');
    setRoleReady(false);
    listMembers(identity)
      .then((members) => {
        if (cancelled) return;
        const mine = members.find((member) => member.userId === identity.userId);
        setRole(mine?.role ?? 'ROLE_VIEWER');
      })
      .catch((err: unknown) => {
        if (cancelled) return;
        // 保留 role=undefined（对齐服务端 nil-reader 放行语义），但把原因暴露到界面上。
        setRole(undefined);
        setRoleError(describeApiError(err, t('app.roleLoadFailed'), t));
      })
      .finally(() => {
        if (!cancelled) setRoleReady(true);
      });
    return () => {
      cancelled = true;
    };
  }, [identity, t, roleReloadKey, serverRole, sessionLoaded]);

  const section = parts[0] ?? 'home';

  // 浏览器空闲时预取编辑器路由 chunk：点击项目卡打开编辑器时省去 178KB chunk 的现场下载等待。
  useEffect(() => {
    const prefetch = () => preloadRouteChunk('editor');
    const idleWin = window as unknown as {
      requestIdleCallback?: (cb: () => void, opts?: { timeout: number }) => number;
      cancelIdleCallback?: (id: number) => void;
    };
    if (idleWin.requestIdleCallback && idleWin.cancelIdleCallback) {
      const { cancelIdleCallback } = idleWin;
      const id = idleWin.requestIdleCallback(prefetch, { timeout: 4000 });
      return () => cancelIdleCallback(id);
    }
    const timer = window.setTimeout(prefetch, 2500);
    return () => window.clearTimeout(timer);
  }, []);

  // B4-M1 路由级权限边界（A22）：直接输入 URL 也不能进入越权界面。
  // 角色解析中渲染轻量占位（不闪"无权"），确认无权则渲染统一占位，绝不渲染可点击的越权入口。
  const guard = (need: Capability, node: React.ReactNode) => (
    <PermissionBoundary
      role={role}
      need={need}
      granted={grantedCaps}
      ready={roleReady}
      pendingFallback={<RolePendingNotice />}
      fallback={<NoPermissionNotice />}
    >
      {node}
    </PermissionBoundary>
  );

  const content = (() => {
    switch (section) {
      case 'projects': {
        const projectId = parts[1];
        // 导入报告是只读事实页：任何能打开编辑器的成员都能看，不做角色门控
        // （它不暴露讲稿正文，只暴露页数/备注覆盖/无法解析的形状）。
        if (projectId && parts[2] === 'report') {
          return (
            <ImportReportPage
              identity={identity}
              projectId={projectId}
              revisionNo={query.get('rev') ? Number(query.get('rev')) : undefined}
            />
          );
        }
        // 项目级成品抽屉供项目成员在编辑器内取件；跨项目成品库（/library）仍为 owner 专属。
        if (projectId && parts[2] === 'editor' || (projectId && !parts[2])) {
          return <ProjectEditor identity={identity} projectId={projectId} draftRequested={query.get('draft') === '1'} openExport={query.get('export') === '1'} revisionNo={query.get('rev') ? Number(query.get('rev')) : undefined} role={role} roleReady={roleReady} />;
        }
        return <Projects identity={identity} role={role} roleReady={roleReady} />;
      }
      case 'library':
        // B5-M2 跨项目成品库：owner 级（与后端 GET /artifacts requireRole RoleOwner 一致）。
        return guard('library.view', <Library identity={identity} role={role} />);
      case 'jobs':
        return <Jobs identity={identity} />;
      case 'admin':
        // 运营商后台：仅 identity.operator（后端 PPTS_OPERATOR_USER_IDS）可见；
        // 后端 /admin/* 另有一道 403 兜底。
        return identity.operator ? <Admin identity={identity} /> : <NoPermissionNotice />;
      case 'settings': {
        let settingsPanel: React.ReactNode;
        switch (parts[1]) {
          case 'members':
            settingsPanel = guard('member.manage', <SettingsMembers identity={identity} />);
            break;
          case 'voice-clones':
            return <RedirectTo to="/settings/models?tab=voice" />;
          case 'dictionary':
            settingsPanel = <SettingsDictionary identity={identity} />;
            break;
          case 'context-rules':
            settingsPanel = <SettingsContextRules identity={identity} />;
            break;
          case 'usage':
            settingsPanel = <SettingsUsage identity={identity} role={role} />;
            break;
          case 'audit':
            settingsPanel = guard('audit.read', <SettingsAudit identity={identity} />);
            break;
          case 'public':
            settingsPanel = <PublicAdmin identity={identity} role={role} />;
            break;
          case 'tags':
            settingsPanel = guard('project.organize', <SettingsTags identity={identity} />);
            break;
          case 'messages':
            settingsPanel = guard('message.manage', <SettingsMessages identity={identity} />);
            break;
          case 'models':
            settingsPanel = guard('gateway.manage', <SettingsModels identity={identity} />);
            break;
          default:
            return <RedirectTo to="/settings/models" />;
        }
        return <SettingsHub activeKey={parts[1] ?? 'models'} role={role} roleReady={roleReady}>{settingsPanel}</SettingsHub>;
      }
      case 'home':
        return <Home identity={identity} role={role} roleReady={roleReady} />;
      default:
        return <RedirectTo to="/home" />;
    }
  })();

  if (content === null) {
    return null;
  }
  return (
    <AppShell role={role} roleReady={roleReady}>
      <GlobalRuntimeNotices />
      {/* A26：角色未解析成功时明确告知，并提供重试；不静默放宽权限判定。 */}
      {roleError && (
        <div className="load-failure" role="alert">
          <p className="form-error">{roleError}</p>
          <button type="button" onClick={() => setRoleReloadKey((key) => key + 1)}>{t('common.retry')}</button>
        </div>
      )}
      <Suspense fallback={<div className="route-suspense-fallback" role="status">{t('common.loading')}</div>}>
        {content}
      </Suspense>
    </AppShell>
  );
}

// isPublicRoute 判定无需登录即可访问的公开区路径：
//   - /explore                 公开作品广场
//   - /watch/{publicId}        广场作品匿名播放（B5-M3 改用不可反推的 public_id）
//   - /shared/{token}          私密分享匿名播放（#95），与广场互不干扰
function isPublicRoute(parts: string[]): boolean {
  return (
    parts[0] === 'explore' ||
    (parts[0] === 'watch' && parts.length >= 2) ||
    (parts[0] === 'shared' && parts.length >= 2)
  );
}

function PublicApp({ parts }: { parts: string[] }) {
  const { t } = useI18n();
  const section = parts[0] ?? 'explore';
  let content: React.ReactNode;
  if (section === 'watch' && parts[1]) {
    content = <Watch publicId={parts[1]} />;
  } else if (section === 'shared' && parts[1]) {
    content = <SharedWatch token={parts[1]} />;
  } else {
    content = <Explore />;
  }
  return (
    <PublicShell>
      <Suspense fallback={<div className="route-suspense-fallback" role="status">{t('common.loading')}</div>}>
        {content}
      </Suspense>
    </PublicShell>
  );
}

export function App() {
  return (
    <>
      <NavigationGuardDialog />
      <AppContent />
    </>
  );
}

function RedirectTo({ to }: { to: string }) {
  useEffect(() => {
    navigate(to);
  }, [to]);
  return null;
}
