package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/F31/ppts/internal/audit"
	"github.com/F31/ppts/internal/gateway"
	"github.com/F31/ppts/internal/integrations/customhttp"
	"github.com/F31/ppts/internal/membership"
)

// GatewayHandler 提供模型网关管理 HTTP CRUD 端点（admin only，G3 可视化配置）。
type GatewayHandler struct {
	store       gateway.StoreResolver
	members     membership.Reader
	audit       audit.Store
	operatorIDs map[string]bool
}

// NewGatewayHandler 创建网关管理 handler。
func NewGatewayHandler(store gateway.StoreResolver, members membership.Reader, auditStore audit.Store) *GatewayHandler {
	return &GatewayHandler{store: store, members: members, audit: auditStore, operatorIDs: authSettingsFromEnv("").operatorIDs}
}

func (h *GatewayHandler) Register(mux *http.ServeMux, auth func(http.Handler) http.Handler) {
	// 网关经 AES 密钥启用；未配置密钥时 store 为 nil，路由仍注册但统一返回
	// 明确的 503 feature_disabled，避免静默 404（此前 if opt.Gateway!=nil 漏挂导致 404）。
	if h.store == nil {
		disabled := auth(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"code":    "feature_disabled",
				"message": "model gateway disabled: set PPTS_GATEWAY_AES_KEY_BASE64 (32-byte base64 AES-256 key) to enable",
			})
		}))
		mux.Handle("GET /api/model-gateways", disabled)
		mux.Handle("POST /api/model-gateways", disabled)
		mux.Handle("PUT /api/model-gateways/{name}", disabled)
		mux.Handle("DELETE /api/model-gateways/{name}", disabled)
		mux.Handle("POST /api/model-gateways/{name}/set-default", disabled)
		mux.Handle("POST /api/model-gateways/{name}/test", disabled)
		mux.Handle("GET /api/model-gateways/catalog", disabled)
		return
	}
	mux.Handle("GET /api/model-gateways/catalog", auth(http.HandlerFunc(h.catalog)))
	mux.Handle("GET /api/model-gateways", auth(http.HandlerFunc(h.list)))
	mux.Handle("POST /api/model-gateways", auth(http.HandlerFunc(h.create)))
	mux.Handle("PUT /api/model-gateways/{name}", auth(http.HandlerFunc(h.update)))
	mux.Handle("DELETE /api/model-gateways/{name}", auth(http.HandlerFunc(h.delete)))
	mux.Handle("POST /api/model-gateways/{name}/set-default", auth(http.HandlerFunc(h.setDefault)))
	mux.Handle("POST /api/model-gateways/{name}/test", auth(http.HandlerFunc(h.test)))
}

type gatewayRequest struct {
	Kind string `json:"kind"`
	// OriginalKind 仅在编辑时切换类型（tts<->llm）时携带，标识迁移前的类型；
	// 为空表示不切换类型（向后兼容）。
	OriginalKind string `json:"originalKind"`
	Name         string `json:"name"`
	Provider     string `json:"provider"`
	BaseURL      string `json:"baseUrl"`
	APIKey       string `json:"apiKey"`
	Model        string `json:"model"`
	VisionModel  string `json:"visionModel"`
	Voice        string `json:"voice"`
	SampleRate   int    `json:"sampleRate"`
	// Options 是协议级非机密配置（custom_http 的请求模板/响应提取等）。
	Options   *customhttp.Config `json:"options,omitempty"`
	IsDefault *bool              `json:"isDefault,omitempty"`
	Enabled   *bool              `json:"enabled,omitempty"`
	Version   int                `json:"version"`
}

func (h *GatewayHandler) requireAdmin(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, `{"code":"unauthenticated","message":"missing principal"}`, http.StatusUnauthorized)
		return p, false
	}
	switch r.URL.Query().Get("scope") {
	case "", "tenant":
		// 默认保持当前租户语义，不接受客户端指定任意 tenant_id。
		if p.TenantID == gateway.PlatformTenantID && !h.operatorIDs[p.UserID] {
			http.Error(w, `{"code":"forbidden","message":"operator privilege required"}`, http.StatusForbidden)
			return Principal{}, false
		}
	case "platform":
		if !h.operatorIDs[p.UserID] {
			http.Error(w, `{"code":"forbidden","message":"operator privilege required"}`, http.StatusForbidden)
			return Principal{}, false
		}
		p.TenantID = gateway.PlatformTenantID
		return p, true
	default:
		http.Error(w, `{"code":"invalid","message":"invalid gateway scope"}`, http.StatusBadRequest)
		return Principal{}, false
	}
	if h.members != nil {
		role, err := getRoleCached(r.Context(), h.members, p.TenantID, p.UserID)
		if errors.Is(err, membership.ErrNotFound) {
			http.Error(w, `{"code":"forbidden","message":"no role granted in tenant"}`, http.StatusForbidden)
			return Principal{}, false
		}
		if err != nil {
			http.Error(w, `{"code":"internal","message":"failed to load role"}`, http.StatusInternalServerError)
			return Principal{}, false
		}
		if roleRank(role) < roleRank(membership.RoleAdmin) {
			http.Error(w, `{"code":"forbidden","message":"admin role required"}`, http.StatusForbidden)
			return Principal{}, false
		}
	}
	return p, true
}

// gatewayView 是管理面响应：在存储模型上附加「来源」，让前端区分本租户配置与平台共享配置。
// 不写进 gateway.Gateway——Source 是管理面视角，Store 的 List/Get 不该关心它出自哪一层。
type gatewayView struct {
	*gateway.Gateway
	Source string `json:"source"`
	// Protocol 是归一后的协议标识；Capabilities 是协议注册表声明并实际生效的能力清单。
	// 能力与协议判定统一由后端下发，前端不再自行硬编码 provider 名称分支。
	Protocol     string               `json:"protocol"`
	Capabilities []gateway.Capability `json:"capabilities"`
}

func newGatewayView(gw *gateway.Gateway, source string) *gatewayView {
	if gw == nil {
		return nil
	}
	return &gatewayView{
		Gateway:      gw,
		Source:       source,
		Protocol:     gateway.EffectiveProtocol(gw.Kind, gw.Provider, gw.BaseURL),
		Capabilities: gateway.CapabilitiesForConfig(gw.Kind, gw.Provider, gw.BaseURL, gw.Options),
	}
}

// catalog 返回协议目录（含类别、能力、默认模板与提示文案键），供模型服务页动态渲染。
func (h *GatewayHandler) catalog(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.requireAdmin(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kinds":     gateway.AllKinds(),
		"protocols": gateway.ProtocolCatalog(),
	})
}

const (
	gatewaySourceTenant   = "tenant"
	gatewaySourcePlatform = "platform"
)

func (h *GatewayHandler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requireAdmin(w, r)
	if !ok {
		return
	}
	kind := gateway.Kind(strings.TrimSpace(r.URL.Query().Get("kind")))
	kinds := gateway.AllKinds()
	if kind != "" {
		if _, ok := gateway.LookupKind(kind); !ok {
			http.Error(w, `{"code":"invalid","message":"kind must be tts, llm or asr"}`, http.StatusBadRequest)
			return
		}
		kinds = []gateway.Kind{kind}
	}
	// 空列表编码成 [] 而不是 null：前端拿到 null 时会分成"没配"和"请求失败"两种分支。
	out := make([]gatewayView, 0, 4)
	effective := map[string]any{}
	for _, k := range kinds {
		own, err := h.store.List(r.Context(), p.TenantID, k)
		if err != nil {
			http.Error(w, `{"code":"internal","message":"failed to list gateways"}`, http.StatusInternalServerError)
			return
		}
		seen := make(map[string]bool, len(own))
		for _, gw := range own {
			seen[gw.Name] = true
			out = append(out, *newGatewayView(gw, gatewaySourceTenant))
		}
		// 平台共享行只在租户作用域合并：平台视角看自己的列表，不该混进别人的行。
		//
		// 同 (kind,name) 已被租户行占用时跳过：运行时 Resolve/ResolveModel 都是租户行优先，
		// 列表若把两行同名都列出来，用户会以为平台那行也在生效，排查时反而被误导。
		if p.TenantID == gateway.PlatformTenantID {
			effective[string(k)] = effectiveDefaultFor(own, nil, gatewaySourcePlatform)
			continue
		}
		shared, err := h.store.List(r.Context(), gateway.PlatformTenantID, k)
		if err != nil {
			http.Error(w, `{"code":"internal","message":"failed to list gateways"}`, http.StatusInternalServerError)
			return
		}
		for _, gw := range shared {
			if seen[gw.Name] {
				continue
			}
			out = append(out, *newGatewayView(gw, gatewaySourcePlatform))
		}
		effective[string(k)] = effectiveDefaultFor(own, shared, gatewaySourceTenant)
	}
	writeJSON(w, http.StatusOK, map[string]any{"gateways": out, "effectiveDefaults": effective})
}

func (h *GatewayHandler) create(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requireAdmin(w, r)
	if !ok {
		return
	}
	var req gatewayRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		http.Error(w, `{"code":"invalid","message":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	gw, err := buildGateway(p.TenantID, &req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": err.Error()})
		return
	}
	wasDefault := req.IsDefault != nil && *req.IsDefault
	if wasDefault && !gw.Enabled {
		writeDefaultGatewayError(w, "禁用的模型不能设为默认，请先启用后再设为默认")
		return
	}
	gw.IsDefault = false
	if err := h.store.Create(r.Context(), gw, req.APIKey); err != nil {
		http.Error(w, `{"code":"internal","message":"failed to create gateway"}`, http.StatusInternalServerError)
		return
	}
	if wasDefault {
		if err := h.store.SetDefault(r.Context(), p.TenantID, gw.Name, gw.Kind); err != nil && !errors.Is(err, gateway.ErrNotFound) {
			http.Error(w, `{"code":"internal","message":"failed to set default"}`, http.StatusInternalServerError)
			return
		}
	}
	_ = h.record(r, p, "gateway.create", gw.Name, map[string]any{"kind": string(gw.Kind)})
	created, _ := h.store.Get(r.Context(), p.TenantID, gw.Name, gw.Kind)
	writeJSON(w, http.StatusCreated, map[string]any{"gateway": newGatewayView(created, gatewaySourceTenant)})
}

func (h *GatewayHandler) update(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requireAdmin(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	var req gatewayRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
		http.Error(w, `{"code":"invalid","message":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	if req.Version <= 0 {
		http.Error(w, `{"code":"invalid","message":"version is required for updates"}`, http.StatusBadRequest)
		return
	}
	kind, err := parseKind(req.Kind)
	if err != nil {
		http.Error(w, `{"code":"invalid","message":"`+err.Error()+`"}`, http.StatusBadRequest)
		return
	}
	// oldKind 默认与 kind 一致；仅当显式携带 originalKind 时才发生类型迁移（tts<->llm）。
	oldKind := kind
	if strings.TrimSpace(req.OriginalKind) != "" {
		oldKind, err = parseKind(req.OriginalKind)
		if err != nil {
			http.Error(w, `{"code":"invalid","message":"`+err.Error()+`"}`, http.StatusBadRequest)
			return
		}
	}
	// 以当前值合并请求字段：未提供的字段保持不变。
	cur, err := h.store.Get(r.Context(), p.TenantID, name, oldKind)
	if err != nil {
		if errors.Is(err, gateway.ErrNotFound) {
			http.Error(w, `{"code":"not_found","message":"gateway not found"}`, http.StatusNotFound)
			return
		}
		http.Error(w, `{"code":"internal","message":"failed to load gateway"}`, http.StatusInternalServerError)
		return
	}
	// 切换类别（tts<->llm）且未显式提交 provider 时，旧类别的协议标识（如 tts 的
	// custom_http / cosyvoice）不能直接套到新类别上：回落到目标类别的默认协议。
	nextProviderInput := valueOr(req.Provider, cur.Provider)
	if strings.TrimSpace(req.Provider) == "" && oldKind != kind && gateway.ValidateProtocolInput(kind, nextProviderInput) != nil {
		nextProviderInput = ""
	}
	if err := gateway.ValidateProtocolInput(kind, nextProviderInput); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": err.Error()})
		return
	}
	nextProvider := gateway.NormalizeProviderForKind(kind, nextProviderInput, valueOr(req.BaseURL, cur.BaseURL))
	var reqOptions *customhttp.Config
	if req.Options != nil {
		reqOptions = req.Options
	} else if oldKind == kind && nextProvider == gateway.ProviderCustomHTTP {
		// 同类更新且未提交 options 时保留原配置（custom_http 网关只改名称/超时等不会丢映射）。
		reqOptions = cur.Options
	}
	if err := validateGatewayBaseURL(valueOr(req.BaseURL, cur.BaseURL)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": err.Error()})
		return
	}
	opts, err := gateway.PrepareProtocolOptions(kind, nextProvider, valueOr(req.BaseURL, cur.BaseURL), reqOptions)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": err.Error()})
		return
	}
	gw := &gateway.Gateway{
		TenantID: cur.TenantID, Name: cur.Name, Kind: kind,
		Provider:    nextProvider,
		BaseURL:     valueOr(req.BaseURL, cur.BaseURL),
		Model:       valueOr(req.Model, cur.Model),
		VisionModel: valueOr(req.VisionModel, cur.VisionModel),
		Voice:       valueOr(req.Voice, cur.Voice),
		SampleRate:  cur.SampleRate, Options: opts, IsDefault: cur.IsDefault, Enabled: cur.Enabled,
		Version: req.Version,
	}
	if req.SampleRate > 0 {
		gw.SampleRate = req.SampleRate
	}
	if req.IsDefault != nil {
		gw.IsDefault = *req.IsDefault
	}
	if req.Enabled != nil {
		gw.Enabled = *req.Enabled
	}
	if !gw.Enabled && gw.IsDefault {
		writeDefaultGatewayError(w, "默认模型必须保持启用状态，请先切换默认模型后再停用")
		return
	}
	if cur.IsDefault && req.IsDefault != nil && !*req.IsDefault {
		writeDefaultGatewayError(w, "当前模型是默认模型，请先用「设为默认」切换其他已启用模型后再取消默认")
		return
	}
	var saveErr error
	if oldKind != kind {
		saveErr = h.store.ChangeKind(r.Context(), gw, oldKind, req.APIKey)
	} else {
		saveErr = h.store.Update(r.Context(), gw, req.APIKey)
	}
	if saveErr != nil {
		if errors.Is(saveErr, gateway.ErrNotFound) {
			http.Error(w, `{"code":"not_found","message":"gateway not found"}`, http.StatusNotFound)
			return
		}
		if errors.Is(saveErr, gateway.ErrExists) {
			http.Error(w, `{"code":"exists","message":"a gateway with this name already exists for the target type"}`, http.StatusConflict)
			return
		}
		http.Error(w, `{"code":"internal","message":"failed to update gateway"}`, http.StatusInternalServerError)
		return
	}
	_ = h.record(r, p, "gateway.update", name, map[string]any{"kind": string(gw.Kind), "version": gw.Version})
	updated, _ := h.store.Get(r.Context(), p.TenantID, name, gw.Kind)
	writeJSON(w, http.StatusOK, map[string]any{"gateway": newGatewayView(updated, gatewaySourceTenant)})
}

func valueOr(req, cur string) string {
	if strings.TrimSpace(req) != "" {
		return strings.TrimSpace(req)
	}
	return cur
}

func (h *GatewayHandler) delete(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requireAdmin(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	kind, _ := parseKind(r.URL.Query().Get("kind"))
	if kind == "" {
		http.Error(w, `{"code":"invalid","message":"kind query param is required (tts|llm|asr)"}`, http.StatusBadRequest)
		return
	}
	cur, err := h.store.Get(r.Context(), p.TenantID, name, kind)
	if err != nil {
		if errors.Is(err, gateway.ErrNotFound) {
			http.Error(w, `{"code":"not_found","message":"gateway not found"}`, http.StatusNotFound)
			return
		}
		http.Error(w, `{"code":"internal","message":"failed to load gateway"}`, http.StatusInternalServerError)
		return
	}
	replacement := ""
	fallback := false
	if cur != nil && cur.IsDefault {
		own, lerr := h.store.List(r.Context(), p.TenantID, kind)
		if lerr != nil {
			http.Error(w, `{"code":"internal","message":"failed to list gateways"}`, http.StatusInternalServerError)
			return
		}
		repl, perr := pickGatewayReplacement(own, name, strings.TrimSpace(r.URL.Query().Get("replacement")))
		if perr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": perr.Error()})
			return
		}
		if repl != "" {
			if serr := h.store.SetDefault(r.Context(), p.TenantID, repl, kind); serr != nil {
				http.Error(w, `{"code":"internal","message":"failed to switch default before delete"}`, http.StatusInternalServerError)
				return
			}
			replacement = repl
		} else {
			fallback = p.TenantID != gateway.PlatformTenantID
		}
	}
	if err := h.store.Delete(r.Context(), p.TenantID, name, kind); err != nil {
		if errors.Is(err, gateway.ErrNotFound) {
			http.Error(w, `{"code":"not_found","message":"gateway not found"}`, http.StatusNotFound)
			return
		}
		http.Error(w, `{"code":"internal","message":"failed to delete gateway"}`, http.StatusInternalServerError)
		return
	}
	_ = h.record(r, p, "gateway.delete", name, map[string]any{"kind": string(kind)})
	setGatewayDeleteHeaders(w, replacement, fallback)
	w.WriteHeader(http.StatusNoContent)
}

func (h *GatewayHandler) setDefault(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requireAdmin(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	kind, _ := parseKind(r.URL.Query().Get("kind"))
	if kind == "" {
		http.Error(w, `{"code":"invalid","message":"kind query param is required (tts|llm|asr)"}`, http.StatusBadRequest)
		return
	}
	target, gerr := h.store.Get(r.Context(), p.TenantID, name, kind)
	if gerr != nil {
		if errors.Is(gerr, gateway.ErrNotFound) {
			http.Error(w, `{"code":"not_found","message":"gateway not found"}`, http.StatusNotFound)
			return
		}
		http.Error(w, `{"code":"internal","message":"failed to load gateway"}`, http.StatusInternalServerError)
		return
	}
	if target == nil || !target.Enabled {
		writeDefaultGatewayError(w, "禁用的模型不能设为默认，请先启用该模型")
		return
	}
	if err := h.store.SetDefault(r.Context(), p.TenantID, name, kind); err != nil {
		if errors.Is(err, gateway.ErrNotFound) {
			http.Error(w, `{"code":"not_found","message":"gateway not found"}`, http.StatusNotFound)
			return
		}
		http.Error(w, `{"code":"internal","message":"failed to set default"}`, http.StatusInternalServerError)
		return
	}
	_ = h.record(r, p, "gateway.set_default", name, map[string]any{"kind": string(kind)})
	w.WriteHeader(http.StatusNoContent)
}

// resolveTestTenant 决定连接测试实际读取哪一层配置。
//
// 平台共享行对租户是「只用不改」，但「不能改」不等于「不能验证」：管理员需要能确认
// 平台给的这条到底通不通，否则只能盲信。列表已经把这些行显式展示出来，所以这里允许
// 租户作用域用 source=platform 测试它，无需 operator 权限。
//
// 同时不能让任意 (name,kind) 触发平台侧探活（会真实调用上游、可能产生费用）：
// 只有该行确实在租户可见列表里——平台有这行、且本租户没有同名行把它影子掉——才放行。
func (h *GatewayHandler) resolveTestTenant(r *http.Request, p Principal, name string, kind gateway.Kind) (Principal, int, string, string) {
	source := strings.TrimSpace(r.URL.Query().Get("source"))
	switch source {
	case "", gatewaySourceTenant:
		return p, 0, "", ""
	case gatewaySourcePlatform:
		// 继续校验
	default:
		return p, http.StatusBadRequest, "invalid", "invalid gateway source (tenant|platform)"
	}
	if p.TenantID == gateway.PlatformTenantID {
		return p, 0, "", "" // 平台作用域本来就读平台行
	}
	ctx := r.Context()
	own, err := h.store.List(ctx, p.TenantID, kind)
	if err != nil {
		return p, http.StatusInternalServerError, "internal", "failed to list gateways"
	}
	for _, gw := range own {
		if gw != nil && gw.Name == name {
			return p, http.StatusConflict, "conflict", "gateway name is shadowed by a tenant row; test the tenant row instead"
		}
	}
	shared, err := h.store.List(ctx, gateway.PlatformTenantID, kind)
	if err != nil {
		return p, http.StatusInternalServerError, "internal", "failed to list platform gateways"
	}
	for _, gw := range shared {
		if gw != nil && gw.Name == name {
			p.TenantID = gateway.PlatformTenantID
			return p, 0, "", ""
		}
	}
	return p, http.StatusNotFound, "not_found", "platform gateway not found"
}

func (h *GatewayHandler) test(w http.ResponseWriter, r *http.Request) {
	p, ok := h.requireAdmin(w, r)
	if !ok {
		return
	}
	name := r.PathValue("name")
	kind, _ := parseKind(r.URL.Query().Get("kind"))
	if kind == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid", "message": "kind query param is required (tts|llm|asr)"})
		return
	}
	auditPrincipal := p
	target, status, code, message := h.resolveTestTenant(r, p, name, kind)
	if status != 0 {
		writeJSON(w, status, map[string]any{"code": code, "message": message})
		return
	}
	cfg, err := h.store.ResolveNamed(r.Context(), target.TenantID, name, kind)
	if err != nil {
		if errors.Is(err, gateway.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "gateway not found"})
			return
		}
		// 解密失败是独立的故障，不能伪装成「找不到」：跨实例搬行/密钥轮换后，
		// 管理员需要知道该修密钥或重录凭据，而不是去查名字有没有写错。
		msg := "failed to resolve gateway config"
		if strings.Contains(err.Error(), "decrypt creds") || strings.Contains(err.Error(), "decode creds") || strings.Contains(err.Error(), "cipher not configured") {
			code = "credential_unreadable"
			msg = "gateway credential cannot be decrypted with this server's PPTS_GATEWAY_AES_KEY_BASE64; restore the original key or re-enter the API key"
		} else {
			code = "internal"
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": code, "message": msg})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	latency, probeErr := gateway.Probe(ctx, cfg)
	resp := map[string]any{"ok": probeErr == nil, "latencyMs": latency}
	if probeErr != nil {
		resp["error"] = probeErr.Error()
		// 分类码让管理面能给出「该充值 / 该换凭据 / 该改模型 ID」的可行动提示，
		// 而不是把上游 30s 静默超时原文丢给用户；原始 error 仍保留做技术详情。
		resp["probeCode"] = gateway.ProbeCodeOf(probeErr)
	}
	_ = h.record(r, auditPrincipal, "gateway.test", name, map[string]any{
		"kind": string(kind), "source": strings.TrimSpace(r.URL.Query().Get("source")), "ok": probeErr == nil,
	})
	writeJSON(w, http.StatusOK, resp)
}

func (h *GatewayHandler) record(r *http.Request, p Principal, action, resourceID string, meta map[string]any) error {
	if h.audit == nil {
		return nil
	}
	return h.audit.Record(r.Context(), audit.Event{
		TenantID: p.TenantID, ActorUser: p.UserID, Action: action,
		ResourceType: "model_gateway", ResourceID: resourceID, Metadata: meta,
	})
}

func buildGateway(tenantID string, req *gatewayRequest) (*gateway.Gateway, error) {
	kind, err := parseKind(req.Kind)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, errors.New("name is required")
	}
	baseURL := strings.TrimSpace(req.BaseURL)
	if baseURL == "" {
		return nil, errors.New("baseUrl is required")
	}
	if err := validateGatewayBaseURL(baseURL); err != nil {
		return nil, err
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		return nil, errors.New("model is required")
	}
	provider := strings.TrimSpace(req.Provider)
	if err := gateway.ValidateProtocolInput(kind, provider); err != nil {
		return nil, err
	}
	provider = gateway.NormalizeProviderForKind(kind, provider, strings.TrimRight(baseURL, "/"))
	opts, err := gateway.PrepareProtocolOptions(kind, provider, strings.TrimRight(baseURL, "/"), req.Options)
	if err != nil {
		return nil, err
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	return &gateway.Gateway{
		TenantID: tenantID, Name: name, Kind: kind, Provider: provider,
		BaseURL: strings.TrimRight(baseURL, "/"), Model: model,
		VisionModel: strings.TrimSpace(req.VisionModel), Voice: strings.TrimSpace(req.Voice),
		SampleRate: req.SampleRate, Options: opts, Enabled: enabled,
		Version: req.Version,
	}, nil
}

func parseKind(s string) (gateway.Kind, error) {
	switch strings.TrimSpace(s) {
	case "tts":
		return gateway.KindTTS, nil
	case "llm":
		return gateway.KindLLM, nil
	case "asr":
		return gateway.KindASR, nil
	case "":
		return "", errors.New("kind is required (tts|llm|asr)")
	default:
		return "", errors.New("kind must be tts, llm or asr")
	}
}
