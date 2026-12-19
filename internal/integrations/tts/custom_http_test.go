package tts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/F31/ppts/internal/integrations/customhttp"
)

func TestCustomHTTPProviderSynthesizeBinaryWAV(t *testing.T) {
	wav := smallWAV(t)
	var gotPath, gotAuth, gotContentType string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("X-API-Key")
		gotContentType = r.Header.Get("Content-Type")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "audio/wav")
		_, _ = w.Write(wav)
	}))
	defer srv.Close()

	opts := &customhttp.Config{
		Path:            "/custom/tts",
		AuthHeader:      "X-API-Key",
		RequestFormat:   customhttp.FormatJSON,
		RequestTemplate: `{"model":"{{model}}","input":"{{text}}","voice":"{{voice}}","sample_rate":"{{sampleRate}}","speed":"{{speed}}"}`,
		ResponseType:    customhttp.ResponseBinary,
	}
	p := NewCustomHTTPProvider(CustomHTTPConfig{
		BaseURL: srv.URL, APIKey: "sk-test", Model: "custom-model", Voice: "fallback-voice", Options: opts,
	})
	res, err := p.Synthesize(context.Background(), SynthesisRequest{
		Text: "你好，世界", VoiceID: "voice-1", Language: "zh-CN",
		SpeechControl: SpeechControl{RatePercent: 120}, SampleRate: 24000,
	})
	if err != nil {
		t.Fatalf("synthesize: %v", err)
	}
	if gotPath != "/custom/tts" || gotAuth != "sk-test" || !strings.HasPrefix(gotContentType, "application/json") {
		t.Fatalf("request path=%q auth=%q content-type=%q", gotPath, gotAuth, gotContentType)
	}
	if gotBody["model"] != "custom-model" || gotBody["input"] != "你好，世界" || gotBody["voice"] != "voice-1" {
		t.Fatalf("request body = %+v", gotBody)
	}
	if sr, ok := gotBody["sample_rate"].(float64); !ok || sr != 24000 {
		t.Fatalf("sample_rate should be number 24000, got %T %v", gotBody["sample_rate"], gotBody["sample_rate"])
	}
	if speed, ok := gotBody["speed"].(float64); !ok || speed != 1.2 {
		t.Fatalf("speed should be 1.2, got %T %v", gotBody["speed"], gotBody["speed"])
	}
	if res.Format != "audio/wav" || res.RealDurationMS <= 0 || len(res.Audio) == 0 || res.Alignment == nil {
		t.Fatalf("synthesis result = %+v", res)
	}
	if res.BillingUnit != "char" || res.BillingQuantity != int64(len([]rune("你好，世界"))) {
		t.Fatalf("billing = %s/%d", res.BillingUnit, res.BillingQuantity)
	}
}

func TestCustomHTTPProviderJSONBase64AndURLResponses(t *testing.T) {
	wav := smallWAV(t)
	b64 := base64.StdEncoding.EncodeToString(wav)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/b64":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":{"audio":"`+b64+`"}}`)
		case "/json-url":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":{"url":"/files/out.wav"}}`)
		case "/files/out.wav":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wav)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	base := CustomHTTPConfig{BaseURL: srv.URL, APIKey: "k", Model: "m"}
	b64Cfg := base
	b64Cfg.Options = &customhttp.Config{
		Path: "/b64", RequestTemplate: `{"model":"{{model}}","input":"{{text}}"}`,
		ResponseType: customhttp.ResponseJSONBase64, ResponsePath: "data.audio",
	}
	res, err := NewCustomHTTPProvider(b64Cfg).Synthesize(context.Background(), SynthesisRequest{Text: "测试"})
	if err != nil || res.RealDurationMS <= 0 {
		t.Fatalf("base64 response: res=%+v err=%v", res, err)
	}

	urlCfg := base
	urlCfg.Options = &customhttp.Config{
		Path: "/json-url", RequestTemplate: `{"model":"{{model}}","input":"{{text}}"}`,
		ResponseType: customhttp.ResponseJSONURL, ResponsePath: "data.url",
	}
	res, err = NewCustomHTTPProvider(urlCfg).Synthesize(context.Background(), SynthesisRequest{Text: "测试"})
	if err != nil || res.RealDurationMS <= 0 {
		t.Fatalf("url response: res=%+v err=%v", res, err)
	}
}

func TestCustomHTTPProviderAllowsEmptyKeyAndClassifiesErrors(t *testing.T) {
	wav := smallWAV(t)
	status := http.StatusOK
	var gotAuth = "unset"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if status != http.StatusOK {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"message":"upstream says no"}}`)
			return
		}
		_, _ = w.Write(wav)
	}))
	defer srv.Close()

	p := NewCustomHTTPProvider(CustomHTTPConfig{BaseURL: srv.URL, Model: "m", Options: &customhttp.Config{Path: "/tts"}})
	if _, err := p.Synthesize(context.Background(), SynthesisRequest{Text: "测试"}); err != nil {
		t.Fatalf("empty key custom endpoint should work: %v", err)
	}
	if gotAuth != "" {
		t.Fatalf("empty key must not send Authorization, got %q", gotAuth)
	}

	status = http.StatusUnauthorized
	_, err := p.Synthesize(context.Background(), SynthesisRequest{Text: "测试"})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusUnauthorized {
		t.Fatalf("401 err = %v", err)
	}
	var retry *RetryableError
	if errors.As(err, &retry) {
		t.Fatalf("401 must not be retryable: %v", err)
	}

	status = http.StatusTooManyRequests
	_, err = p.Synthesize(context.Background(), SynthesisRequest{Text: "测试"})
	if !errors.As(err, &retry) || !errors.As(err, &httpErr) || httpErr.Status != http.StatusTooManyRequests {
		t.Fatalf("429 err = %v", err)
	}

	status = http.StatusOK
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "not-a-wav")
	}))
	defer bad.Close()
	pBad := NewCustomHTTPProvider(CustomHTTPConfig{BaseURL: bad.URL, Model: "m", Options: &customhttp.Config{Path: "/tts"}})
	if _, err := pBad.Synthesize(context.Background(), SynthesisRequest{Text: "测试"}); err == nil || !strings.Contains(err.Error(), "WAV") {
		t.Fatalf("non-wav response err = %v", err)
	}
}
