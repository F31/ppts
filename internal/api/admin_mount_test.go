package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/F31/ppts/internal/tenant"
)

// statusOnlyTenantChecker 只实现 TenantActive（模拟 CachedTenantStatusChecker），
// 不包含 ListTenantsPage 等运营后台接口。
type statusOnlyTenantChecker struct{}

func (statusOnlyTenantChecker) TenantActive(_ context.Context, _ string) (bool, error) {
	return true, nil
}

type mountAdminStore struct{}

func (mountAdminStore) ListTenantsPage(_ context.Context, _ string, _ int) ([]tenant.Summary, string, error) {
	return []tenant.Summary{{ID: "t-1", Name: "Org", Type: "organization", Status: tenant.StatusActive}}, "", nil
}
func (mountAdminStore) CountTenants(_ context.Context) (int, error) { return 1, nil }
func (mountAdminStore) Suspend(_ context.Context, _ string) error   { return nil }
func (mountAdminStore) Resume(_ context.Context, _ string) error    { return nil }

func TestAdminRoutesMountedViaExplicitTenantAdmin(t *testing.T) {
	t.Setenv("PPTS_OPERATOR_USER_IDS", "op-1")
	h := NewHandler(nil, nil, nil, nil, nil, nil, nil, Options{
		DevHeaders:   true,
		TenantStatus: statusOnlyTenantChecker{},
		TenantAdmin:  mountAdminStore{},
	})

	// 非 operator：路由已挂载且被 operator 门禁拒绝为 403，而不是 200 HTML。
	req := httptest.NewRequest(http.MethodGet, "/admin/tenants", nil)
	req.Header.Set("X-PPTS-Tenant-ID", "00000000-0000-0000-0000-000000000001")
	req.Header.Set("X-PPTS-User-ID", "not-operator")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("non-operator GET /admin/tenants status = %d, want 403 (body=%.80s)", rr.Code, rr.Body.String())
	}

	// operator：返回 JSON tenants 列表。
	req2 := httptest.NewRequest(http.MethodGet, "/admin/tenants", nil)
	req2.Header.Set("X-PPTS-Tenant-ID", "00000000-0000-0000-0000-000000000001")
	req2.Header.Set("X-PPTS-User-ID", "op-1")
	rr2 := httptest.NewRecorder()
	h.ServeHTTP(rr2, req2)
	if rr2.Code != http.StatusOK {
		t.Fatalf("operator GET /admin/tenants status = %d, want 200 (body=%.120s)", rr2.Code, rr2.Body.String())
	}
	var payload struct {
		Tenants []map[string]any `json:"tenants"`
	}
	if err := json.Unmarshal(rr2.Body.Bytes(), &payload); err != nil {
		t.Fatalf("expected JSON response, got %T err=%v body=%.80s", rr2.Body, err, rr2.Body.String())
	}
	if len(payload.Tenants) != 1 || payload.Tenants[0]["id"] != "t-1" {
		t.Fatalf("unexpected tenants: %+v", payload.Tenants)
	}
}

func TestAdminRoutesReturnFeatureDisabledJSONWhenStoreMissing(t *testing.T) {
	t.Setenv("PPTS_OPERATOR_USER_IDS", "op-1")
	h := NewHandler(nil, nil, nil, nil, nil, nil, nil, Options{
		DevHeaders:   true,
		TenantStatus: statusOnlyTenantChecker{},
		TenantAdmin:  nil,
	})
	req := httptest.NewRequest(http.MethodGet, "/admin/tenants", nil)
	req.Header.Set("X-PPTS-Tenant-ID", "00000000-0000-0000-0000-000000000001")
	req.Header.Set("X-PPTS-User-ID", "op-1")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing store status = %d, want 503 (body=%.80s)", rr.Code, rr.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil || body["code"] != "feature_disabled" {
		t.Fatalf("expected feature_disabled JSON, got err=%v body=%.100s", err, rr.Body.String())
	}
}

func TestSPAFallbackNeverServesHTMLForAdminSubpaths(t *testing.T) {
	fsys := fstest.MapFS{"index.html": {Data: []byte("<!doctype html><title>SPA</title>")}}
	h := spaFallbackHandler(fsys)

	rrPage := httptest.NewRecorder()
	h.ServeHTTP(rrPage, httptest.NewRequest(http.MethodGet, "/admin", nil))
	if rrPage.Code != http.StatusOK {
		t.Fatalf("GET /admin page should serve SPA, got %d", rrPage.Code)
	}

	rrAPI := httptest.NewRecorder()
	h.ServeHTTP(rrAPI, httptest.NewRequest(http.MethodGet, "/admin/tenants", nil))
	if rrAPI.Code != http.StatusNotFound {
		t.Fatalf("GET /admin/tenants unmounted should be 404, got %d", rrAPI.Code)
	}
}
