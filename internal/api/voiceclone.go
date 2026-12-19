package api

// 我的音色（声音克隆）REST API。
//
// 路由：
//   GET    /voice-clones                  列出当前用户克隆的音色
//   POST   /voice-clones                  创建（multipart：name/note/ref_text/model + sample 音频）
//   POST   /voice-clones/{id}/preview     用该克隆音色合成样音
//   PATCH  /voice-clones/{id}             重命名 / 改备注
//   DELETE /voice-clones/{id}             删除（同时删除样本对象）
//
// 合成策略：克隆音色统一走 CosyVoice zero-shot，用用户上传的样本替换进程级全局
// 参考音频。这样即使部署没有配置 PPTS_COSYVOICE_PROMPT_WAV，克隆音色依然可用——
// 样本就是这次合成需要的 prompt_wav，参考文本来自创建时的 ref_text。
// 供应商不可用（未配置 CosyVoice runtime）时给出明确错误，不静默回落到预置音色。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/audit"
	"github.com/F31/ppts/internal/gateway"
	"github.com/F31/ppts/internal/integrations/asr"
	"github.com/F31/ppts/internal/integrations/customhttp"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/integrations/tts"
	"github.com/F31/ppts/internal/membership"
)

const (
	voiceCloneMaxSampleBytes = 10 << 20 // 10 MB
	voiceClonePreviewRunes   = 120
	voiceClonePreviewBudget  = 30 * time.Second
	voiceCloneOwnerQuota     = 5
)

type voiceCloneDeps struct {
	store    app.VoiceCloneStore
	objects  objectstore.ObjectStore
	gateways gateway.StoreResolver
	// provider 覆盖合成供应商（测试/离线）；nil 时按租户 TTS 网关构造 CosyVoice。
	provider tts.TTSProvider
	// transcriber 覆盖语音识别（测试/离线）；nil 时按环境变量或 OpenAI 兼容网关解析。
	transcriber func(ctx context.Context, tenantID string, audio []byte, filename, contentType string) (string, error)
	members     membership.Reader
	recorder    audit.Recorder
}

// registerVoiceCloneRoutes 挂载"我的音色"路由。store 未配置时不挂载（能力探测隐藏入口）。
func registerVoiceCloneRoutes(mux *http.ServeMux, deps voiceCloneDeps, auth func(http.Handler) http.Handler) {
	if deps.store == nil {
		return
	}
	mux.Handle("GET /api/voice-clones", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		voiceCloneList(w, r, deps)
	})))
	mux.Handle("POST /api/voice-clones", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		voiceCloneCreate(w, r, deps)
	})))
	mux.Handle("POST /api/voice-clones/transcribe", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		voiceCloneTranscribe(w, r, deps)
	})))
	mux.Handle("POST /api/voice-clones/{id}/preview", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		voiceClonePreview(w, r, deps)
	})))
	mux.Handle("PATCH /api/voice-clones/{id}", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		voiceCloneRename(w, r, deps)
	})))
	mux.Handle("DELETE /api/voice-clones/{id}", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		voiceCloneDelete(w, r, deps)
	})))
}

func voiceClonePrincipal(w http.ResponseWriter, r *http.Request, deps voiceCloneDeps) (Principal, bool) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"code": "unauthorized", "message": "unauthorized"})
		return Principal{}, false
	}
	// 克隆会调用真实 TTS（计费），只读成员不得使用。
	if err := requireRole(r.Context(), deps.members, membership.RoleEditor); err != nil {
		writeJSON(w, http.StatusForbidden, map[string]any{"code": "permission_denied", "message": "requires editor role"})
		return Principal{}, false
	}
	return principal, true
}

func voiceCloneSampleKey(tenantID, cloneID string) objectstore.ObjectKey {
	// 音色是用户资产、不隶属项目；用固定占位项目段 + revision=clones 满足 ObjectKey 的
	// 五段规范，AssetType=sample 便于运维按前缀批量管理。
	return objectstore.ObjectKey{
		TenantID:  tenantID,
		ProjectID: "_voices",
		Revision:  "clones",
		AssetType: "sample",
		AssetID:   strings.TrimPrefix(cloneID, "clone:"),
		Ext:       "wav",
	}
}

func voiceCloneList(w http.ResponseWriter, r *http.Request, deps voiceCloneDeps) {
	principal, ok := voiceClonePrincipal(w, r, deps)
	if !ok {
		return
	}
	clones, err := deps.store.List(r.Context(), principal.TenantID, principal.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "list voice clones failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"clones":     clones,
		"quota":      voiceCloneOwnerQuota,
		"capability": deps.cloneCapability(r.Context(), principal.TenantID),
	})
}

// voiceCloneCreate 读取 multipart 表单，校验样本后写对象存储与库。
// 样本先落对象存储再写库；库写失败时回滚删除对象，避免孤儿样本。
func voiceCloneCreate(w http.ResponseWriter, r *http.Request, deps voiceCloneDeps) {
	principal, ok := voiceClonePrincipal(w, r, deps)
	if !ok {
		return
	}
	if deps.objects == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"code": "feature_disabled", "message": "object storage not configured"})
		return
	}
	existing, err := deps.store.List(r.Context(), principal.TenantID, principal.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "list voice clones failed"})
		return
	}
	if len(existing) >= voiceCloneOwnerQuota {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code": "quota_exceeded", "message": fmt.Sprintf("voice clone quota reached (%d)", voiceCloneOwnerQuota),
		})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, voiceCloneMaxSampleBytes+(1<<20))
	if err := r.ParseMultipartForm(voiceCloneMaxSampleBytes); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": "invalid multipart body"})
		return
	}
	name := strings.TrimSpace(r.FormValue("name"))
	note := strings.TrimSpace(r.FormValue("note"))
	refText := strings.TrimSpace(r.FormValue("refText"))
	model := strings.TrimSpace(r.FormValue("model"))
	gatewayName := strings.TrimSpace(r.FormValue("gateway"))
	if name == "" || refText == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": "name and refText are required"})
		return
	}
	if n := utf8.RuneCountInString(refText); n < 5 || n > 200 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": "refText must be 5-200 characters"})
		return
	}
	file, header, err := r.FormFile("sample")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": "sample audio is required"})
		return
	}
	defer file.Close()
	if header.Size > voiceCloneMaxSampleBytes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "sample_too_large", "message": "sample exceeds 10 MB"})
		return
	}

	id := app.CloneVoiceID(principal.TenantID, principal.UserID)
	key := voiceCloneSampleKey(principal.TenantID, id)
	contentType := header.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "audio/wav"
	}
	// 先读一遍字节：既用于写入，也让内容哈希可用于幂等/审计。
	raw, err := io.ReadAll(io.LimitReader(file, voiceCloneMaxSampleBytes))
	if err != nil || len(raw) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": "empty sample audio"})
		return
	}
	// 解析所选（或默认）TTS 网关并校验克隆能力：不支持时在落存储前就拒绝，
	// 避免建出一条永远无法试听/配音的假成功音色。
	target, err := deps.resolveCloneTarget(r.Context(), principal.TenantID, model, gatewayName)
	if err != nil {
		if errors.Is(err, errCloneGatewayMissing) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"code": "gateway_not_found", "message": sanitizeProviderError(err)})
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"code": "clone_unsupported", "message": sanitizeProviderError(err)})
		return
	}
	if target.Mode == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":    "clone_unsupported",
			"message": "configured TTS gateway does not support voice cloning; choose SiliconFlow or CosyVoice in Model services",
		})
		return
	}
	provider := target.Provider
	resolvedModel := target.Model
	remoteClone := target.Mode == "remote"
	if resolvedModel == "" {
		resolvedModel = strings.TrimSpace(model)
	}

	if err := deps.objects.Put(r.Context(), key, bytes.NewReader(raw), objectstore.ObjectMeta{
		ContentType: contentType, Size: int64(len(raw)),
	}); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"code": "storage_failed", "message": "store sample audio failed"})
		return
	}

	// 硅基流动：把样本 + 参考文本注册成远端自定义音色，保存返回的 speech:... uri；
	// 本地 CosyVoice：不注册远端音色，合成时按 zero-shot 注入样本，remoteVoiceID 留空。
	var remoteVoiceID string
	if remoteClone {
		// customName 必须上游唯一且字符安全：用本地 clone ID 后缀，名称展示仍用用户填写值。
		customName := "ppts-" + strings.TrimPrefix(id, "clone:")
		uri, uploadErr := tts.CloneVoiceWith(r.Context(), provider, tts.VoiceCloneRequest{
			Name: customName, Model: resolvedModel, Text: refText,
			Audio: raw, Filename: header.Filename, ContentType: contentType,
		})
		if uploadErr != nil {
			_ = deps.objects.Delete(r.Context(), key)
			writeJSON(w, http.StatusBadGateway, map[string]any{"code": "clone_upload_failed", "message": sanitizeProviderError(uploadErr)})
			return
		}
		remoteVoiceID = uri
	}

	boundGateway, boundProtocol := "", ""
	if target.Config != nil {
		boundGateway, boundProtocol = target.Config.Name, target.Protocol
	}
	clone := app.VoiceClone{
		ID: id, TenantID: principal.TenantID, OwnerUserID: principal.UserID,
		Name: name, Note: note, Model: resolvedModel, RefText: refText,
		SampleKey: key.String(), RemoteVoiceID: remoteVoiceID,
		GatewayName: boundGateway, Protocol: boundProtocol, Status: app.VoiceCloneReady,
	}
	if err := deps.store.Create(r.Context(), clone); err != nil {
		_ = deps.objects.Delete(r.Context(), key)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "create voice clone failed"})
		return
	}
	deps.record(r, principal, "voiceclone.create", id, map[string]any{
		"name": name, "model": resolvedModel, "remote": remoteVoiceID != "", "gateway": boundGateway,
	})
	writeJSON(w, http.StatusOK, map[string]any{"clone": clone})
}

func voiceCloneRename(w http.ResponseWriter, r *http.Request, deps voiceCloneDeps) {
	principal, ok := voiceClonePrincipal(w, r, deps)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := deps.assertOwner(r.Context(), principal, id); err != nil {
		voiceCloneWriteErr(w, err)
		return
	}
	var body struct {
		Name string `json:"name"`
		Note string `json:"note"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": "invalid JSON body"})
		return
	}
	if err := deps.store.Rename(r.Context(), principal.TenantID, id, body.Name, body.Note); err != nil {
		voiceCloneWriteErr(w, err)
		return
	}
	deps.record(r, principal, "voiceclone.rename", id, map[string]any{"name": body.Name})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func voiceCloneDelete(w http.ResponseWriter, r *http.Request, deps voiceCloneDeps) {
	principal, ok := voiceClonePrincipal(w, r, deps)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if err := deps.assertOwner(r.Context(), principal, id); err != nil {
		voiceCloneWriteErr(w, err)
		return
	}
	if err := deps.store.Delete(r.Context(), principal.TenantID, id); err != nil {
		voiceCloneWriteErr(w, err)
		return
	}
	if deps.objects != nil {
		_ = deps.objects.Delete(r.Context(), voiceCloneSampleKey(principal.TenantID, id))
	}
	deps.record(r, principal, "voiceclone.delete", id, nil)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// voiceClonePreview 用克隆样本合成一段样音。
// 通过 tts.SynthesisRequest.Reference 把样本注入 CosyVoice；供应商不支持零样本时
// 明确报错，绝不回落到别的音色——否则用户会误以为克隆生效了。
func voiceClonePreview(w http.ResponseWriter, r *http.Request, deps voiceCloneDeps) {
	principal, ok := voiceClonePrincipal(w, r, deps)
	if !ok {
		return
	}
	id := r.PathValue("id")
	clone, err := deps.store.Get(r.Context(), principal.TenantID, id)
	if err != nil {
		voiceCloneWriteErr(w, err)
		return
	}
	if clone.OwnerUserID != principal.UserID {
		writeJSON(w, http.StatusForbidden, map[string]any{"code": "permission_denied", "message": "voice clone belongs to another user"})
		return
	}
	var body struct {
		Text     string `json:"text"`
		Language string `json:"language"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body)
	text := strings.TrimSpace(body.Text)
	if text == "" {
		text = voicePreviewDefaultText(body.Language)
	}
	if n := utf8.RuneCountInString(text); n > voiceClonePreviewRunes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "text_too_long", "message": "preview text is limited to 120 characters"})
		return
	}

	// 优先回到创建该音色时绑定的网关；历史数据（未绑定）按 model / 默认网关解析。
	target, err := deps.resolveCloneTarget(r.Context(), principal.TenantID, clone.Model, clone.GatewayName)
	if err != nil {
		code := "tts_failed"
		if errors.Is(err, errCloneGatewayMissing) {
			code = "clone_gateway_unavailable"
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"code": code, "message": sanitizeProviderError(err)})
		return
	}
	provider := target.Provider
	if clone.GatewayName != "" && clone.Protocol != "" && target.Config != nil && target.Protocol != clone.Protocol {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"code":    "clone_gateway_unavailable",
			"message": fmt.Sprintf("voice clone was created with protocol %q but bound gateway %q now uses %q", clone.Protocol, target.Config.Name, target.Protocol),
		})
		return
	}
	request := tts.SynthesisRequest{
		LogicalOpID: "voice-clone-preview:" + id,
		VoiceID:     id,
		Text:        text,
		Language:    body.Language,
	}
	if remote := strings.TrimSpace(clone.RemoteVoiceID); remote != "" {
		// 远端克隆音色：直接把保存的 speech:... uri 作为 voice 合成，不再上传参考音频。
		if target.Mode != "remote" {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"code":    "clone_unsupported",
				"message": "bound TTS gateway does not support remote cloned voices; select a SiliconFlow gateway",
			})
			return
		}
		request.VoiceID = remote
	} else {
		if target.Mode != "zero_shot" {
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"code":    "clone_unsupported",
				"message": "bound TTS gateway does not support zero-shot reference audio; recreate the voice with a CosyVoice gateway",
			})
			return
		}
		key, parseErr := objectstore.Parse(clone.SampleKey)
		if parseErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "invalid_argument", "message": "invalid sample key"})
			return
		}
		wav, readErr := readObjectAll(r.Context(), deps.objects, key)
		if readErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"code": "sample_unavailable", "message": "clone sample audio not found"})
			return
		}
		request.Reference = &tts.VoiceReference{WAV: wav, Text: clone.RefText}
	}

	ctx, cancel := context.WithTimeout(r.Context(), voiceClonePreviewBudget)
	defer cancel()
	result, err := provider.Synthesize(ctx, request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeJSON(w, http.StatusGatewayTimeout, map[string]any{"code": "tts_timeout", "message": "voice clone preview timed out"})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"code": "tts_failed", "message": sanitizeProviderError(err)})
		return
	}
	_ = deps.store.BumpUsage(r.Context(), principal.TenantID, id)
	writeAudioResult(w, result)
}

func (d voiceCloneDeps) assertOwner(ctx context.Context, principal Principal, id string) error {
	c, err := d.store.Get(ctx, principal.TenantID, id)
	if err != nil {
		return err
	}
	if c.OwnerUserID != principal.UserID {
		return app.ErrVoiceCloneForbidden
	}
	return nil
}

// cloneGatewayChoice 是克隆向导可选的 TTS 网关（仅启用且声明支持克隆的协议）。
type cloneGatewayChoice struct {
	Name      string `json:"name"`
	Protocol  string `json:"protocol,omitempty"`
	Model     string `json:"model,omitempty"`
	Mode      string `json:"mode,omitempty"`
	IsDefault bool   `json:"isDefault,omitempty"`
}

// cloneCapabilityView 是克隆页的能力判定：既保留默认网关结果（兼容旧前端），
// 也列出所有可用的克隆网关供向导显式选择（用户可选择非默认的克隆网关）。
type cloneCapabilityView struct {
	Supported bool   `json:"supported"`
	Provider  string `json:"provider,omitempty"`
	// Mode: remote=远端注册自定义音色；zero_shot=本地 CosyVoice 参考音频。
	Mode     string               `json:"mode,omitempty"`
	Gateways []cloneGatewayChoice `json:"gateways,omitempty"`
}

func cloneModeOf(provider tts.TTSProvider) string {
	switch {
	case tts.SupportsRemoteVoiceCloneOf(provider):
		return "remote"
	case tts.SupportsReferenceOf(provider):
		return "zero_shot"
	default:
		return ""
	}
}

func (d voiceCloneDeps) cloneCapability(ctx context.Context, tenantID string) cloneCapabilityView {
	if d.provider != nil {
		if mode := cloneModeOf(d.provider); mode != "" {
			return cloneCapabilityView{Supported: true, Mode: mode}
		}
		return cloneCapabilityView{}
	}
	view := cloneCapabilityView{}
	if d.gateways == nil {
		return view
	}
	defaultName := ""
	var defaultChoice *cloneGatewayChoice
	if cfg, err := d.gateways.Resolve(ctx, tenantID, gateway.KindTTS); err == nil && cfg != nil {
		defaultName = cfg.Name
		proto := gateway.EffectiveProtocol(gateway.KindTTS, cfg.Provider, cfg.BaseURL)
		mode := gateway.CloneModeFor(gateway.KindTTS, cfg.Provider, cfg.BaseURL)
		view.Provider = proto
		if mode != "" {
			view.Mode = mode
			view.Supported = true
			if strings.TrimSpace(cfg.Name) != "" {
				defaultChoice = &cloneGatewayChoice{
					Name: cfg.Name, Protocol: proto, Model: cfg.Model, Mode: mode, IsDefault: true,
				}
			}
		}
	}

	// 枚举租户 + 平台共享的克隆网关；同名平台行被租户行遮挡（即使租户行不支持克隆，
	// 运行时也不会用到平台同名行，不能把它列为可选，否则试听/合成会落到租户行失败）。
	var choices []cloneGatewayChoice
	seen := map[string]bool{}
	tenantNames := map[string]bool{}
	addRows := func(rows []*gateway.Gateway, own bool) {
		for _, gw := range rows {
			if gw == nil {
				continue
			}
			name := strings.TrimSpace(gw.Name)
			if name == "" {
				continue
			}
			if own {
				tenantNames[name] = true
			} else if tenantNames[name] {
				continue
			}
			if !gw.Enabled || seen[name] {
				continue
			}
			mode := gateway.CloneModeFor(gateway.KindTTS, gw.Provider, gw.BaseURL)
			if mode == "" {
				continue
			}
			seen[name] = true
			choices = append(choices, cloneGatewayChoice{
				Name: name, Protocol: gateway.EffectiveProtocol(gateway.KindTTS, gw.Provider, gw.BaseURL),
				Model: gw.Model, Mode: mode, IsDefault: name == defaultName,
			})
		}
	}
	if rows, err := d.gateways.List(ctx, tenantID, gateway.KindTTS); err == nil {
		addRows(rows, true)
	}
	if tenantID != gateway.PlatformTenantID {
		if rows, err := d.gateways.List(ctx, gateway.PlatformTenantID, gateway.KindTTS); err == nil {
			addRows(rows, false)
		}
	}
	// 默认网关支持克隆但存储列表未返回该行（如测试替身）时仍补充为可选项。
	if defaultChoice != nil && !seen[defaultChoice.Name] && len(choices) == 0 {
		choices = append(choices, *defaultChoice)
	}
	if len(choices) > 1 {
		for i := 1; i < len(choices); i++ {
			if choices[i].IsDefault {
				choices[0], choices[i] = choices[i], choices[0]
				break
			}
		}
	}
	if len(choices) > 0 {
		view.Gateways = choices
		if !view.Supported {
			view.Supported = true
			view.Provider = choices[0].Protocol
			view.Mode = choices[0].Mode
		}
	}
	return view
}

// cloneGatewayTarget 是创建/试听克隆音色时解析到的 TTS 网关目标。
type cloneGatewayTarget struct {
	Provider tts.TTSProvider
	Config   *gateway.Config
	Protocol string
	Model    string
	// Mode: remote=远端注册自定义音色；zero_shot=本地 CosyVoice 参考音频；空=不支持克隆。
	Mode string
}

var errCloneGatewayMissing = errors.New("voice clone: selected TTS gateway not found")

// resolveCloneTarget 解析创建/试听克隆音色使用的 TTS 网关：
// gatewayName 非空时按名字解析（租户优先、平台兜底，绑定关系明确）；
// 为空时保持历史行为：model 为空取租户默认网关，非空按模型行解析。
func (d voiceCloneDeps) resolveCloneTarget(ctx context.Context, tenantID, model, gatewayName string) (cloneGatewayTarget, error) {
	if d.provider != nil {
		mode := cloneModeOf(d.provider)
		proto := ""
		switch mode {
		case "remote":
			proto = gateway.ProviderSiliconFlow
		case "zero_shot":
			proto = gateway.ProviderCosyVoice
		}
		return cloneGatewayTarget{Provider: d.provider, Protocol: proto, Model: strings.TrimSpace(model), Mode: mode}, nil
	}
	if d.gateways == nil {
		return cloneGatewayTarget{}, errors.New("voice clone: model gateway not configured")
	}
	var cfg *gateway.Config
	var err error
	if name := strings.TrimSpace(gatewayName); name != "" {
		cfg, err = gateway.ResolveNamed(ctx, d.gateways, tenantID, name, gateway.KindTTS)
		if errors.Is(err, gateway.ErrNotFound) {
			return cloneGatewayTarget{}, fmt.Errorf("%w: %s", errCloneGatewayMissing, name)
		}
		if err != nil {
			return cloneGatewayTarget{}, err
		}
	} else {
		cfg, err = gateway.ResolveModel(ctx, d.gateways, tenantID, gateway.KindTTS, model)
		if err != nil {
			if errors.Is(err, gateway.ErrNotFound) {
				return cloneGatewayTarget{}, errors.New("voice clone: no TTS gateway configured")
			}
			if errors.Is(err, gateway.ErrModelNotConfigured) {
				return cloneGatewayTarget{}, fmt.Errorf("voice clone: TTS model %q is not configured", model)
			}
			return cloneGatewayTarget{}, err
		}
	}
	provider := gateway.NewTTSProvider(cfg)
	return cloneGatewayTarget{
		Provider: provider, Config: cfg,
		Protocol: gateway.EffectiveProtocol(gateway.KindTTS, cfg.Provider, cfg.BaseURL),
		Model:    cfg.Model, Mode: cloneModeOf(provider),
	}, nil
}

// voiceCloneTranscribe 用自动语音识别把样本音频转写为参考文本。
// 只做转写，不落对象存储；识别失败不阻断流程，前端仍可手动填写。
func voiceCloneTranscribe(w http.ResponseWriter, r *http.Request, deps voiceCloneDeps) {
	principal, ok := voiceClonePrincipal(w, r, deps)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, voiceCloneMaxSampleBytes+(1<<20))
	file, header, err := r.FormFile("sample")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": "sample audio is required"})
		return
	}
	defer file.Close()
	if header.Size > voiceCloneMaxSampleBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"code": "sample_too_large", "message": "sample exceeds 10 MB"})
		return
	}
	raw, err := io.ReadAll(io.LimitReader(file, voiceCloneMaxSampleBytes+1))
	if err != nil || len(raw) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_argument", "message": "empty sample audio"})
		return
	}
	if len(raw) > voiceCloneMaxSampleBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"code": "sample_too_large", "message": "sample exceeds 10 MB"})
		return
	}
	// 语音识别只是自动填写参考文本的辅助能力：候选并发探测、整体 20 秒内返回，
	// 失败时前端立即回退为手动填写，避免长时间停在「正在识别」。
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	text, err := deps.transcribeSample(ctx, principal.TenantID, raw, header.Filename, header.Header.Get("Content-Type"))
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"code": "asr_failed", "message": sanitizeProviderError(err)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": text})
}

const (
	// 语音识别候选超时：主候选（TTS 网关，通常就是 SiliconFlow）给足真实录音的识别时间；
	// 兜底候选（LLM 网关）只做快速尝试，避免上游不响应时把总等待拖长。
	asrPrimaryTimeout  = 12 * time.Second
	asrFallbackTimeout = 5 * time.Second
)

func (d voiceCloneDeps) transcribeSample(ctx context.Context, tenantID string, audio []byte, filename, contentType string) (string, error) {
	if d.transcriber != nil {
		return d.transcriber(ctx, tenantID, audio, filename, contentType)
	}
	cfgs := asrCandidateConfigs(ctx, d.gateways, tenantID)
	if len(cfgs) == 0 {
		return "", errors.New("asr: no OpenAI-compatible gateway configured")
	}
	type asrAttempt struct {
		idx     int
		baseURL string
		text    string
		err     error
	}
	// 候选并发探测：任一候选成功即返回并取消其余请求，总耗时是首个成功（或全部失败），
	// 而不是逐个超时相加。主候选仍是首选；LLM 兜底只是避免主网关不可用时直接失败。
	attemptCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan asrAttempt, len(cfgs))
	for i, cfg := range cfgs {
		i, cfg := i, cfg
		timeout := asrPrimaryTimeout
		if i > 0 {
			timeout = asrFallbackTimeout
		}
		cfg.Timeout = timeout
		go func() {
			provider, err := asr.NewOpenAICompatible(cfg)
			if err != nil {
				results <- asrAttempt{idx: i, baseURL: cfg.BaseURL, err: err}
				return
			}
			text, err := provider.Transcribe(attemptCtx, audio, filename, contentType)
			results <- asrAttempt{idx: i, baseURL: cfg.BaseURL, text: text, err: err}
		}()
	}
	var primaryErr, otherErr error
	for i := 0; i < len(cfgs); i++ {
		res := <-results
		if res.err == nil {
			return res.text, nil
		}
		log.Printf("api: voice clone transcribe candidate %d (%s) failed: %v", res.idx, res.baseURL, res.err)
		if res.idx == 0 {
			primaryErr = res.err
		} else if otherErr == nil {
			otherErr = res.err
		}
	}
	if primaryErr != nil {
		return "", primaryErr
	}
	if otherErr != nil {
		return "", otherErr
	}
	return "", errors.New("asr: no OpenAI-compatible gateway configured")
}

// asrCandidateConfigs 按优先级收集可用的 OpenAI 兼容语音识别配置，不引入任何本地模型：
//  1. 租户/平台的 OpenAI 兼容 TTS 网关（如 SiliconFlow，同一把 key 可直接调 /v1/audio/transcriptions）；
//  2. LLM 网关兜底（部分部署只把 SiliconFlow/OpenAI 配在 LLM 网关）。
//
// 本地 CosyVoice 网关协议不同，不参与转写候选；都不可用时由前端回退为手动填写参考文本。
func asrCandidateConfigs(ctx context.Context, store gateway.StoreResolver, tenantID string) []asr.Config {
	if store == nil {
		return nil
	}
	// 1) 独立 ASR 网关优先：配置了 kind=asr 的网关就只使用它（模型可配，
	// 不再写死 SenseVoiceSmall，也不会拿 TTS/LLM 的密钥意外计费）。
	if cfg, err := store.Resolve(ctx, tenantID, gateway.KindASR); err == nil {
		if c, ok := asrConfigFromGateway(cfg, true); ok {
			return []asr.Config{c}
		}
		return nil
	} else if !errors.Is(err, gateway.ErrNotFound) {
		// 解密失败/数据库故障等错误不能悄悄退回其它网关的凭据。
		return nil
	}
	// 2) 兼容旧部署：尚未配置独立 ASR 网关时，沿用原候选顺序：
	//    非 CosyVoice 的 TTS 网关（如 SiliconFlow，同 Key 可调 /audio/transcriptions）→ LLM 网关兜底。
	var cfgs []asr.Config
	seen := map[string]bool{}
	add := func(cfg *gateway.Config) {
		if cfg == nil {
			return
		}
		key := strings.TrimSpace(cfg.BaseURL) + "\x00" + strings.TrimSpace(cfg.APIKey)
		if seen[key] {
			return
		}
		c, ok := asrConfigFromGateway(cfg, false)
		if !ok {
			return
		}
		seen[key] = true
		cfgs = append(cfgs, c)
	}
	if cfg, err := store.Resolve(ctx, tenantID, gateway.KindTTS); err == nil &&
		!strings.EqualFold(strings.TrimSpace(cfg.Provider), gateway.ProviderCosyVoice) {
		add(cfg)
	}
	if cfg, err := store.Resolve(ctx, tenantID, gateway.KindLLM); err == nil {
		add(cfg)
	}
	return cfgs
}

// asrConfigFromGateway 把网关配置转成 ASR 客户端配置。
// includeModel=true 用于独立 ASR 网关（尊重其配置模型，空则客户端用默认模型）；
// 兼容回退路径 includeModel=false，避免把 TTS/LLM 的模型名误传给转写接口。
func asrConfigFromGateway(cfg *gateway.Config, includeModel bool) (asr.Config, bool) {
	if cfg == nil {
		return asr.Config{}, false
	}
	baseURL := strings.TrimSpace(cfg.BaseURL)
	apiKey := strings.TrimSpace(cfg.APIKey)
	isCustom := strings.EqualFold(strings.TrimSpace(cfg.Provider), gateway.ProviderCustomHTTP)
	if isCustom && !includeModel {
		// 自定义 HTTP TTS/LLM 网关的地址与模板只服务于其自身能力，
		// 不能当作 ASR 兜底候选；只有独立 ASR 网关（includeModel=true）才可用。
		return asr.Config{}, false
	}
	if baseURL == "" || (apiKey == "" && !isCustom) {
		return asr.Config{}, false
	}
	out := asr.Config{BaseURL: baseURL, APIKey: apiKey}
	if includeModel {
		out.Model = strings.TrimSpace(cfg.Model)
	}
	if isCustom {
		out.Options = cfg.Options
		if out.Options == nil {
			d := customhttp.DefaultASR()
			out.Options = &d
		} else {
			cp := *out.Options
			out.Options = &cp
		}
	}
	return out, true
}

func (d voiceCloneDeps) record(r *http.Request, principal Principal, action, id string, meta map[string]any) {
	if d.recorder == nil {
		return
	}
	_ = d.recorder.Record(r.Context(), audit.Event{
		TenantID: principal.TenantID, ActorUser: principal.UserID,
		Action: action, ResourceType: "voiceclone", ResourceID: id, Metadata: meta,
	})
}

func voiceCloneWriteErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, app.ErrVoiceCloneNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"code": "not_found", "message": "voice clone not found"})
	case errors.Is(err, app.ErrVoiceCloneForbidden):
		writeJSON(w, http.StatusForbidden, map[string]any{"code": "permission_denied", "message": "voice clone belongs to another user"})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "voice clone operation failed"})
	}
}

func readObjectAll(ctx context.Context, objects objectstore.ObjectStore, key objectstore.ObjectKey) ([]byte, error) {
	if objects == nil {
		return nil, errors.New("object store not configured")
	}
	rc, _, err := objects.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, voiceCloneMaxSampleBytes))
}

// writeAudioResult 输出合成音频与探测头，与 voice-preview 保持一致的响应形态。
func writeAudioResult(w http.ResponseWriter, result tts.SynthesisResult) {
	if len(result.Audio) == 0 {
		writeJSON(w, http.StatusBadGateway, map[string]any{"code": "tts_failed", "message": "tts returned empty audio"})
		return
	}
	w.Header().Set("Content-Type", detectAudioFormat(result.Format))
	w.Header().Set("Content-Length", strconv.Itoa(len(result.Audio)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-PPTS-Audio-Duration-Ms", strconv.FormatInt(result.RealDurationMS, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(result.Audio)
}
