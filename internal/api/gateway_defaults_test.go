package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/F31/ppts/internal/gateway"
	"github.com/F31/ppts/internal/membership"
)

const gwTestTenant = "00000000-0000-0000-0000-000000000001"

func seedGW(store *fakeGatewayStore, tenant, name string, kind gateway.Kind, enabled, isDef bool) {
	store.rows[gwKey(tenant, name, string(kind))] = &gateway.Gateway{
		TenantID: tenant, Name: name, Kind: kind, Provider: "custom_http", BaseURL: "http://127.0.0.1:9000",
		Model: "m-" + name, Enabled: enabled, IsDefault: isDef, Version: 1,
	}
}

func TestGatewayDefaultDeletePromotesEnabledReplacementAndBlocksUnsafeOps(t *testing.T) {
	store := newFakeGatewayStore()
	seedGW(store, gwTestTenant, "a-default", gateway.KindTTS, true, true)
	seedGW(store, gwTestTenant, "b-disabled", gateway.KindTTS, false, false)
	seedGW(store, gwTestTenant, "c-backup", gateway.KindTTS, true, false)
	h := gwHandler(t, store, membership.RoleAdmin)

	rec := gwDo(t, h, "POST", "/api/model-gateways/b-disabled/set-default?kind=tts", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("disabled set-default code = %d, want 400", rec.Code)
	}
	rec = gwDo(t, h, "PUT", "/api/model-gateways/a-default", `{"kind":"tts","enabled":false}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("disable default code = %d, want 400", rec.Code)
	}
	rec = gwDo(t, h, "DELETE", "/api/model-gateways/a-default?kind=tts", "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete default code = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("X-PPTS-Replacement-Default"); got != "c-backup" {
		t.Fatalf("replacement header = %q, want c-backup", got)
	}
	if a, _ := store.Get(context.Background(), gwTestTenant, "a-default", gateway.KindTTS); a != nil {
		t.Fatal("deleted default row still present")
	}
	if c, _ := store.Get(context.Background(), gwTestTenant, "c-backup", gateway.KindTTS); c == nil || !c.IsDefault {
		t.Fatal("replacement was not promoted to default")
	}

	store2 := newFakeGatewayStore()
	seedGW(store2, gwTestTenant, "only-one", gateway.KindTTS, true, true)
	seedGW(store2, gateway.PlatformTenantID, "plat-def", gateway.KindTTS, true, true)
	h2 := gwHandler(t, store2, membership.RoleAdmin)
	rec = gwDo(t, h2, "DELETE", "/api/model-gateways/only-one?kind=tts", "")
	if rec.Code != http.StatusNoContent || rec.Header().Get("X-PPTS-Fallback-To-Platform") != "true" {
		t.Fatalf("last default delete: code=%d headers=%v", rec.Code, rec.Header())
	}

	rec = gwDo(t, h2, "GET", "/api/model-gateways?kind=tts", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list code = %d", rec.Code)
	}
	var body struct {
		Effective map[string]*struct {
			Name   string `json:"name"`
			Source string `json:"source"`
		} `json:"effectiveDefaults"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	ttsEff := body.Effective["tts"]
	if ttsEff == nil || ttsEff.Name != "plat-def" || ttsEff.Source != "platform" {
		t.Fatalf("effectiveDefaults tts = %+v, want platform plat-def", ttsEff)
	}
}
