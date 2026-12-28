package render

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/F31/ppts/internal/config"
)

// TokenFromEnv 读取渲染服务共享 Bearer token（PPTS_RENDERER_TOKEN）。
func TokenFromEnv() string {
	return strings.TrimSpace(config.String("PPTS_RENDERER_TOKEN", ""))
}

func bearerTokenOK(r *http.Request, token string) bool {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	parts := strings.Fields(raw)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(parts[1]), []byte(token)) == 1
}

// withRendererTokenAuth 包装渲染服务 HTTP handler；token 为空时不启用（兼容旧内网直连部署）。
func withRendererTokenAuth(token string, next http.Handler) http.Handler {
	if strings.TrimSpace(token) == "" {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !bearerTokenOK(r, token) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "unauthorized", "", "missing or invalid bearer token")
			return
		}
		next.ServeHTTP(w, r)
	})
}

type rendererTokenRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (t rendererTokenRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header = req.Header.Clone()
	clone.Header.Set("Authorization", "Bearer "+t.token)
	return t.base.RoundTrip(clone)
}

func withRendererClientToken(hc *http.Client, token string) *http.Client {
	if token == "" || hc == nil {
		return hc
	}
	clone := *hc
	base := hc.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	clone.Transport = rendererTokenRoundTripper{token: token, base: base}
	return &clone
}
