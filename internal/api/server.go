package api

import (
	"context"
	"expvar"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/http/pprof"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/F31/ppts/gen/ppts/v1/pptsv1connect"
	"github.com/F31/ppts/internal/animation"
	"github.com/F31/ppts/internal/animation/animstore"
	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/artifact"
	"github.com/F31/ppts/internal/audit"
	"github.com/F31/ppts/internal/config"
	"github.com/F31/ppts/internal/contextrule"
	"github.com/F31/ppts/internal/gateway"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/integrations/tts"
	"github.com/F31/ppts/internal/mail"
	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/messaging"
	"github.com/F31/ppts/internal/narration"
	"github.com/F31/ppts/internal/observability"
	"github.com/F31/ppts/internal/project"
	"github.com/F31/ppts/internal/pronunciation"
	"github.com/F31/ppts/internal/public"
	"github.com/F31/ppts/internal/render"
	"github.com/F31/ppts/internal/upload"
	"github.com/F31/ppts/internal/usage"
	"github.com/jackc/pgx/v5/pgxpool"
)

// handlerOpts 为所有 Connect handler 注入 RPC span（G3-8 OTel；未配置导出器时 no-op）。
var handlerOpts = []connect.HandlerOption{connect.WithInterceptors(tracingInterceptor())}

func tracingInterceptor() connect.UnaryInterceptorFunc {
	return func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			ctx, span := observability.Tracer("ppts.api").Start(ctx, req.Spec().Procedure)
			defer span.End()
			return next(ctx, req)
		}
	}
}

// Options 是可选横切依赖（G3-2 配额预占、G3-9 租户用量/策略）。
// tenant_id 始终由服务端从可信身份推导，客户端传入值不作授权依据。
type Options struct {
	Quota QuotaManager
	// UsageStore 是完整用量/配额存储（注册默认额发放、运营商用量视图）；Quota 是其预占子集。
	UsageStore   usage.Store
	Usage        TenantUsageReader
	Policy       TenantPolicyReader
	Audit        audit.Store
	Members      membership.Store
	Lifecycle    TenantLifecycle
	Storage      TenantStorageReader
	Archive      TenantArchiveReader
	TenantStatus TenantStatusChecker
	// TenantAdmin 显式传入底层租户控制面存储（ListTenantsPage/Suspend 等）。
	// 不要复用 opt.TenantStatus 做接口断言：生产上 TenantStatus 是 CachedTenantStatusChecker
	// 装饰器，只实现 TenantActive，断言失败会让 /admin/* 静默漏挂并落进 SPA HTML。
	TenantAdmin TenantAdminStore
	Auth        Authenticator
	DevHeaders  bool
	// LocalPrincipal 非空时启用单租户本地模式（SQLite profile）：所有请求以此固定身份运行，无登录。
	LocalPrincipal *Principal
	Pronunciation  pronunciation.Store
	ContextRule    contextrule.Store
	// Animation 是动画规格存储；nil 时不注册动画端点（能力未上线）。
	Animation animstore.Store
	// AnimationEnabled 是部署闸：关闭时任何租户策略都不能开启能力。
	// 写路径、导出选项与导出入口都从这个值出发，再叠加租户策略与灰度。
	AnimationEnabled bool
	// AnimationRolloutPercent 是租户未配置策略时的默认灰度百分比（0–100）。
	// nil = 100，即「部署开了闸就等于所有租户可用」，与引入租户策略之前行为一致；
	// 生产建议显式设 0 再逐个开租户（见 openspec/changes/animation-track-editor/design.md ADR-3）。
	// 用指针而不是 int：零值 0 会被误读成"默认全关"，而这个结构体在测试里到处被字面量构造。
	AnimationRolloutPercent *int
	// AnimationRolloutSalt 是分桶盐。不得随灰度批次轮换——改 salt 等于重新洗牌，
	// 会把已经吃到灰度的租户踢回未开放状态（ADR-4）。
	AnimationRolloutSalt string
	// AnimationProbe 探测渲染服务此刻是否可达，供导出选项端点回答"这次能不能出动画"。
	// nil = 该部署没有渲染服务，导出选项端点会明确返回 renderer_not_configured
	// （不是"端点不存在"——前端要据此把选项置灰并说明原因，而不是当成接口 404）。
	AnimationProbe AnimationProbe
	// AnimationRenderer/AnimationAssets 不再参与单页预览（预览在浏览器里播放）。
	// 字段保留，避免旧的构造点编译失败；传 nil 不影响预览。导出仍由 AnimationProbe 回答。
	AnimationRenderer *render.Client
	AnimationAssets   app.AssetPublisher
	// AnimationPreviewReason 非空时预览路由仍注册，但返回 503 preview_unavailable。
	// 目前只有动画总闸关闭（animation_disabled）会走到这里。渲染地址缺失不再关闭预览。
	AnimationPreviewReason string
	// AnimationPreviewBudget 覆盖单页预览的预算（0 = 默认 3s）。
	// 渲染耗时随部署硬件差异很大，硬编码会让慢机器上的预览恒定超时；
	// 具体夹紧规则见 AnimationPreviewer.WithBudget。
	AnimationPreviewBudget time.Duration
	Gateway                gateway.StoreResolver
	ScriptSources          app.ScriptSourceStore
	VoiceSettings          app.VoiceSettingsStore
	// VoiceClones 是"我的音色"（声音克隆资产）存储；nil 时不注册克隆路由。
	VoiceClones app.VoiceCloneStore
	// VoicePreviewProvider 覆盖音色试听的 TTS 供应商（测试与离线部署）。
	// nil 时按租户缺省 TTS 网关构建 —— 与配音 worker 同一条解析路径，
	// 保证"试听听到的"就是"成片会用的"。
	VoicePreviewProvider tts.TTSProvider
	// 邮箱自助注册（B5-M4）：JWT 签发/校验密钥与密码全局 pepper，均来自环境变量，不落库。
	JWTSecret      string
	PasswordPepper string
	// WS2/WS3：邮件发送器（注册验证/密码重置）；nil 时对应流程降级为记录链接到日志。
	Mailer mail.Sender
	// TrustProxy 为 true 时信任 X-Forwarded-For/Proto（置于受控反向代理之后）。
	TrustProxy bool
	// RequireEmailVerified 为 true 时未验证邮箱的账号禁止登录（默认软提示）。
	RequireEmailVerified bool
	// Logger 供认证流程记录降级/发送失败等。
	Logger *log.Logger
	// PriceVersion 是当前定价表版本，写入新租户默认配额行的 price_version。
	PriceVersion string
	// Messages 是消息服务配置（发件箱/短信网关）；为 nil 时相关端点返回 503。
	Messages messaging.Store
	// WebRoot 指向前端构建产物目录（vite build 输出）。非空时由 Go 直接托管静态资源与
	// SPA history 兜底 —— 单二进制部署无需 nginx。
	WebRoot string
	// WebFS 是内嵌的前端构建产物（go:embed，见 web 包），WebRoot 为空时作为兜底；
	// 两者皆空 = 维持旧行为，由外部反代托管前端。
	WebFS fs.FS
}

// NewHandler builds the HTTP surface. Health checks intentionally bypass auth;
// all RPC routes are protected by AuthMiddlewareWithOptions. When objects is the local
// backend, signed object endpoints under /ppts/object serve direct reads/writes
// for local:// presigned URLs (single-node development).
func NewHandler(projects project.ProjectStore, uploads upload.Store, scripts narration.Store, jobs JobStore, artifacts artifact.Store, objects objectstore.ObjectStore, pool *pgxpool.Pool, opts ...Options) http.Handler {
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	mux := http.NewServeMux()
	// 探活必须真的探：此处原先恒返回 200 "ok"，DB 挂掉时负载均衡仍会把流量打进来。
	// 错误详情只进日志、不进响应体 —— /healthz 免鉴权，返回体对全网可见。
	//
	// pool 必须判 nil 后再赋给接口字段：直接赋值会把 (*pgxpool.Pool)(nil) 变成一个
	// 非 nil 的接口值，随后的 Ping 调用直接 panic（SQLite profile 下 pool 恒为 nil）。
	checker := HealthChecker{Objects: objects, Logger: opt.Logger}
	if pool != nil {
		checker.Pool = pool
	}
	mux.HandleFunc("GET /healthz", healthHandler(checker))
	// fail-closed：expvar 默认导出 memstats、**完整命令行**（可能含启动参数中的密钥）以及全部
	// 业务计数（含认证事件分布）。缺失保护不是"少一层防护"，而是可直达的秘密泄漏面，
	// 因此与"忘了配 token"必须区分开：默认要求 PPTS_METRICS_TOKEN 的 Bearer 校验，
	// 仅当显式 PPTS_DEBUG_VARS_PUBLIC=true（与 PPTS_AUTH_DEV_HEADERS 同构）才放行匿名读取。
	mux.HandleFunc("GET /debug/vars", func(w http.ResponseWriter, r *http.Request) {
		if !observability.DebugVarsPublic() {
			if !metricsTokenOK(r) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		expvar.Handler().ServeHTTP(w, r)
	})
	// Prometheus 指标：可选 token 保护（PPTS_METRICS_TOKEN）。未配置 token 时按内网抓取放行，
	// 部署时应置于内网或反向代理鉴权之后（见 runbook）。
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		if !metricsTokenOK(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		observability.PrometheusHandler().ServeHTTP(w, r)
	})
	// 按需 pprof：默认**完全不挂载**。
	//
	// 不采用 `_ "net/http/pprof"` 的惯用写法：那会把诊断端点注册到 http.DefaultServeMux，
	// 一旦进程里有别的组件用到默认 mux（或未来有人 http.ListenAndServe 了它），端点就被间接
	// 暴露出去，且没有任何开关能关掉。这里显式注册到本 handler 自己的 mux，并受双重条件约束：
	//  1. PPTS_PPROF 必须显式开启（默认关闭）；
	//  2. 请求必须过 metricsTokenOK —— 与 /debug/vars、/metrics 同一道门。
	// heap/goroutine profile 会导出堆内容与调用栈（可能含请求数据片段），裸挂等同长期开放
	// 一个敏感读取面，因此"忘记配令牌"必须落在不放行这一侧。
	if pprofEnabled() {
		guard := func(next http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				if !metricsTokenOK(r) {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				next(w, r)
			}
		}
		mux.HandleFunc("GET /debug/pprof/", guard(pprof.Index))
		mux.HandleFunc("GET /debug/pprof/cmdline", guard(pprof.Cmdline))
		mux.HandleFunc("GET /debug/pprof/profile", guard(pprof.Profile))
		mux.HandleFunc("GET /debug/pprof/symbol", guard(pprof.Symbol))
		mux.HandleFunc("GET /debug/pprof/trace", guard(pprof.Trace))
	}
	// fail-closed：开发头只能由 DevHeaders 显式开启，不再因 opt.Auth == nil自动放行。
	// "忘记配 secret" 与 "有意开本地调试" 绝不能是同一种后果——前者是生产事故。
	allowDevHeaders := opt.DevHeaders
	if allowDevHeaders {
		observability.SetAuthDevHeadersActive(true)
	}
	auth := func(handler http.Handler) http.Handler {
		return AuthMiddlewareWithOptions(handler, AuthOptions{TenantStatus: opt.TenantStatus, Authenticator: opt.Auth, AllowDevHeaders: allowDevHeaders, LocalPrincipal: opt.LocalPrincipal, TrustProxy: opt.TrustProxy})
	}
	// 能力判定只构造一次，四处入口共用：写规格、导出选项、REST 导出、RPC 导出。
	// 各构造一份也不是不行（判定是纯函数），但共用一份能保证灰度盐与默认百分比不会在某处漏配。
	// 位置必须在这几个服务注册之前：RPC 导出同样要按套餐夹分辨率、加水印（ADR-029 ②）。
	animationGate := newTenantAnimationGate(opt.Policy, animation.GateConfig{
		DeployEnabled:  opt.AnimationEnabled,
		DefaultPercent: rolloutPercentOrDefault(opt.AnimationRolloutPercent),
		Salt:           opt.AnimationRolloutSalt,
	})
	projectSvc := NewProjectService(projects, objects, opt.Members, opt.Audit, project.NewPgSlideNotesStore(objects))
	playbackSvc := NewPlaybackService(jobs, objects).WithProjectACL(projects, opt.Members, opt.Audit)
	path, handler := pptsv1connect.NewProjectServiceHandler(projectSvc, handlerOpts...)
	mux.Handle(path, auth(handler))
	path, handler = pptsv1connect.NewUploadServiceHandler(NewUploadService(app.NewUploadService(uploads, projects, jobs, objects), objects, opt.Members, opt.Audit).WithProjectACL(projects), handlerOpts...)
	mux.Handle(path, auth(handler))
	// M3 ⑥：无备注页讲稿来源存储（pool 可用时启用；nil 时端点返回 feature_disabled）。
	scriptSources := opt.ScriptSources
	if scriptSources == nil && pool != nil {
		scriptSources = app.NewScriptSourceStore(pool)
	}
	path, handler = pptsv1connect.NewScriptServiceHandler(NewScriptService(scripts, jobs, opt.Members, scriptSources).WithProjectACL(projects, opt.Audit), handlerOpts...)
	mux.Handle(path, auth(handler))
	path, handler = pptsv1connect.NewNarrationServiceHandler(NewNarrationGenerationService(scripts, jobs, projects, objects, opt.Quota, opt.Policy, opt.Members, opt.Audit).WithVoiceSettings(opt.VoiceSettings), handlerOpts...)
	mux.Handle(path, auth(handler))
	path, handler = pptsv1connect.NewExportServiceHandler(NewExportService(jobs, artifacts, objects, opt.Members, opt.Audit, animationGate).WithProjectACL(projects), handlerOpts...)
	mux.Handle(path, auth(handler))
	path, handler = pptsv1connect.NewPlaybackServiceHandler(playbackSvc, handlerOpts...)
	mux.Handle(path, auth(handler))
	path, handler = pptsv1connect.NewJobServiceHandler(NewJobService(jobs, opt.Quota, opt.Audit, opt.Members).WithProjectACL(projects, opt.Members, opt.Audit), handlerOpts...)
	mux.Handle(path, auth(handler))
	if opt.Usage != nil && opt.Policy != nil {
		path, handler = pptsv1connect.NewTenantServiceHandler(NewTenantService(opt.Usage, opt.Policy, opt.Members, opt.Audit, opt.Lifecycle, objects, opt.Storage, opt.Archive), handlerOpts...)
		mux.Handle(path, auth(handler))
	}
	if opt.Pronunciation != nil {
		NewPronunciationHandler(opt.Pronunciation).Register(mux, auth)
	}
	if opt.ContextRule != nil {
		NewContextRuleHandler(opt.ContextRule).Register(mux, auth)
	}
	// 动画规格（M1）：REST，与 /api/context-rules 同形；store 为 nil 时整个端点不注册。
	// 规格读写与预览共用同一个 resolver：页时长与元素分类只能有一份口径，
	// 否则"保存时校验用的时长"与"预览渲出的时长"可能是两个数。
	animationPages := newAnimationResolver(projects, objects, scripts, jobs)
	NewAnimationHandlerWithGate(opt.Animation, animationPages, animationGate).
		WithPrefill(jobs, objects).
		WithDeck(animationPages).
		Register(mux, auth)
	// 单页预览（3.3）：逐页编辑器"改完立刻看一眼"的入口。只编译被请求的那一页，
	// 由浏览器播放。动画总闸关闭时换成"未启用"降级实例：路由照常挂载，POST 明确 503、
	// GET 能力探测说明原因，而不是让请求落到 404 后被前端翻成一句无从下手的"预览失败"。
	// 渲染服务和页图目录不是预览的依赖：缺了它们导出不可用，预览仍然要能播。
	var previewer *AnimationPreviewer
	if opt.AnimationPreviewReason != "" {
		previewer = NewAnimationPreviewerUnavailable(opt.AnimationPreviewReason, opt.AnimationPreviewBudget)
	} else {
		previewer = NewAnimationPreviewer(opt.Animation, objects, jobs, opt.AnimationAssets, opt.AnimationRenderer, animationPages)
		if previewer == nil {
			previewer = NewAnimationPreviewerUnavailable(PreviewReasonDisabled, opt.AnimationPreviewBudget)
		}
	}
	previewer.WithBudget(opt.AnimationPreviewBudget).Register(mux, auth)
	// 导出选项探测（3.4）：回答"这次导出能不能出动画"以及逐页规格身份。
	// 与动画规格端点分开挂载：写路径关闭（AnimationEnabled=false）时导出仍应能判定不可用并说明原因，
	// 所以这里不因 enabled=false 就不注册路由。
	NewExportOptionsHandler(opt.Animation, objects, projects, opt.Members, animationGate, opt.AnimationProbe).Register(mux, auth)
	// 网关路由始终注册：未配置 AES 密钥时 store 为 nil，handler 返回明确 503 feature_disabled，
	// 避免此前漏挂导致的静默 404。
	NewGatewayHandler(opt.Gateway, opt.Members, opt.Audit).Register(mux, auth)
	// 消息服务配置（发件箱/短信网关）：未配置 AES 密钥时统一 503。
	NewMessageHandler(opt.Messages, opt.Members, opt.Audit, authSettingsFromEnv(opt.PriceVersion).operatorIDs).Register(mux, auth)
	// 公开区路由（匿名只读 + 受保护写/审核）；B3 播放清单依赖 jobs。
	// 注：此前提交漏挂此调用，导致公开区/B3 端点从未生效，本轮补回。
	if pool != nil {
		registerPublicRoutes(mux, public.NewPGStore(pool), objects, opt.Members, jobs, auth, opt.Audit)
	} else {
		// SQLite 单租户 profile 不提供公开区（无发布/审核/多租户）。显式返回 JSON 503，
		// 否则 GET /public|/showcase 会落到 SPA 兜底返回 HTML，前端 JSON 解析报
		// "Unexpected token '<'"（公开区加载失败）。
		mux.HandleFunc("/public/", featureDisabledHandler("public area"))
		mux.HandleFunc("/showcase/", featureDisabledHandler("public area"))
	}
	// 邮箱/手机自助注册（B5-M4）：注册/登录/验证/重置/登出端点。pool 为 nil 时不挂载（测试桩）。
	if pool != nil {
		settings := authSettingsFromEnv(opt.PriceVersion)
		// P2-B1：限流计数走共享后端，共享存储不可用时退回进程内并置降级指标。
		// 请求限流共用后端；每日成功注册计数与账号创建在同一数据库事务中提交。
		rateBackend := rateLimitBackend(pool, opt.Logger)
		startRateLimitPurge(rateBackend, opt.Logger)
		authDeps := &authDeps{
			pool:                 pool,
			store:                newAuthStore(pool),
			jwtSecret:            opt.JWTSecret,
			pepper:               opt.PasswordPepper,
			mailer:               opt.Mailer,
			baseURL:              config.String("PPTS_PUBLIC_BASE_URL", ""),
			limits:               newAuthLimits(defaultAuthRateConfig(), rateBackend),
			trustProxy:           opt.TrustProxy,
			requireEmailVerified: opt.RequireEmailVerified,
			logger:               opt.Logger,
			dummy:                precomputeDummyHash(),
			settings:             settings,
			quota:                opt.UsageStore,
			audit:                opt.Audit,
			senderForTenant: func(ctx context.Context, tenantID string) (mail.Sender, error) {
				if opt.Messages == nil {
					return nil, messaging.ErrNotFound
				}
				return opt.Messages.ResolveSender(ctx, tenantID)
			},
		}
		registerAuthRoutes(mux, authDeps)
		registerTenantInviteRoutes(mux, authDeps, opt.Members, auth)
		// 修改密码需已认证，独立于公开注册/登录端点用 auth 中间件挂载。
		mux.Handle("POST /auth/change-password", auth(http.HandlerFunc(authDeps.handleChangePassword)))
	}
	// 运营商后台：仅 PPTS_OPERATOR_USER_IDS 中的用户可访问。优先取显式 TenantAdmin，
	// 兼容仅设置 TenantStatus 的既有测试；store 未提供或 operator 未配置时由
	// registerAdminRoutes 内部在 auth 后返回 JSON 503，绝不落入 SPA HTML。
	adminTenantStore := opt.TenantAdmin
	if adminTenantStore == nil {
		if ta, ok := opt.TenantStatus.(TenantAdminStore); ok {
			adminTenantStore = ta
		}
	}
	registerAdminRoutes(mux, &adminDeps{
		operatorIDs: authSettingsFromEnv(opt.PriceVersion).operatorIDs,
		tenants:     adminTenantStore,
		quota:       opt.UsageStore,
		logger:      opt.Logger,
	}, auth)
	registerSessionRoutes(mux, auth, opt, pool)
	// 单租户本地模式（SQLite profile）：暴露 /auth/config 告知前端"无需登录"，
	// 前端据此以固定本地身份自动进入，跳过登录页。local=true 时 email_password 恒 false。
	if opt.LocalPrincipal != nil {
		local := *opt.LocalPrincipal
		mux.HandleFunc("GET /auth/config", func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{
				"email_password": false,
				"local":          true,
				"tenant_id":      local.TenantID,
				"tenant_name":    local.TenantName,
				"user_id":        local.UserID,
				// 单租户本地模式即个人账号（1 个成员）→ 前端隐藏成员管理入口。
				"tenant_type": accountTypePersonal,
			})
		})
	}
	// 核心创作辅助路由（待确认稿计数 + stale 信号），供生成面板前置检查（C-5）。
	registerNarrationRoutes(mux, scripts, opt.Members, projects, opt.Audit, auth)
	// 项目级讲稿列表：避免编辑器逐页探测不存在的讲稿导致大量 404。
	registerScriptRoutes(mux, scripts, opt.Members, projects, opt.Audit, opt.Gateway, auth)
	// 成品列表路由（按项目列出产物，前端按快照聚合），供成品与版本页展示与下载（B3-M1）。
	registerArtifactRoutes(mux, artifacts, opt.Members, projects, opt.Audit, jobs, objects, auth)
	// 首页/项目卡片批量摘要：一次请求替代逐项目多接口扇出，封面下发缩略图。
	registerProjectSummaryRoutes(mux, &projectSummaryDeps{
		jobs: jobs, objects: objects, scripts: scripts, artifacts: artifacts,
		projects: projects, members: opt.Members, recorder: opt.Audit, auth: auth,
	})
	// 扩展产物格式导出（html_bundle，M6-1）：REST，绕过 proto enum（沿用既有 REST 契约）。
	NewBundleExportHandler(jobs, opt.Members, opt.Audit, opt.Animation, animationGate, opt.AnimationProbe, objects, opt.UsageStore).WithProjectACL(projects, opt.Audit).Register(mux, auth)
	// 核心创作编辑器辅助路由（真实渲染缩略图/预览 + 无备注页来源，B2 M2/M3）。
	registerEditorRoutes(mux, &editorDeps{
		jobs: jobs, objects: objects, scripts: scripts, scriptSources: scriptSources,
		voiceSettings: opt.VoiceSettings, gateways: opt.Gateway,
		projects: projects, members: opt.Members, recorder: opt.Audit, auth: auth,
	})
	// 编辑器首屏与配音清单聚合：一次请求拿齐页面、渲染图与（含 AAC Web 音频 URL 的）播放清单。
	registerEditorBootstrapRoutes(mux, &editorBootstrapDeps{
		projectSvc: projectSvc, playbackSvc: playbackSvc, jobs: jobs, objects: objects,
		projects: projects, members: opt.Members, recorder: opt.Audit,
	}, auth)
	// 克隆音色解析器：项目级音色试听与「我的音色」试听共用同一套 clone: 前缀解析。
	var cloneResolver func(ctx context.Context, tenantID, voiceID string) (*app.VoiceCloneTarget, error)
	if opt.VoiceClones != nil && objects != nil {
		resolver := &app.VoiceCloneRefResolver{Store: opt.VoiceClones, Objects: objects}
		cloneResolver = resolver.Resolve
	}
	// 音色试听：一次性合成 120 字以内的样音，不落对象存储、不建任务。
	registerVoicePreviewRoutes(mux, voicePreviewDeps{
		gateways: opt.Gateway, provider: opt.VoicePreviewProvider, cloneResolver: cloneResolver,
		projects: projects, members: opt.Members, recorder: opt.Audit,
		limiter: newSharedLimiter(rateLimitBackend(pool, opt.Logger), "voice_preview", time.Hour, config.Int("PPTS_VOICE_PREVIEW_PER_HOUR", 30)),
		usage:   opt.UsageStore, priceVersion: opt.PriceVersion,
	}, auth)
	// 我的音色（声音克隆）：资产 CRUD + 样本上传 + 克隆试听。
	registerVoiceCloneRoutes(mux, voiceCloneDeps{
		store: opt.VoiceClones, objects: objects, gateways: opt.Gateway,
		provider: opt.VoicePreviewProvider, members: opt.Members, recorder: opt.Audit,
	}, auth)
	// 任务详情辅助路由（范围/受影响页/输入版本/执行步骤/traceId，B4-M6a）。
	jobACL := projectACLCfg{projects: projects, members: opt.Members, recorder: opt.Audit}
	registerJobDetailRoutes(mux, jobs, jobDocumentLabels{projects: projects, objects: objects}, auth, jobACL)
	// 任务列表筛选/排序/翻页（阶段筛选 + 多键排序 + keyset 游标，B4-M6b）。
	registerJobListRoutes(mux, jobs, auth, jobACL)
	// 成员档案富字段列表/编辑（原生 HTTP，绕过 proto，成员页展示 用户名/姓名/性别/出生年月/邮箱/电话/创建时间）。
	registerMemberRoutes(mux, opt.Members, auth)
	// 源版本历史只读端点（原生 HTTP，绕过 proto）：GET /projects/{pid}/revisions，供版本抽屉查看历史版本。
	registerRevisionRoutes(mux, projects, opt.Members, project.NewPgSlideNotesStore(objects), objects, opt.Audit, auth)
	// 源版本 diff 端点（V4.0 §7.1 增强）：GET /projects/{pid}/revisions/{revA}/diff/{revB}
	registerDiffRevisionRoutes(mux, projects, objects, opt.Members, opt.Audit, auth)
	// 标签 + 分组体系（#94，原生 HTTP 绕过 proto）：tags/folders/project_tags 的增删改查与项目归属。
	registerTagFolderRoutes(mux, projects, opt.Members, opt.Audit, auth)
	// 私密分享与协作者（#95，原生 HTTP 绕过 proto）：协作者 CRUD + 分享链接 + 匿名最小字段播放链路。
	registerCollabRoutes(mux, projects, opt.Members, jobs, objects, opt.PasswordPepper, opt.Audit, auth)
	// 成品级分享（M6-3）：/s/{token} 在线打开**某一版成片**。锚点是 artifact 而不是 project——
	// 项目内容会变，客户手里的链接不该悄悄换内容。与上一条并存：两者分享的东西不同。
	//
	// 用类型断言而不是改 NewHandler 签名：分享链接存储与成品存储由同一个 PGStore/SQLiteStore
	// 实现，但测试里的 Store 替身不必也实现它。断言失败时分享路由整体不挂，静态包导出不受影响。
	if shares, ok := artifacts.(artifact.ShareLinkStore); ok {
		registerArtifactShareRoutes(mux, artifacts, shares, projects, opt.Members, opt.PasswordPepper, opt.Audit, auth)
		registerArtifactShareAnonRoutes(mux, shares, objects, opt.PasswordPepper, opt.Audit)
	}
	if parser, ok := objects.(signedURLParser); ok {
		objHandler := &signedObjectHandler{objects: objects, parser: parser}
		// 读写**不套** auth()：这两个端点实现的是预签名直传语义，令牌即授权
		// （HMAC-SHA256 绑定 tenant/key/op/expiry，见 internal/integrations/objectstore/sign.go），
		// 浏览器直传时不携带会话凭证，套会话鉴权只会让上传整体失败。
		mux.HandleFunc("GET /ppts/object/{key...}", func(w http.ResponseWriter, r *http.Request) {
			objHandler.serve(objectstore.OpRead, w, r)
		})
		mux.HandleFunc("PUT /ppts/object/{key...}", func(w http.ResponseWriter, r *http.Request) {
			objHandler.serve(objectstore.OpWrite, w, r)
		})
		// Web 播放压缩音频：与 /ppts/object 相同的 HMAC 能力令牌授权（令牌即授权），首次请求转码并缓存 .m4a。
		mux.Handle("GET /ppts/audio-web/{key...}", newWebAudioHandler(objects, parser))
		// DELETE 是「验签通过即可删除任意对象」的写面，而全仓没有任何签发方产出 OpDelete 令牌
		// （S3 后端显式返回 ErrOperationNotSupported），即这条能力当前无人使用。
		// 按 Phase 0 治理原则默认关闭：留一个没人走的攻击面没有收益，需要时显式开启。
		if objectDeleteEnabled() {
			log.Printf("api: /ppts/object DELETE enabled via PPTS_OBJECT_ALLOW_DELETE (no signer issues OpDelete today; verify before relying on it)")
			mux.HandleFunc("DELETE /ppts/object/{key...}", func(w http.ResponseWriter, r *http.Request) {
				objHandler.serve(objectstore.OpDelete, w, r)
			})
		}
	}
	// SPA 兜底：WebRoot 或内嵌 WebFS 非空时由 Go 直接托管前端构建产物（单二进制部署，替代 nginx）。
	// "/" 是最宽泛的模式：Go 1.22+ ServeMux 让更具体的已注册路由优先，故不会遮蔽任何 API。
	switch {
	case opt.WebRoot != "":
		mux.Handle("/", spaFallbackHandler(os.DirFS(opt.WebRoot)))
	case opt.WebFS != nil:
		mux.Handle("/", spaFallbackHandler(opt.WebFS))
	}
	return SessionOriginGuard(mux, opt.TrustProxy)
}

// metricsTokenOK 复用 observability.MetricsTokenOK（fail-closed；未配置 token 一律拒绝）。
//
// 与旧行为相反：旧实现把"忘记配置"当成"内网放行"，于是最常见的部署形态恰恰是裸露的
// 那一档。需要内网匿名抓取时应由反向代理承担鉴权，而不是让默认值替运维做决定——
// 这与 Phase 0 的 fail-closed 原则一致。server / worker 两进程共用同一判定，
// 避免各自进程内的 expvar 指标口径漂移。
func metricsTokenOK(r *http.Request) bool {
	return observability.MetricsTokenOK(r)
}

// pprofEnabled 指示是否挂载 Go 运行时诊断端点。
//
// 默认关闭：profile/heap/goroutine 会导出堆内容与调用栈，其中可能夹带真实请求数据，
// 默认挂载等于长期开放一个敏感读取面。开启后仍须通过 metricsTokenOK 的 Bearer 校验
// （见 NewHandler 内的挂载处）。
func pprofEnabled() bool {
	return config.Bool("PPTS_PPROF", false)
}

// objectDeleteEnabled 指示是否挂载 DELETE /ppts/object。默认关闭：当前无签发方产出 OpDelete
// 令牌，挂载它等于为一个没人用的写面平添风险（详见 NewHandler 内注释）。
func objectDeleteEnabled() bool {
	return config.Bool("PPTS_OBJECT_ALLOW_DELETE", false)
}

// featureDisabledHandler 为当前部署未挂载的功能路径返回明确的 JSON 503（code=feature_disabled），
// 取代 SPA 兜底返回 HTML —— 后者会让前端把 "<!doctype html>" 当 JSON 解析并报
// "Unexpected token '<'"，掩盖"该功能在本部署不可用"的真实原因。
func featureDisabledHandler(feature string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"code":    "feature_disabled",
			"message": feature + " is not available in this deployment",
		})
	}
}

// hashedAssetPrefix 是 vite 构建输出的哈希资源目录：文件名内嵌内容哈希，可长期强缓存。
const hashedAssetPrefix = "/assets/"

// spaFallbackHandler 为 SPA 提供 history 路由兜底：
// 真实静态资源（带扩展名）命中则返回、未命中 404；其余 GET/HEAD 请求返回 index.html 交由客户端路由接管。
// 系统/API/对象存储前缀一律放行 404，避免与已注册路由冲突。
// HEAD 与 GET 同权（原 nginx 拓扑支持 HEAD，CDN/代理常用它探测静态资源）。
// fsys 可以是 os.DirFS(webRoot)（外部目录）或内嵌 embed.FS（单二进制分发）。
func spaFallbackHandler(fsys fs.FS) http.HandlerFunc {
	fileServer := http.FileServer(http.FS(fsys))
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		p := r.URL.Path
		// /admin 是前端运营页路由；/admin/ 下的子路径是管理端 API，未命中已挂路由时返回 404 而非 HTML。
		if strings.HasPrefix(p, "/ppts/object") || strings.HasPrefix(p, "/ppts/audio-web") || strings.HasPrefix(p, "/healthz") || strings.HasPrefix(p, "/debug") || strings.HasPrefix(p, "/admin/") {
			http.NotFound(w, r)
			return
		}
		if ext := path.Ext(p); ext != "" {
			// fs.ValidPath 要求无前导斜杠的相对路径。
			name := path.Join(strings.TrimPrefix(p, "/"))
			if fi, err := fs.Stat(fsys, name); err == nil && !fi.IsDir() {
				// 接替 nginx 原先的 expires 1y / immutable：只对 /assets/ 下的内容哈希文件生效，
				// 避免像旧 nginx 规则那样把 favicon.svg 这类非哈希资源也缓存一年。
				if strings.HasPrefix(p, hashedAssetPrefix) {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "public, max-age=3600")
				}
				if isPrecompressibleExt(ext) {
					w.Header().Set("Vary", "Accept-Encoding")
					if servePrecompressedStatic(w, r, fsys, name) {
						return
					}
				}
				fileServer.ServeHTTP(w, r)
				return
			}
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		// index.html 不带内容哈希：要求每次使用前验证，保证发新版后立即引用新哈希资源。
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, fsys, "index.html")
	}
}

func isPrecompressibleExt(ext string) bool {
	switch ext {
	case ".js", ".mjs", ".css", ".json", ".svg", ".html":
		return true
	default:
		return false
	}
}

// servePrecompressedStatic 下发构建期生成的 .br / .gz 旁路文件。
// Content-Type 必须按原始文件名推导（如 text/javascript），Content-Length 则由 ServeContent
// 按压缩文件实际大小写出；ServeContent 同步执行完后立即关闭文件句柄。
func servePrecompressedStatic(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) bool {
	type candidate struct{ enc, suffix string }
	cands := make([]candidate, 0, 2)
	if acceptsEncoding(r.Header, "br") {
		cands = append(cands, candidate{"br", ".br"})
	}
	if acceptsEncoding(r.Header, "gzip") {
		cands = append(cands, candidate{"gzip", ".gz"})
	}
	for _, c := range cands {
		compressedName := name + c.suffix
		fi, err := fs.Stat(fsys, compressedName)
		if err != nil || fi.IsDir() {
			continue
		}
		f, err := fsys.Open(compressedName)
		if err != nil {
			continue
		}
		rs, ok := f.(io.ReadSeeker)
		if !ok {
			_ = f.Close()
			continue
		}
		w.Header().Set("Content-Encoding", c.enc)
		http.ServeContent(w, r, path.Base(name), fi.ModTime(), rs)
		_ = f.Close()
		return true
	}
	return false
}

// acceptsEncoding 解析 Accept-Encoding（支持大小写、q=0 拒绝与通配符 *），防止把显式禁用 br 的客户端发 br。
func acceptsEncoding(h http.Header, target string) bool {
	for _, headerVal := range h.Values("Accept-Encoding") {
		for _, item := range strings.Split(headerVal, ",") {
			parts := strings.Split(item, ";")
			name := strings.ToLower(strings.TrimSpace(parts[0]))
			if name != target && name != "*" {
				continue
			}
			allowed := true
			for _, param := range parts[1:] {
				kv := strings.SplitN(strings.TrimSpace(param), "=", 2)
				if len(kv) != 2 || !strings.EqualFold(kv[0], "q") {
					continue
				}
				if q, err := strconv.ParseFloat(strings.TrimSpace(kv[1]), 64); err == nil && q <= 0 {
					allowed = false
				}
			}
			if allowed {
				return true
			}
		}
	}
	return false
}
