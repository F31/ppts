package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProtocolCatalogAndCapabilities(t *testing.T) {
	catalog := ProtocolCatalog()
	if len(catalog) < 6 {
		t.Fatalf("catalog entries = %d, want >= 6", len(catalog))
	}
	kinds := map[Kind]int{}
	for _, p := range catalog {
		kinds[p.Kind]++
		if p.ID == "" || p.LabelKey == "" || len(p.Capabilities) == 0 {
			t.Fatalf("incomplete protocol descriptor: %+v", p)
		}
	}
	for _, k := range AllKinds() {
		if kinds[k] == 0 {
			t.Fatalf("protocol catalog has no entry for kind %q", k)
		}
	}

	// TTS：旧 openai_compatible + 硅基流动地址必须归一到 siliconflow（兼容历史行）。
	if got := EffectiveProtocol(KindTTS, "", "https://api.siliconflow.cn"); got != ProviderSiliconFlow {
		t.Fatalf("legacy tts protocol = %q", got)
	}
	if CloneModeFor(KindTTS, ProviderSiliconFlow, "https://api.siliconflow.cn") != "remote" {
		t.Fatal("siliconflow should support remote clone")
	}
	if CloneModeFor(KindTTS, ProviderCosyVoice, "http://127.0.0.1:50000") != "zero_shot" {
		t.Fatal("cosyvoice should support zero-shot reference")
	}
	if CloneModeFor(KindTTS, ProviderOpenAICompatible, "https://api.example.com") != "" {
		t.Fatal("generic openai compatible must not claim clone")
	}
	if HasCapability(CapabilitiesFor(KindTTS, ProviderOpenAICompatible, "https://api.example.com"), CapabilityCloneRemote) {
		t.Fatal("generic openai compatible must not expose clone capability")
	}

	// ASR：独立类别，硅基流动域名归一到 siliconflow，带模型默认模板。
	if got := EffectiveProtocol(KindASR, "", "https://api.siliconflow.cn"); got != ProviderSiliconFlow {
		t.Fatalf("asr protocol = %q", got)
	}
	if CloneModeFor(KindASR, ProviderSiliconFlow, "https://api.siliconflow.cn") != "" {
		t.Fatal("asr must not claim tts clone capability")
	}
	if !HasCapability(CapabilitiesFor(KindASR, ProviderSiliconFlow, "https://api.siliconflow.cn"), CapabilityTranscribe) {
		t.Fatal("asr gateway must declare transcription capability")
	}
	desc, ok := LookupProtocol(KindASR, ProviderSiliconFlow)
	if !ok || desc.Defaults.Model == "" || desc.Defaults.BaseURL == "" {
		t.Fatalf("asr siliconflow descriptor = %+v ok=%v", desc, ok)
	}

	// LLM：OpenAI 兼容协议，声明的能力应包含视觉。
	if !HasCapability(CapabilitiesFor(KindLLM, "siliconflow", "https://api.siliconflow.cn"), CapabilityVision) {
		t.Fatal("llm protocol must declare vision capability")
	}
	if EffectiveProtocol(KindLLM, "siliconflow", "https://api.siliconflow.cn") != ProviderOpenAICompatible {
		t.Fatal("llm provider should normalize to openai_compatible")
	}
}

func TestProbeASRClassifiesSuccessAndCredentials(t *testing.T) {
	var gotPath, gotModel, gotAuth string
	var gotAudio []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		mr, err := r.MultipartReader()
		if err != nil {
			t.Errorf("multipart: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for {
			part, err := mr.NextPart()
			if err != nil {
				break
			}
			data, _ := io.ReadAll(part)
			switch part.FormName() {
			case "model":
				gotModel = string(data)
			case "file":
				gotAudio = data
			}
			_ = part.Close()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"探活成功"}`))
	}))
	defer srv.Close()

	cfg := &Config{Kind: KindASR, Provider: ProviderSiliconFlow, BaseURL: srv.URL, APIKey: "sk-asr", Model: "FunAudioLLM/SenseVoiceSmall"}
	if _, err := Probe(context.Background(), cfg); err != nil {
		t.Fatalf("probe asr failed: %v", err)
	}
	if gotPath != "/v1/audio/transcriptions" {
		t.Fatalf("asr path = %q", gotPath)
	}
	if gotModel != "FunAudioLLM/SenseVoiceSmall" {
		t.Fatalf("asr model = %q", gotModel)
	}
	if gotAuth != "Bearer sk-asr" {
		t.Fatalf("asr auth = %q", gotAuth)
	}
	if len(gotAudio) < 44 || !strings.HasPrefix(string(gotAudio[:4]), "RIFF") {
		t.Fatalf("asr probe should send a wav sample, got %d bytes", len(gotAudio))
	}

	// 401 必须归为凭据类，而不是笼统的 upstream 错误。
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"invalid token"}`))
	}))
	defer bad.Close()
	cfg.BaseURL = bad.URL
	_, err := Probe(context.Background(), cfg)
	if err == nil {
		t.Fatal("expected probe failure for 401")
	}
	if code := ProbeCodeOf(err); code != string(ProbeCodeCredentials) {
		t.Fatalf("probe code = %q err=%v", code, err)
	}
}

func TestProtocolCatalogJSONShape(t *testing.T) {
	raw, err := json.Marshal(ProtocolCatalog())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"kind":"asr"`, `"capabilities":["asr.transcribe"]`, `"defaults"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("catalog json missing %s: %s", want, raw)
		}
	}
}
