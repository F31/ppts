package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/F31/ppts/internal/membership"
)

func TestSessionEndpointReturnsAuthoritativeRoleCapabilitiesAndLimits(t *testing.T) {
	mux := http.NewServeMux()
	registerSessionRoutes(mux, func(h http.Handler) http.Handler { return h }, Options{}, nil)
	muxWithPrincipal := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(context.WithValue(r.Context(), principalKey{}, Principal{TenantID: "tenant-1", UserID: "user-1"}))
		mux.ServeHTTP(w, r)
	})
	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	w := httptest.NewRecorder()
	muxWithPrincipal.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var body struct {
		Role         string   `json:"role"`
		Capabilities []string `json:"capabilities"`
		Limits       struct {
			MaxUploadBytes int64 `json:"max_upload_bytes"`
		} `json:"limits"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Role != "ROLE_VIEWER" {
		t.Fatalf("default role without membership store should be viewer, got %s", body.Role)
	}
	if body.Limits.MaxUploadBytes <= 0 || len(body.Capabilities) == 0 {
		t.Fatalf("missing limits/capabilities: %+v", body)
	}
	// capabilities 应由 role 计算：viewer 有 project.read 但没有 member.manage。
	has := func(want string) bool {
		for _, c := range body.Capabilities {
			if c == want {
				return true
			}
		}
		return false
	}
	if !has("project.read") || has("member.manage") {
		t.Fatalf("viewer capabilities mismatch: %v", body.Capabilities)
	}
	if protoRoleString(membership.RoleEditor) != "ROLE_EDITOR" {
		t.Fatal("protoRoleString mismatch")
	}
}
