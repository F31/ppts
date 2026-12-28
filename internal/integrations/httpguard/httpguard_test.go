package httpguard

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestValidateIPBlocksMetadataAndEnforcesPrivatePolicy(t *testing.T) {
	strict := Options{AllowPrivate: false, AllowLoopback: false}
	for _, ip := range []string{"169.254.169.254", "169.254.1.1", "100.100.100.200", "0.0.0.0", "224.0.0.1"} {
		if err := ValidateIP(net.ParseIP(ip), DefaultOptions()); err == nil {
			t.Fatalf("%s should always be blocked even in permissive mode", ip)
		}
	}
	if err := ValidateIP(net.ParseIP("127.0.0.1"), strict); err == nil {
		t.Fatal("strict mode must block loopback")
	}
	if err := ValidateIP(net.ParseIP("10.0.0.5"), strict); err == nil {
		t.Fatal("strict mode must block RFC1918")
	}
	if err := ValidateIP(net.ParseIP("10.0.0.5"), DefaultOptions()); err != nil {
		t.Fatalf("default self-hosted options should allow LAN private IP: %v", err)
	}
}

func TestNewClientBlocksCrossOriginRedirect(t *testing.T) {
	var secondHit bool
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondHit = true
		_, _ = w.Write([]byte("should not reach"))
	}))
	defer srv2.Close()
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", srv2.URL+"/next")
		w.WriteHeader(http.StatusFound)
	}))
	defer srv1.Close()

	c := NewClient(Options{AllowLoopback: true}, 0)
	req, _ := http.NewRequest(http.MethodGet, srv1.URL+"/redir", nil)
	req.Header.Set("X-API-Key", "super-secret")
	resp, err := c.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil || secondHit {
		t.Fatalf("cross-origin redirect must be blocked before sending key (err=%v, secondHit=%v)", err, secondHit)
	}
}

func TestValidateURLRejectsBadSchemeUserinfoAndMetadataIP(t *testing.T) {
	for _, raw := range []string{"file:///etc/passwd", "ftp://x", "http://user:pw@example.com/v1", "http://169.254.169.254/latest", "http://metadata.google.internal/"} {
		if err := ValidateURL(raw, DefaultOptions()); err == nil {
			t.Fatalf("ValidateURL should reject %s", raw)
		}
	}
	if err := ValidateURL("http://127.0.0.1:8000/v1", DefaultOptions()); err != nil {
		t.Fatalf("local TTS base URL should be allowed: %v", err)
	}
	if _, err := CheckDialAddress(context.Background(), "127.0.0.1:8080", DefaultOptions()); err != nil {
		t.Fatalf("CheckDialAddress loopback: %v", err)
	}
}
