package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClassifyAccount(t *testing.T) {
	cases := []struct {
		in    string
		kind  accountKind
		value string
		ok    bool
	}{
		{"Alice@Example.com", accountKindEmail, "alice@example.com", true},
		{"  bob@x.io ", accountKindEmail, "bob@x.io", true},
		{"138 0013 8000", accountKindPhone, "13800138000", true},
		{"+86-138-0013-8000", accountKindPhone, "+8613800138000", true},
		{"(415) 555-2671", accountKindPhone, "4155552671", true},
		{"", accountKindEmail, "", false},
		{"no-at-no-digits", accountKindEmail, "", false},
		{"a@b", accountKindEmail, "", false},
		{"1234", accountKindPhone, "", false},
		{"+", accountKindPhone, "", false},
	}
	for _, c := range cases {
		got, err := classifyAccount(c.in)
		if c.ok != (err == nil) {
			t.Fatalf("classifyAccount(%q) err=%v want ok=%v", c.in, err, c.ok)
		}
		if err != nil {
			continue
		}
		if got.Kind != c.kind || got.String() != c.value {
			t.Errorf("classifyAccount(%q) = kind:%v value:%q want kind:%v value:%q", c.in, got.Kind, got.String(), c.kind, c.value)
		}
	}
}

func TestValidatePassword(t *testing.T) {
	good := []string{"Str0ng-Passw0rd-9", "CorrectHorse9Battery", "p@ssW0rdLongEnough"}
	for _, p := range good {
		if err := validatePassword(p, "alice"); err != nil {
			t.Errorf("validatePassword(%q) = %v want nil", p, err)
		}
	}
	bad := map[string]string{
		"short1A!":      "too short",
		"alllowercase":  "only one class",
		"password123":   "common",
		"PASSWORD123":   "common (case-insensitive)",
		"Alice-Secret9": "contains account",
	}
	for p, why := range bad {
		if err := validatePassword(p, "alice"); err == nil {
			t.Errorf("validatePassword(%q) = nil want error (%s)", p, why)
		}
	}
}

// TestSharedLimiterWindow 校验固定窗口计数（限额 3 / 分钟）与 key 隔离。
// 进程内后端替换了原来的 fixedWindowLimiter，语义必须保持一致。
func TestSharedLimiterWindow(t *testing.T) {
	l := newSharedLimiter(newMemoryBackend(), "auth.login", time.Minute, 3)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if !l.allow(ctx, "ip1") {
			t.Fatalf("allow #%d should pass", i+1)
		}
	}
	if l.allow(ctx, "ip1") {
		t.Fatal("4th allow should be rejected")
	}
	if !l.allow(ctx, "ip2") {
		t.Fatal("different key should not be limited")
	}
	// scope 隔离：同名 key 在不同端点下各计数。
	other := newSharedLimiter(newMemoryBackend(), "auth.register", time.Minute, 3)
	if !other.allow(ctx, "ip1") {
		t.Fatal("different scope should not share counters")
	}
}

func TestFailureGuard(t *testing.T) {
	// 共享后端上的登录失败计数：前 3 次失败仍在窗口阈值内，第 4 次拒绝；成功登录清零恢复。
	g := newSharedLimiter(newMemoryBackend(), "auth.login_fail", time.Minute, 3)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if !g.allow(ctx, "acct") {
			t.Fatalf("attempt %d should still be within threshold", i+1)
		}
	}
	if g.allow(ctx, "acct") {
		t.Fatal("should reject once failures exceed limit")
	}
	resetSharedLimiter(ctx, g, "acct")
	if !g.allow(ctx, "acct") {
		t.Fatal("reset should clear failure counter")
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), SecurityHeadersConfig{
		Enabled: true,
		CSP:     buildCSP([]string{"https://idp.example.com"}),
	})
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/", nil))
	if rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff")
	}
	if rr.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("missing X-Frame-Options")
	}
	csp := rr.Header().Get("Content-Security-Policy")
	if csp == "" || !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "https://idp.example.com") {
		t.Fatalf("unexpected CSP: %q", csp)
	}
	// 声音克隆向导依赖同源 getUserMedia 录音：microphone 必须放开 self，
	// 写成 microphone=() 会被浏览器直接拒绝（NotAllowedError）。
	pp := rr.Header().Get("Permissions-Policy")
	if !strings.Contains(pp, "microphone=(self)") {
		t.Fatalf("Permissions-Policy must allow same-origin microphone, got %q", pp)
	}
	if strings.Contains(pp, "camera=(self)") || strings.Contains(pp, "geolocation=(self)") {
		t.Fatalf("camera/geolocation must stay disabled: %q", pp)
	}
}
