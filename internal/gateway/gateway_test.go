package gateway

import (
	"testing"

	"github.com/F31/ppts/internal/integrations/customhttp"
)

func TestMaskKey(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"short", "****"},
		{"12345678", "****"},
		{"sk-abcdefghij", "sk-****hij"},
	}
	for _, c := range cases {
		if got := MaskKey(c.in); got != c.want {
			t.Errorf("MaskKey(%q) = %q want %q", c.in, got, c.want)
		}
	}
}

func TestDefaultIfEmpty(t *testing.T) {
	if defaultIfEmpty("", "fb") != "fb" {
		t.Errorf("empty should return fallback")
	}
	if defaultIfEmpty("  ", "fb") != "fb" {
		t.Errorf("blank should return fallback")
	}
	if defaultIfEmpty("a/", "fb") != "a" {
		t.Errorf("should trim trailing slash, got %q", defaultIfEmpty("a/", "fb"))
	}
	if defaultIfEmpty("a", "fb") != "a" {
		t.Errorf("should keep value")
	}
}

func TestEffectiveProtocolAndVoiceCloneCapability(t *testing.T) {
	if got := EffectiveProtocol(KindTTS, "", "https://api.siliconflow.cn"); got != ProviderCustomHTTP {
		t.Fatalf("empty tts provider should normalize to custom_http, got %q", got)
	}
	if got := EffectiveProtocol(KindTTS, "openai_compatible", "https://api.example.com"); got != ProviderCustomHTTP {
		t.Fatalf("legacy tts provider = %q", got)
	}
	if got := EffectiveProtocol(KindTTS, ProviderCosyVoice, "http://127.0.0.1:50000"); got != ProviderCosyVoice {
		t.Fatalf("cosyvoice provider = %q", got)
	}
	if got := EffectiveProtocol(KindASR, "siliconflow", "https://api.siliconflow.cn"); got != ProviderCustomHTTP {
		t.Fatalf("legacy asr provider = %q", got)
	}
	if got := EffectiveProtocol(KindLLM, "siliconflow", "https://api.siliconflow.cn"); got != ProviderOpenAICompatible {
		t.Fatalf("llm provider = %q", got)
	}
	if CloneModeForConfig(KindTTS, ProviderCosyVoice, "http://127.0.0.1:50000", nil) != "zero_shot" {
		t.Fatal("cosyvoice should support zero-shot reference")
	}
	cloneOpts := customhttp.DefaultTTS()
	cloneOpts.ClonePath = "/v1/uploads/audio/voice"
	if CloneModeForConfig(KindTTS, ProviderCustomHTTP, "https://api.example.com", &cloneOpts) != "remote" {
		t.Fatal("custom_http with clonePath should support remote clone")
	}
	if CloneModeFor(KindTTS, ProviderCustomHTTP, "https://api.example.com") != "" {
		t.Fatal("custom_http without clonePath must not claim clone support")
	}
	if CloneModeFor(KindASR, ProviderCustomHTTP, "https://api.example.com") != "" {
		t.Fatal("asr must not claim clone support")
	}
}
