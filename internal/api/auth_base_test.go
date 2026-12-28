package api

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/F31/ppts/internal/mail"
)

type captureMailSender struct{ msgs []mail.Message }

func (s *captureMailSender) Send(_ context.Context, m mail.Message) error {
	s.msgs = append(s.msgs, m)
	return nil
}

func TestPublicBaseRejectsHostHeaderPoisoning(t *testing.T) {
	t.Setenv("PPTS_AUTH_ALLOW_HOST_BASE_URL", "false")
	sender := &captureMailSender{}
	var logBuf bytes.Buffer
	d := &authDeps{mailer: sender, logger: log.New(&logBuf, "", 0)}
	req := httptest.NewRequest(http.MethodPost, "http://evil.example/auth/forgot-password", nil)
	req.Host = "evil.example"

	base := d.publicBase(req)
	if base != "" {
		t.Fatalf("publicBase derived from Host header: %q", base)
	}
	d.sendResetEmail(context.Background(), "t", "victim@example.com", "tok123", base)
	if len(sender.msgs) != 0 {
		t.Fatalf("reset email sent with untrusted Host link: %+v", sender.msgs)
	}

	// 配置了显式可信基址后，即使请求 Host 是恶意的也只使用可信基址。
	d.baseURL = "https://app.example.com/ppts/"
	base = d.publicBase(req)
	if base != "https://app.example.com/ppts" {
		t.Fatalf("configured base = %q", base)
	}
	d.sendResetEmail(context.Background(), "t", "victim@example.com", "tok123", base)
	if len(sender.msgs) != 1 {
		t.Fatalf("expected 1 reset email, got %d", len(sender.msgs))
	}
	body := sender.msgs[0].Text
	if !strings.Contains(body, "https://app.example.com/ppts/reset-password?token=tok123") || strings.Contains(body, "evil.example") {
		t.Fatalf("unexpected reset link body: %s", body)
	}

	// 显式开发开关开启时才允许按请求 Host 推导。
	t.Setenv("PPTS_AUTH_ALLOW_HOST_BASE_URL", "true")
	if got := (&authDeps{}).publicBase(req); got != "http://evil.example" {
		t.Fatalf("explicit dev host-base override = %q", got)
	}
}
