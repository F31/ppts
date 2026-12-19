package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/F31/ppts/internal/gateway"
	"github.com/F31/ppts/internal/integrations/customhttp"
)

type transcribeGatewayStore struct {
	*fakeGatewayStore
	cfgs map[gateway.Kind]*gateway.Config
}

func (s *transcribeGatewayStore) Resolve(_ context.Context, _ string, kind gateway.Kind) (*gateway.Config, error) {
	if c, ok := s.cfgs[kind]; ok && c != nil {
		return c, nil
	}
	return nil, gateway.ErrNotFound
}

func multipartAudioRequest(t *testing.T, data []byte, filename, contentType string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("sample", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/voice-clones/transcribe", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	_ = contentType
	return req.WithContext(context.WithValue(req.Context(), principalKey{}, Principal{TenantID: "tenant-1", UserID: "user-1"}))
}

func TestVoiceCloneTranscribeReturnsText(t *testing.T) {
	var gotAudio, gotFilename, gotContentType, gotTenant string
	deps := voiceCloneDeps{
		transcriber: func(_ context.Context, tenantID string, audio []byte, filename, contentType string) (string, error) {
			gotTenant, gotAudio, gotFilename, gotContentType = tenantID, string(audio), filename, contentType
			return "你好，这是一段测试录音。", nil
		},
	}
	req := multipartAudioRequest(t, []byte("fake-audio-bytes"), "sample.webm", "audio/webm")
	rr := httptest.NewRecorder()
	voiceCloneTranscribe(rr, req, deps)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Text != "你好，这是一段测试录音。" {
		t.Fatalf("text = %q", out.Text)
	}
	if gotTenant != "tenant-1" || gotAudio != "fake-audio-bytes" || gotFilename != "sample.webm" {
		t.Fatalf("stub got tenant=%q file=%q audio=%q", gotTenant, gotFilename, gotAudio)
	}
	if gotContentType == "" {
		t.Fatal("content type should be forwarded")
	}
}

func TestVoiceCloneTranscribeFailureIs502(t *testing.T) {
	deps := voiceCloneDeps{
		transcriber: func(context.Context, string, []byte, string, string) (string, error) {
			return "", errors.New("asr: upstream status 500: boom")
		},
	}
	rr := httptest.NewRecorder()
	voiceCloneTranscribe(rr, multipartAudioRequest(t, []byte("x"), "a.webm", "audio/webm"), deps)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("status = %d body=%s", rr.Code, rr.Body.String())
	}
	if !strings.Contains(rr.Body.String(), "asr_failed") {
		t.Fatalf("want asr_failed code, got %s", rr.Body.String())
	}
}

func TestVoiceCloneTranscribeRejectsEmptySample(t *testing.T) {
	called := false
	deps := voiceCloneDeps{
		transcriber: func(context.Context, string, []byte, string, string) (string, error) {
			called = true
			return "x", nil
		},
	}
	rr := httptest.NewRecorder()
	voiceCloneTranscribe(rr, multipartAudioRequest(t, nil, "a.webm", "audio/webm"), deps)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rr.Code)
	}
	if called {
		t.Fatal("empty sample must not call transcriber")
	}
}

func TestTranscribeSampleReturnsFastFallbackWhilePrimaryHangs(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"来自兜底网关"}`))
	}))
	defer fallback.Close()
	store := &transcribeGatewayStore{
		fakeGatewayStore: newFakeGatewayStore(),
		cfgs: map[gateway.Kind]*gateway.Config{
			gateway.KindTTS: {Provider: "siliconflow", BaseURL: primary.URL, APIKey: "k-primary"},
			gateway.KindLLM: {BaseURL: fallback.URL, APIKey: "k-fallback"},
		},
	}
	deps := voiceCloneDeps{gateways: store}
	start := time.Now()
	text, err := deps.transcribeSample(context.Background(), "t1", []byte("audio"), "sample.wav", "audio/wav")
	if err != nil {
		t.Fatalf("transcribeSample err = %v", err)
	}
	if text != "来自兜底网关" {
		t.Fatalf("text = %q", text)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("fallback success should not wait for hanging primary, elapsed=%v", elapsed)
	}
}

func TestTranscribeSamplePrefersPrimaryError(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "primary boom", http.StatusInternalServerError)
	}))
	defer primary.Close()
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "fallback boom", http.StatusInternalServerError)
	}))
	defer fallback.Close()
	store := &transcribeGatewayStore{
		fakeGatewayStore: newFakeGatewayStore(),
		cfgs: map[gateway.Kind]*gateway.Config{
			gateway.KindTTS: {Provider: "siliconflow", BaseURL: primary.URL, APIKey: "k-primary"},
			gateway.KindLLM: {BaseURL: fallback.URL, APIKey: "k-fallback"},
		},
	}
	deps := voiceCloneDeps{gateways: store}
	_, err := deps.transcribeSample(context.Background(), "t1", []byte("audio"), "sample.wav", "audio/wav")
	if err == nil || !strings.Contains(err.Error(), "primary boom") {
		t.Fatalf("want primary error, got %v", err)
	}
}

func TestASRCandidateConfigs(t *testing.T) {
	store := &transcribeGatewayStore{
		fakeGatewayStore: newFakeGatewayStore(),
		cfgs: map[gateway.Kind]*gateway.Config{
			// 本地 CosyVoice 协议不支持 OpenAI 转写接口，应跳过。
			gateway.KindTTS: {Provider: gateway.ProviderCosyVoice, BaseURL: "http://127.0.0.1:50000", APIKey: "x"},
			gateway.KindLLM: {BaseURL: "https://llm.example.com", APIKey: "k-llm"},
		},
	}
	got := asrCandidateConfigs(context.Background(), store, "t1")
	if len(got) != 1 || got[0].BaseURL != "https://llm.example.com" || got[0].APIKey != "k-llm" {
		t.Fatalf("cosyvoice tts should be skipped, got %+v", got)
	}

	// OpenAI 兼容 TTS 与 LLM 同源同 key 时去重，只保留 TTS 一个候选。
	store.cfgs[gateway.KindTTS] = &gateway.Config{Provider: "openai_compatible", BaseURL: "https://api.siliconflow.cn", APIKey: "k-sf"}
	store.cfgs[gateway.KindLLM] = &gateway.Config{BaseURL: "https://api.siliconflow.cn", APIKey: "k-sf"}
	got = asrCandidateConfigs(context.Background(), store, "t1")
	if len(got) != 1 || got[0].APIKey != "k-sf" {
		t.Fatalf("same base+key should dedupe, got %+v", got)
	}

	// 不同 key 时 TTS 优先、LLM 兜底。
	store.cfgs[gateway.KindLLM] = &gateway.Config{BaseURL: "https://api.siliconflow.cn", APIKey: "k-other"}
	got = asrCandidateConfigs(context.Background(), store, "t1")
	if len(got) != 2 || got[0].APIKey != "k-sf" || got[1].APIKey != "k-other" {
		t.Fatalf("expected TTS then LLM, got %+v", got)
	}
}

func TestASRCandidatePrefersIndependentASRGateway(t *testing.T) {
	store := &transcribeGatewayStore{fakeGatewayStore: newFakeGatewayStore(), cfgs: map[gateway.Kind]*gateway.Config{
		gateway.KindASR: {Name: "asr", Provider: gateway.ProviderSiliconFlow, BaseURL: "https://asr.example.com", APIKey: "sk-asr", Model: "custom/asr-model"},
		gateway.KindTTS: {Name: "tts", Provider: gateway.ProviderSiliconFlow, BaseURL: "https://tts.example.com", APIKey: "sk-tts", Model: "tts-model"},
		gateway.KindLLM: {Name: "llm", Provider: gateway.ProviderOpenAICompatible, BaseURL: "https://llm.example.com", APIKey: "sk-llm", Model: "llm-model"},
	}}
	cfgs := asrCandidateConfigs(context.Background(), store, "tenant-1")
	if len(cfgs) != 1 {
		t.Fatalf("candidates = %d, want only independent ASR gateway: %+v", len(cfgs), cfgs)
	}
	if cfgs[0].BaseURL != "https://asr.example.com" || cfgs[0].APIKey != "sk-asr" || cfgs[0].Model != "custom/asr-model" {
		t.Fatalf("asr candidate = %+v", cfgs[0])
	}
	// 独立 ASR 网关存在但缺 key 时，不得静默回退到 TTS/LLM 网关的凭据。
	store.cfgs[gateway.KindASR] = &gateway.Config{Name: "asr", BaseURL: "https://asr.example.com"}
	if got := asrCandidateConfigs(context.Background(), store, "tenant-1"); len(got) != 0 {
		t.Fatalf("broken ASR gateway must not fall back to other gateways: %+v", got)
	}
}

func TestASRCandidateCustomHTTPGateway(t *testing.T) {
	var gotPath, gotAuth, gotModel, gotFileField, gotFile string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("parse multipart: %v", err)
		}
		gotModel = r.FormValue("model")
		file, _, err := r.FormFile("audio")
		if err != nil {
			t.Fatalf("form file: %v", err)
		}
		defer file.Close()
		raw, _ := io.ReadAll(file)
		gotFileField, gotFile = "audio", string(raw)
		_, _ = w.Write([]byte(`{"result":{"text":"<|zh|>自定义转写结果"}}`))
	}))
	defer srv.Close()

	customOptions := &customhttp.Config{
		Path: "/custom/asr", RequestFormat: customhttp.FormatMultipart,
		RequestTemplate: `{"model":"{{model}}"}`,
		FileField:       "audio", ResponseType: customhttp.ResponseJSONText, ResponsePath: "result.text",
	}
	store := &transcribeGatewayStore{
		fakeGatewayStore: newFakeGatewayStore(),
		cfgs: map[gateway.Kind]*gateway.Config{
			gateway.KindASR: {
				Name: "custom-asr", Provider: gateway.ProviderCustomHTTP, BaseURL: srv.URL,
				Model: "custom-asr-model", Options: customOptions,
			},
			// custom_http 的 TTS 网关不能充当 ASR 兜底候选。
			gateway.KindTTS: {
				Name: "custom-tts", Provider: gateway.ProviderCustomHTTP, BaseURL: srv.URL,
				APIKey: "k-tts", Options: &customhttp.Config{Path: "/tts"},
			},
		},
	}
	cfgs := asrCandidateConfigs(context.Background(), store, "tenant-1")
	if len(cfgs) != 1 || cfgs[0].Options == nil || cfgs[0].Options.Path != "/custom/asr" || cfgs[0].APIKey != "" {
		t.Fatalf("custom asr candidates = %+v", cfgs)
	}
	deps := voiceCloneDeps{gateways: store}
	text, err := deps.transcribeSample(context.Background(), "tenant-1", []byte("sample-audio"), "sample.wav", "audio/wav")
	if err != nil || text != "自定义转写结果" {
		t.Fatalf("transcribeSample text=%q err=%v", text, err)
	}
	if gotPath != "/custom/asr" || gotAuth != "" || gotModel != "custom-asr-model" || gotFileField != "audio" || gotFile != "sample-audio" {
		t.Fatalf("request path=%q auth=%q model=%q field=%q file=%q", gotPath, gotAuth, gotModel, gotFileField, gotFile)
	}

	// 旧回退路径也必须跳过 custom_http TTS（不会把自定义合成接口当转写接口调用）。
	fallbackOnly := &transcribeGatewayStore{
		fakeGatewayStore: newFakeGatewayStore(),
		cfgs: map[gateway.Kind]*gateway.Config{
			gateway.KindTTS: {Name: "custom-tts", Provider: gateway.ProviderCustomHTTP, BaseURL: srv.URL, APIKey: "k", Options: &customhttp.Config{Path: "/tts"}},
		},
	}
	if got := asrCandidateConfigs(context.Background(), fallbackOnly, "tenant-1"); len(got) != 0 {
		t.Fatalf("custom_http TTS must not be ASR fallback candidate: %+v", got)
	}
}
