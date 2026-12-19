package gateway

import "testing"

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

func TestEffectiveProviderAndVoiceCloneCapability(t *testing.T) {
	if got := EffectiveProvider("", "https://api.siliconflow.cn"); got != ProviderSiliconFlow {
		t.Fatalf("empty provider on siliconflow host = %q", got)
	}
	if got := EffectiveProvider("openai_compatible", "https://api.siliconflow.cn/"); got != ProviderSiliconFlow {
		t.Fatalf("legacy openai_compatible on siliconflow host = %q", got)
	}
	if got := EffectiveProvider("openai_compatible", "https://api.example.com"); got != ProviderOpenAICompatible {
		t.Fatalf("other host provider = %q", got)
	}
	if got := EffectiveProvider("cosyvoice", "http://127.0.0.1:50000"); got != ProviderCosyVoice {
		t.Fatalf("cosyvoice provider = %q", got)
	}
	if !SupportsVoiceClone("siliconflow", "https://api.example.com") {
		t.Fatal("siliconflow provider should support clone")
	}
	if !SupportsVoiceClone("cosyvoice", "http://127.0.0.1:50000") {
		t.Fatal("cosyvoice should support clone")
	}
	if SupportsVoiceClone("openai_compatible", "https://api.example.com") {
		t.Fatal("generic openai_compatible must not claim clone support")
	}
	if !SupportsRemoteVoiceClone("openai_compatible", "https://api.siliconflow.cn") {
		t.Fatal("legacy siliconflow row should be treated as remote clone capable")
	}
	if SupportsRemoteVoiceClone("cosyvoice", "http://127.0.0.1:50000") {
		t.Fatal("cosyvoice is local zero-shot, not remote upload")
	}
}
