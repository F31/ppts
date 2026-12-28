package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/F31/ppts/internal/usage"
)

type fakePreviewUsage struct {
	reserved []float64
	settled  []float64
	released int
	limitErr error
}

func (f *fakePreviewUsage) Reserve(_ context.Context, _, _ string, _ usage.Kind, units float64) (*usage.Reservation, error) {
	if f.limitErr != nil {
		return nil, f.limitErr
	}
	f.reserved = append(f.reserved, units)
	return &usage.Reservation{ReservedUnits: units}, nil
}
func (f *fakePreviewUsage) Settle(_ context.Context, _, _ string, _ usage.Kind, units float64, _ string) error {
	f.settled = append(f.settled, units)
	return nil
}
func (f *fakePreviewUsage) Release(context.Context, string, string, usage.Kind) error {
	f.released++
	return nil
}
func (f *fakePreviewUsage) GetQuota(context.Context, string, usage.Kind) (*usage.Quota, error) {
	return nil, nil
}
func (f *fakePreviewUsage) SetLimit(context.Context, string, usage.Kind, float64, string) error {
	return nil
}

func TestVoicePreviewCostReservationAndRelease(t *testing.T) {
	u := &fakePreviewUsage{limitErr: usage.ErrInsufficientQuota}
	deps := voicePreviewDeps{usage: u}
	r := httptest.NewRequest(http.MethodPost, "/projects/p/voice-preview", strings.NewReader("{}"))
	r = r.WithContext(context.WithValue(r.Context(), principalKey{}, Principal{TenantID: "t1", UserID: "u1"}))
	w := httptest.NewRecorder()
	_, ok := beginVoicePreviewCost(w, r, deps, "hello world")
	if ok || w.Code != http.StatusForbidden {
		t.Fatalf("quota-exhausted preview: ok=%v status=%d, want 403 reject", ok, w.Code)
	}

	u2 := &fakePreviewUsage{}
	deps2 := voicePreviewDeps{usage: u2, priceVersion: "v1", limiter: newSharedLimiter(newMemoryBackend(), "test_vp", time.Hour, 10)}
	w2 := httptest.NewRecorder()
	finish, ok := beginVoicePreviewCost(w2, r, deps2, strings.Repeat("字", 20))
	if !ok || len(u2.reserved) != 1 || u2.reserved[0] != 5 {
		t.Fatalf("reserve mismatch: ok=%v reserved=%v", ok, u2.reserved)
	}
	finish(2500, true)
	if len(u2.settled) != 1 || u2.settled[0] != 3 || u2.released != 0 {
		t.Fatalf("settle mismatch: %+v", u2)
	}
	finish, ok = beginVoicePreviewCost(w2, r, deps2, "hi")
	if !ok {
		t.Fatal("second preview should pass rate limit")
	}
	finish(0, false)
	if u2.released != 1 {
		t.Fatalf("failed preview must release reservation, released=%d", u2.released)
	}
}

func TestSessionOriginGuardBlocksCrossSiteCookieWrites(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	g := SessionOriginGuard(next, false)
	for _, tc := range []struct {
		name, origin, secFetch, method string
		wantCode                       int
	}{
		{"cross-site origin", "https://evil.example", "cross-site", http.MethodPost, http.StatusForbidden},
		{"mismatched host origin", "https://evil.example", "same-origin", http.MethodPut, http.StatusForbidden},
		{"same-origin", "http://good.example", "same-origin", http.MethodPost, http.StatusNoContent},
	} {
		req := httptest.NewRequest(tc.method, "http://good.example/api/model-gateways", nil)
		req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: "tok"})
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Sec-Fetch-Site", tc.secFetch)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, req)
		if w.Code != tc.wantCode {
			t.Fatalf("%s: status=%d want %d", tc.name, w.Code, tc.wantCode)
		}
	}
}

func TestValidateAuthSecretStrength(t *testing.T) {
	if err := ValidateAuthSecretStrength("CHANGE_ME", "pepper-pepper-pepper", true); err == nil {
		t.Fatal("CHANGE_ME JWT secret must be rejected")
	}
	if err := ValidateAuthSecretStrength(strings.Repeat("a", 32), "CHANGE_ME", true); err == nil {
		t.Fatal("CHANGE_ME pepper must be rejected")
	}
	if err := ValidateAuthSecretStrength(strings.Repeat("b", 32), strings.Repeat("c", 16), true); err != nil {
		t.Fatalf("strong secrets rejected: %v", err)
	}
}
