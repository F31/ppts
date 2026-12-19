package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/F31/ppts/internal/gateway"
	"github.com/F31/ppts/internal/integrations/customhttp"
	"github.com/F31/ppts/internal/membership"
)

type fakeGatewayStore struct {
	rows map[string]*gateway.Gateway
}

func newFakeGatewayStore() *fakeGatewayStore {
	return &fakeGatewayStore{rows: map[string]*gateway.Gateway{}}
}

func gwKey(tenant, name, kind string) string { return tenant + "|" + name + "|" + kind }

func (f *fakeGatewayStore) List(_ context.Context, tenantID string, kind gateway.Kind) ([]*gateway.Gateway, error) {
	var out []*gateway.Gateway
	for _, g := range f.rows {
		if g.TenantID == tenantID && g.Kind == kind {
			out = append(out, g)
		}
	}
	return out, nil
}

func (f *fakeGatewayStore) Get(_ context.Context, tenantID, name string, kind gateway.Kind) (*gateway.Gateway, error) {
	g, ok := f.rows[gwKey(tenantID, name, string(kind))]
	if !ok {
		return nil, gateway.ErrNotFound
	}
	return g, nil
}

func (f *fakeGatewayStore) ResolveNamed(_ context.Context, tenantID, name string, kind gateway.Kind) (*gateway.Config, error) {
	g, err := f.Get(context.Background(), tenantID, name, kind)
	if err != nil {
		return nil, err
	}
	return &gateway.Config{
		Name: g.Name, Kind: g.Kind, Provider: g.Provider, BaseURL: g.BaseURL, APIKey: "secret",
		Model: g.Model, VisionModel: g.VisionModel, Voice: g.Voice, SampleRate: g.SampleRate, Version: g.Version,
		Options: g.Options,
	}, nil
}

func (f *fakeGatewayStore) Create(_ context.Context, g *gateway.Gateway, _ string) error {
	g.Version = 1
	f.rows[gwKey(g.TenantID, g.Name, string(g.Kind))] = g
	return nil
}

func (f *fakeGatewayStore) Update(_ context.Context, g *gateway.Gateway, _ string) error {
	key := gwKey(g.TenantID, g.Name, string(g.Kind))
	if _, ok := f.rows[key]; !ok {
		return gateway.ErrNotFound
	}
	g.Version++
	f.rows[key] = g
	return nil
}

func (f *fakeGatewayStore) ChangeKind(_ context.Context, g *gateway.Gateway, oldKind gateway.Kind, _ string) error {
	oldKey := gwKey(g.TenantID, g.Name, string(oldKind))
	if _, ok := f.rows[oldKey]; !ok {
		return gateway.ErrNotFound
	}
	newKey := gwKey(g.TenantID, g.Name, string(g.Kind))
	if oldKey != newKey {
		if _, ok := f.rows[newKey]; ok {
			return gateway.ErrExists
		}
	}
	g.Version++
	delete(f.rows, oldKey)
	f.rows[newKey] = g
	return nil
}

func (f *fakeGatewayStore) Delete(_ context.Context, tenantID, name string, kind gateway.Kind) error {
	if _, ok := f.rows[gwKey(tenantID, name, string(kind))]; !ok {
		return gateway.ErrNotFound
	}
	delete(f.rows, gwKey(tenantID, name, string(kind)))
	return nil
}

func (f *fakeGatewayStore) SetDefault(_ context.Context, tenantID, name string, kind gateway.Kind) error {
	for _, g := range f.rows {
		if g.TenantID == tenantID && g.Kind == kind {
			g.IsDefault = false
		}
	}
	g, ok := f.rows[gwKey(tenantID, name, string(kind))]
	if !ok {
		return gateway.ErrNotFound
	}
	g.IsDefault = true
	return nil
}

func (f *fakeGatewayStore) Resolve(_ context.Context, tenantID string, kind gateway.Kind) (*gateway.Config, error) {
	if _, err := f.Get(context.Background(), tenantID, "", kind); err != nil {
		return nil, gateway.ErrNotFound
	}
	return &gateway.Config{}, nil
}

func (f *fakeGatewayStore) Invalidate(_ string, _ gateway.Kind) {}

var _ gateway.StoreResolver = (*fakeGatewayStore)(nil)

func gwHandler(t *testing.T, store gateway.StoreResolver, role membership.Role) http.Handler {
	t.Helper()
	// DevHeaders 必须显式开启：这些测例靠 tenantHeader/userHeader 充当已认证身份。
	// allowDevHeaders 已不再因 Auth==nil 自动放行——生产漏配 secret 不能再等同于开发模式。
	return NewHandler(&fakeProjectStore{}, newFakeUploadStore(), &fakeScriptStore{}, &jobCreatorStub{}, &fakeArtifactStore{}, testObjects(t), nil,
		Options{Members: &fakeRoleReader{role: role}, Gateway: store, DevHeaders: true})
}

func gwDo(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req, err := http.NewRequest(method, path, bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(tenantHeader, "00000000-0000-0000-0000-000000000001")
	req.Header.Set(userHeader, "user-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestGatewayCRUDRequiresAdmin(t *testing.T) {
	store := newFakeGatewayStore()

	// 非 admin 被拒绝。
	rec := gwDo(t, gwHandler(t, store, membership.RoleViewer), "GET", "/api/model-gateways", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer list code = %d want 403", rec.Code)
	}

	rec = gwDo(t, gwHandler(t, store, membership.RoleAdmin), "POST", "/api/model-gateways", `{"kind":"tts","name":"sil","baseUrl":"https://api.siliconflow.cn","apiKey":"sk-1","model":"cosy","isDefault":true}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create code = %d body=%s", rec.Code, rec.Body.String())
	}
	gws, err := store.List(context.Background(), "00000000-0000-0000-0000-000000000001", gateway.KindTTS)
	if err != nil || len(gws) != 1 {
		t.Fatalf("list after create = %d err=%v", len(gws), err)
	}
	if !gws[0].IsDefault {
		t.Fatalf("expected default gateway")
	}
}

func TestGatewayPlatformScopeRequiresOperator(t *testing.T) {
	t.Setenv("PPTS_OPERATOR_USER_IDS", "another-user")
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)
	for _, route := range []struct{ method, path string }{
		{"GET", "/api/model-gateways?scope=platform"},
		{"POST", "/api/model-gateways?scope=platform"},
		{"PUT", "/api/model-gateways/sil?scope=platform"},
		{"DELETE", "/api/model-gateways/sil?scope=platform&kind=tts"},
		{"POST", "/api/model-gateways/sil/set-default?scope=platform&kind=tts"},
		{"POST", "/api/model-gateways/sil/test?scope=platform&kind=tts"},
	} {
		rec := gwDo(t, h, route.method, route.path, `{}`)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s: got %d, want 403", route.method, route.path, rec.Code)
		}
	}
	if rec := gwDo(t, h, "GET", "/api/model-gateways?scope=other", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid scope: got %d", rec.Code)
	}
	// 即使身份落在保留的平台租户，也不能通过省略 scope 绕过 operator 权限。
	req := httptest.NewRequest("GET", "/api/model-gateways", nil)
	req.Header.Set(tenantHeader, gateway.PlatformTenantID)
	req.Header.Set(userHeader, "user-1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("implicit platform scope: got %d", rec.Code)
	}
}

func TestGatewayPlatformScopeIsolation(t *testing.T) {
	t.Setenv("PPTS_OPERATOR_USER_IDS", "user-1")
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)
	body := `{"kind":"tts","name":"sil","baseUrl":"https://api.siliconflow.cn","apiKey":"test-key","model":"cosy","isDefault":true}`
	for _, suffix := range []string{"", "?scope=platform"} {
		rec := gwDo(t, h, "POST", "/api/model-gateways"+suffix, body)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", suffix, rec.Code, rec.Body.String())
		}
	}
	for _, scope := range []struct{ query, tenant string }{
		{"", "00000000-0000-0000-0000-000000000001"},
		{"?scope=platform", gateway.PlatformTenantID},
	} {
		rec := gwDo(t, h, "GET", "/api/model-gateways"+scope.query, "")
		var resp struct {
			Gateways []*gateway.Gateway `json:"gateways"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK || len(resp.Gateways) != 1 || resp.Gateways[0].TenantID != scope.tenant {
			t.Fatalf("list scope %q leaked other scope: %s", scope.query, rec.Body.String())
		}
	}
	// 平台操作不依赖管理员在自己的租户是否为 admin。
	h = gwHandler(t, store, membership.RoleViewer)
	for _, route := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/api/model-gateways?scope=platform", "", http.StatusOK},
		{"PUT", "/api/model-gateways/sil?scope=platform", `{"kind":"tts","version":1,"model":"updated"}`, http.StatusOK},
		{"POST", "/api/model-gateways/sil/set-default?scope=platform&kind=tts", "", http.StatusNoContent},
		{"POST", "/api/model-gateways/sil/test?scope=platform&kind=tts", "", http.StatusOK},
	} {
		rec := gwDo(t, h, route.method, route.path, route.body)
		if rec.Code != route.status {
			t.Fatalf("%s %s: %d %s", route.method, route.path, rec.Code, rec.Body.String())
		}
	}
	platform, err := store.Get(context.Background(), gateway.PlatformTenantID, "sil", gateway.KindTTS)
	if err != nil || platform.Model != "updated" || !platform.IsDefault {
		t.Fatalf("platform update not applied: %+v %v", platform, err)
	}
	if rec := gwDo(t, h, "DELETE", "/api/model-gateways/sil?scope=platform&kind=tts", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete platform: %d", rec.Code)
	}
	tenant, err := store.Get(context.Background(), "00000000-0000-0000-0000-000000000001", "sil", gateway.KindTTS)
	if err != nil || tenant.Model != "cosy" || !tenant.IsDefault {
		t.Fatalf("tenant gateway changed by platform operations: %+v %v", tenant, err)
	}
	if rec := gwDo(t, h, "GET", "/api/model-gateways", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("tenant viewer should still be forbidden: %d", rec.Code)
	}
}

func TestGatewayListAndTest(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)

	gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"llm","name":"q","baseUrl":"https://api.siliconflow.cn","apiKey":"sk-2","model":"qwen","visionModel":"qv"}`)

	rec := gwDo(t, h, "GET", "/api/model-gateways?kind=llm", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list code = %d", rec.Code)
	}
	var resp struct {
		Gateways []*gateway.Gateway `json:"gateways"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(resp.Gateways) != 1 {
		t.Fatalf("gateways = %d", len(resp.Gateways))
	}

	// 探活：fake store 返回配置，Probe 会真实请求 base_url（无网络端点会失败）——只验证结构可达。
	rec = gwDo(t, h, "POST", "/api/model-gateways/q/test?kind=llm", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("test code = %d body=%s", rec.Code, rec.Body.String())
	}
	var tr struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tr); err != nil {
		t.Fatalf("decode test: %v", err)
	}
}

func TestGatewayDeleteAndNotFound(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)
	gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"tts","name":"x","baseUrl":"https://x","apiKey":"k","model":"m"}`)

	rec := gwDo(t, h, "DELETE", "/api/model-gateways/x?kind=tts", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete code = %d", rec.Code)
	}
	rec = gwDo(t, h, "DELETE", "/api/model-gateways/x?kind=tts", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("delete again code = %d want 404", rec.Code)
	}
}

func TestGatewayUpdateMerges(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)
	gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"llm","name":"q","baseUrl":"https://a","apiKey":"k","model":"m1","visionModel":"v1"}`)
	g, _ := store.Get(context.Background(), "00000000-0000-0000-0000-000000000001", "q", gateway.KindLLM)

	// 只改 model，保留 baseUrl。
	rec := gwDo(t, h, "PUT", "/api/model-gateways/q", `{"kind":"llm","version":`+strconv.Itoa(g.Version)+`,"model":"m2"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update code = %d body=%s", rec.Code, rec.Body.String())
	}
	updated, _ := store.Get(context.Background(), "00000000-0000-0000-0000-000000000001", "q", gateway.KindLLM)
	if updated.Model != "m2" || updated.BaseURL != "https://a" {
		t.Fatalf("merge = %+v", updated)
	}
}

func TestGatewayUpdateSwitchesKind(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)
	gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"tts","name":"svc","baseUrl":"https://a","apiKey":"k","model":"m","voice":"v1"}`)
	g, _ := store.Get(context.Background(), "00000000-0000-0000-0000-000000000001", "svc", gateway.KindTTS)

	rec := gwDo(t, h, "PUT", "/api/model-gateways/svc", `{"kind":"llm","originalKind":"tts","version":`+strconv.Itoa(g.Version)+`,"model":"m2","visionModel":"v2"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("switch kind code = %d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := store.Get(context.Background(), "00000000-0000-0000-0000-000000000001", "svc", gateway.KindTTS); !errors.Is(err, gateway.ErrNotFound) {
		t.Fatalf("old kind row should be gone, err=%v", err)
	}
	llm, err := store.Get(context.Background(), "00000000-0000-0000-0000-000000000001", "svc", gateway.KindLLM)
	if err != nil || llm.Model != "m2" {
		t.Fatalf("llm after switch = %+v err=%v", llm, err)
	}
}

func TestGatewayUpdateSwitchKindConflict(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)
	gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"tts","name":"dup","baseUrl":"https://a","apiKey":"k","model":"m"}`)
	gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"llm","name":"dup","baseUrl":"https://b","apiKey":"k","model":"m"}`)
	g, _ := store.Get(context.Background(), "00000000-0000-0000-0000-000000000001", "dup", gateway.KindTTS)

	rec := gwDo(t, h, "PUT", "/api/model-gateways/dup", `{"kind":"llm","originalKind":"tts","version":`+strconv.Itoa(g.Version)+`,"model":"m2"}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("conflict code = %d want 409 body=%s", rec.Code, rec.Body.String())
	}
}

// gwListRows 解出管理面列表：除了存储字段，还要断言来源标记。
type gwListRows struct {
	Gateways []struct {
		gateway.Gateway
		Source string `json:"source"`
	} `json:"gateways"`
}

func gwList(t *testing.T, h http.Handler, path string) gwListRows {
	t.Helper()
	rec := gwDo(t, h, "GET", path, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list %s: %d %s", path, rec.Code, rec.Body.String())
	}
	var rows gwListRows
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("decode list: %v body=%s", err, rec.Body.String())
	}
	return rows
}

// TestGatewayListMergesPlatformShared 守护「平台配了、租户看得见」：
// 运行时 Resolve 早就会回落到平台默认行，但列表此前只查本租户，界面显示「尚未接入」，
// 用户明明在用平台 TTS 却被告知没配——这条用例锁住列表与运行时语义一致。
func TestGatewayListMergesPlatformShared(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)
	ctx := context.Background()
	if err := store.Create(ctx, &gateway.Gateway{
		TenantID: gateway.PlatformTenantID, Name: "plat-tts", Kind: gateway.KindTTS,
		Provider: "openai_compatible", BaseURL: "https://platform.example.com",
		Model: "cosyvoice", IsDefault: true, Enabled: true,
	}, "sk-platform"); err != nil {
		t.Fatalf("create platform row: %v", err)
	}

	rows := gwList(t, h, "/api/model-gateways?kind=tts")
	if len(rows.Gateways) != 1 {
		t.Fatalf("merged rows = %d want 1: %+v", len(rows.Gateways), rows.Gateways)
	}
	got := rows.Gateways[0]
	if got.Source != gatewaySourcePlatform {
		t.Fatalf("source = %q want %q", got.Source, gatewaySourcePlatform)
	}
	if got.TenantID != gateway.PlatformTenantID || got.Name != "plat-tts" || got.Model != "cosyvoice" {
		t.Fatalf("platform row mangled: %+v", got.Gateway)
	}
}

// TestGatewayListHidesShadowedPlatformRow 守护优先级在列表上的表现：
// 租户已有同名配置时只列租户那行，否则同一模型出现两次，用户无法判断哪行真正生效。
func TestGatewayListHidesShadowedPlatformRow(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)
	ctx := context.Background()
	for _, row := range []*gateway.Gateway{
		{TenantID: gateway.PlatformTenantID, Name: "shared", Kind: gateway.KindTTS, BaseURL: "https://p", Model: "m-platform", IsDefault: true, Enabled: true},
		{TenantID: "00000000-0000-0000-0000-000000000001", Name: "shared", Kind: gateway.KindTTS, BaseURL: "https://t", Model: "m-tenant", Enabled: true},
	} {
		if err := store.Create(ctx, row, "sk"); err != nil {
			t.Fatalf("create %s: %v", row.TenantID, err)
		}
	}

	rows := gwList(t, h, "/api/model-gateways?kind=tts")
	if len(rows.Gateways) != 1 {
		t.Fatalf("rows = %d want 1（同名平台行应被租户行遮住）: %+v", len(rows.Gateways), rows.Gateways)
	}
	if rows.Gateways[0].Source != gatewaySourceTenant || rows.Gateways[0].Model != "m-tenant" {
		t.Fatalf("shadowed row = %+v", rows.Gateways[0])
	}
}

// TestGatewayTenantScopeCannotMutatePlatformRow 守护写边界：
// 列表里能看到平台行，不等于能在租户作用域改它——否则任何租户管理员都能改掉别家的默认模型。
func TestGatewayTenantScopeCannotMutatePlatformRow(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)
	ctx := context.Background()
	if err := store.Create(ctx, &gateway.Gateway{
		TenantID: gateway.PlatformTenantID, Name: "plat-tts", Kind: gateway.KindTTS,
		BaseURL: "https://platform.example.com", Model: "cosyvoice", IsDefault: true, Enabled: true,
	}, "sk-platform"); err != nil {
		t.Fatalf("create platform row: %v", err)
	}

	for _, route := range []struct{ method, path, body string }{
		{"PUT", "/api/model-gateways/plat-tts", `{"kind":"tts","version":1,"model":"hijacked"}`},
		{"DELETE", "/api/model-gateways/plat-tts?kind=tts", ""},
		{"POST", "/api/model-gateways/plat-tts/set-default?kind=tts", ""},
	} {
		rec := gwDo(t, h, route.method, route.path, route.body)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s %s: got %d want 404 body=%s", route.method, route.path, rec.Code, rec.Body.String())
		}
	}
	// 平台行必须原样保留。
	row, err := store.Get(ctx, gateway.PlatformTenantID, "plat-tts", gateway.KindTTS)
	if err != nil || row.Model != "cosyvoice" || !row.IsDefault {
		t.Fatalf("platform row mutated: %+v err=%v", row, err)
	}
}

func TestGatewayCatalogAndASRGateway(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)

	rec := gwDo(t, h, "GET", "/api/model-gateways/catalog", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("catalog status = %d body=%s", rec.Code, rec.Body.String())
	}
	var cat struct {
		Kinds     []gateway.Kind               `json:"kinds"`
		Protocols []gateway.ProtocolDescriptor `json:"protocols"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cat); err != nil {
		t.Fatal(err)
	}
	foundASR := false
	for _, p := range cat.Protocols {
		if p.Kind == gateway.KindASR && p.ID == gateway.ProviderCustomHTTP {
			foundASR = true
			if len(p.Capabilities) != 1 || p.Capabilities[0] != gateway.CapabilityTranscribe {
				t.Fatalf("asr capabilities = %+v", p.Capabilities)
			}
			if p.Defaults.Options == nil || p.Defaults.Options.Path == "" {
				t.Fatalf("asr defaults empty: %+v", p.Defaults)
			}
		}
	}
	if !foundASR {
		t.Fatalf("catalog missing asr custom_http protocol: %+v", cat.Protocols)
	}
	if len(cat.Kinds) != 3 {
		t.Fatalf("catalog kinds = %+v", cat.Kinds)
	}

	// 类型校验接受 asr：历史未指定协议/地址统一归一为 custom_http 并下发默认转写模板与能力清单。
	rec = gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"asr","name":"asr1","baseUrl":"https://api.siliconflow.cn","apiKey":"sk-asr","model":"FunAudioLLM/SenseVoiceSmall","isDefault":true}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create asr status = %d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		Gateway struct {
			Kind         string               `json:"kind"`
			Provider     string               `json:"provider"`
			Protocol     string               `json:"protocol"`
			Capabilities []gateway.Capability `json:"capabilities"`
		} `json:"gateway"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Gateway.Kind != "asr" || created.Gateway.Provider != gateway.ProviderCustomHTTP ||
		created.Gateway.Protocol != gateway.ProviderCustomHTTP {
		t.Fatalf("created asr gateway = %+v", created.Gateway)
	}
	if len(created.Gateway.Capabilities) != 1 || created.Gateway.Capabilities[0] != gateway.CapabilityTranscribe {
		t.Fatalf("created asr capabilities = %+v", created.Gateway.Capabilities)
	}

	rec = gwDo(t, h, "GET", "/api/model-gateways?kind=asr", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list asr status = %d body=%s", rec.Code, rec.Body.String())
	}
	var listed struct {
		Gateways []struct {
			Name         string               `json:"name"`
			Protocol     string               `json:"protocol"`
			Capabilities []gateway.Capability `json:"capabilities"`
		} `json:"gateways"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Gateways) != 1 || listed.Gateways[0].Name != "asr1" ||
		listed.Gateways[0].Protocol != gateway.ProviderCustomHTTP ||
		len(listed.Gateways[0].Capabilities) != 1 {
		t.Fatalf("listed asr gateways = %+v", listed.Gateways)
	}

	if rec := gwDo(t, h, "GET", "/api/model-gateways?kind=unknown", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown kind status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestGatewayCustomHTTPProtocolOptions(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)

	type customView struct {
		Gateway struct {
			Name         string             `json:"name"`
			Provider     string             `json:"provider"`
			Protocol     string             `json:"protocol"`
			Capabilities []string           `json:"capabilities"`
			Version      int                `json:"version"`
			Options      *customhttp.Config `json:"options"`
		} `json:"gateway"`
	}

	// 创建 custom_http TTS 网关：未传 options 时自动补全默认模板与鉴权头。
	rec := gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"tts","name":"my-tts","provider":"custom_http","baseUrl":"https://tts.example","model":"m1"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create custom tts = %d body=%s", rec.Code, rec.Body.String())
	}
	var created customView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Gateway.Provider != gateway.ProviderCustomHTTP || created.Gateway.Protocol != gateway.ProviderCustomHTTP ||
		created.Gateway.Options == nil || created.Gateway.Options.Path != "/v1/audio/speech" ||
		created.Gateway.Options.AuthHeader != "Authorization" || created.Gateway.Options.AuthPrefix != "Bearer " ||
		len(created.Gateway.Capabilities) != 1 || created.Gateway.Capabilities[0] != string(gateway.CapabilitySpeech) {
		t.Fatalf("created custom tts = %+v options=%+v", created.Gateway, created.Gateway.Options)
	}

	// 配置克隆路径后，响应能力清单动态包含 voice_clone.remote。
	rec = gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"tts","name":"clone-tts","provider":"custom_http","baseUrl":"https://sf.example","apiKey":"sk-c","model":"m","options":{"clonePath":"/v1/uploads/audio/voice"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create clone tts = %d body=%s", rec.Code, rec.Body.String())
	}
	var cloneCreated customView
	if err := json.Unmarshal(rec.Body.Bytes(), &cloneCreated); err != nil {
		t.Fatal(err)
	}
	hasRemote := false
	for _, cp := range cloneCreated.Gateway.Capabilities {
		if cp == string(gateway.CapabilityCloneRemote) {
			hasRemote = true
		}
	}
	if !hasRemote || cloneCreated.Gateway.Options == nil || cloneCreated.Gateway.Options.ClonePath == "" {
		t.Fatalf("clone tts capabilities/options = %+v / %+v", cloneCreated.Gateway.Capabilities, cloneCreated.Gateway.Options)
	}

	// 模板占位符非法必须 400（且 JSON 错误体不会被引号破坏）。
	rec = gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"tts","name":"bad","provider":"custom_http","baseUrl":"https://tts.example","model":"m","options":{"requestTemplate":"{\"input\":\"{{bogus}}\"}"}}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "bogus") {
		t.Fatalf("bad placeholder = %d body=%s", rec.Code, rec.Body.String())
	}
	var errResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil || errResp["code"] != "invalid" {
		t.Fatalf("error body invalid JSON: %v body=%s", err, rec.Body.String())
	}

	// 非 custom_http 协议携带 options 必须拒绝，避免配置被静默忽略（CosyVoice 为零样本内置协议）。
	rec = gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"tts","name":"bad2","provider":"cosyvoice","baseUrl":"http://127.0.0.1:50000","apiKey":"sk-x","model":"m","options":{"path":"/x"}}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("options on builtin protocol = %d body=%s", rec.Code, rec.Body.String())
	}

	// 创建 custom_http ASR 网关（JSON Base64 模板）。
	rec = gwDo(t, h, "POST", "/api/model-gateways", `{"kind":"asr","name":"my-asr","provider":"custom_http","baseUrl":"https://asr.example","model":"asr1","options":{"requestFormat":"json","requestTemplate":"{\"model\":\"{{model}}\",\"audio\":\"{{audioBase64}}\"}","responsePath":"result.text"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create custom asr = %d body=%s", rec.Code, rec.Body.String())
	}
	var asrCreated customView
	if err := json.Unmarshal(rec.Body.Bytes(), &asrCreated); err != nil {
		t.Fatal(err)
	}
	if asrCreated.Gateway.Options == nil || asrCreated.Gateway.Options.Path != "/v1/audio/transcriptions" ||
		asrCreated.Gateway.Options.RequestFormat != "json" || asrCreated.Gateway.Options.ResponseType != "json_text" ||
		len(asrCreated.Gateway.Capabilities) != 1 || asrCreated.Gateway.Capabilities[0] != string(gateway.CapabilityTranscribe) {
		t.Fatalf("created custom asr = %+v options=%+v", asrCreated.Gateway, asrCreated.Gateway.Options)
	}

	// 更新 options：JSON Base64 音频提取。
	rec = gwDo(t, h, "PUT", "/api/model-gateways/my-tts", `{"kind":"tts","version":1,"provider":"custom_http","baseUrl":"https://tts.example","model":"m1","options":{"path":"/custom/speech","requestFormat":"json","requestTemplate":"{\"text\":\"{{text}}\",\"model\":\"{{model}}\",\"speed\":\"{{speed}}\"}","responseType":"json_base64","responsePath":"data.audio"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update custom options = %d body=%s", rec.Code, rec.Body.String())
	}
	var updated customView
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Gateway.Options == nil || updated.Gateway.Options.Path != "/custom/speech" ||
		updated.Gateway.Options.ResponseType != "json_base64" || updated.Gateway.Options.ResponsePath != "data.audio" {
		t.Fatalf("updated options = %+v", updated.Gateway.Options)
	}

	// 不提交 options 的更新保留原映射（只改模型/音色不会丢模板）。
	rec = gwDo(t, h, "PUT", "/api/model-gateways/my-tts", `{"kind":"tts","version":2,"provider":"custom_http","baseUrl":"https://tts.example","model":"m2","voice":"v2"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("update without options = %d body=%s", rec.Code, rec.Body.String())
	}
	var preserved customView
	if err := json.Unmarshal(rec.Body.Bytes(), &preserved); err != nil {
		t.Fatal(err)
	}
	if preserved.Gateway.Options == nil || preserved.Gateway.Options.Path != "/custom/speech" || preserved.Gateway.Options.ResponsePath != "data.audio" {
		t.Fatalf("options lost on partial update: %+v", preserved.Gateway.Options)
	}
}

func TestGatewayCatalogIncludesCustomHTTPDefaults(t *testing.T) {
	store := newFakeGatewayStore()
	h := gwHandler(t, store, membership.RoleAdmin)
	rec := gwDo(t, h, "GET", "/api/model-gateways/catalog", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("catalog = %d body=%s", rec.Code, rec.Body.String())
	}
	var cat struct {
		Protocols []gateway.ProtocolDescriptor `json:"protocols"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &cat); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range cat.Protocols {
		if p.ID == gateway.ProviderCustomHTTP {
			if p.Defaults.Options == nil || p.Defaults.Options.Path == "" || p.Defaults.Options.RequestTemplate == "" {
				t.Fatalf("custom_http catalog defaults missing for %s: %+v", p.Kind, p.Defaults)
			}
			seen[string(p.Kind)] = true
		}
	}
	if !seen["tts"] || !seen["asr"] {
		t.Fatalf("custom_http catalog kinds = %+v", seen)
	}
}
