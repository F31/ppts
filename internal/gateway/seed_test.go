package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// seedMemStore 是仅覆盖 SeedFromEnv 所需行为的最小内存 Store。
type seedMemStore struct {
	rows map[string]*Gateway
	keys map[string]string
}

func newSeedMemStore() *seedMemStore {
	return &seedMemStore{rows: map[string]*Gateway{}, keys: map[string]string{}}
}

func seedMemKey(tenantID, name string, kind Kind) string {
	return tenantID + "|" + name + "|" + string(kind)
}

func (s *seedMemStore) List(_ context.Context, tenantID string, kind Kind) ([]*Gateway, error) {
	var out []*Gateway
	for _, g := range s.rows {
		if g.TenantID == tenantID && g.Kind == kind {
			cp := *g
			out = append(out, &cp)
		}
	}
	return out, nil
}

func (s *seedMemStore) Get(_ context.Context, tenantID, name string, kind Kind) (*Gateway, error) {
	g, ok := s.rows[seedMemKey(tenantID, name, kind)]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *g
	return &cp, nil
}

func (s *seedMemStore) ResolveNamed(_ context.Context, tenantID, name string, kind Kind) (*Config, error) {
	g, ok := s.rows[seedMemKey(tenantID, name, kind)]
	if !ok {
		return nil, ErrNotFound
	}
	return &Config{
		Name: g.Name, Kind: g.Kind, Provider: g.Provider, BaseURL: g.BaseURL,
		Model: g.Model, VisionModel: g.VisionModel, Voice: g.Voice,
		SampleRate: g.SampleRate, Options: g.Options, Version: g.Version,
	}, nil
}

func (s *seedMemStore) Create(_ context.Context, gw *Gateway, apiKey string) error {
	k := seedMemKey(gw.TenantID, gw.Name, gw.Kind)
	if _, ok := s.rows[k]; ok {
		return ErrExists
	}
	cp := *gw
	s.rows[k] = &cp
	s.keys[k] = apiKey
	return nil
}

func (s *seedMemStore) Update(context.Context, *Gateway, string) error {
	return errors.New("not implemented")
}
func (s *seedMemStore) ChangeKind(context.Context, *Gateway, Kind, string) error {
	return errors.New("not implemented")
}
func (s *seedMemStore) Delete(context.Context, string, string, Kind) error { return nil }
func (s *seedMemStore) SetDefault(context.Context, string, string, Kind) error {
	return errors.New("not implemented")
}

func seedRowsOf(t *testing.T, st *seedMemStore, kind Kind) []*Gateway {
	t.Helper()
	rows, err := st.List(context.Background(), PlatformTenantID, kind)
	if err != nil {
		t.Fatalf("list %s: %v", kind, err)
	}
	return rows
}

func TestSeedFromEnvLegacySiliconFlowDefaults(t *testing.T) {
	st := newSeedMemStore()
	if err := SeedFromEnv(context.Background(), st, Env{
		TTSProvider: "siliconflow", TTSAPIKey: "sk-tts",
		LLMProvider: "siliconflow", LLMAPIKey: "sk-llm",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	tts := seedRowsOf(t, st, KindTTS)
	if len(tts) != 1 {
		t.Fatalf("tts rows = %d", len(tts))
	}
	gw := tts[0]
	if gw.Provider != ProviderCustomHTTP || gw.BaseURL != "https://api.siliconflow.cn" {
		t.Fatalf("tts gateway = %+v", gw)
	}
	if gw.Model != "FunAudioLLM/CosyVoice2-0.5B" || gw.Voice != "FunAudioLLM/CosyVoice2-0.5B:alex" {
		t.Fatalf("tts defaults model=%q voice=%q", gw.Model, gw.Voice)
	}
	if gw.Options == nil || gw.Options.ClonePath != "/v1/uploads/audio/voice" {
		t.Fatalf("siliconflow tts options should keep clone defaults: %+v", gw.Options)
	}
	if CloneModeForConfig(KindTTS, gw.Provider, gw.BaseURL, gw.Options) != "remote" {
		t.Fatal("legacy siliconflow tts should still expose remote clone")
	}
	// 旧部署的 ASR 仍由 TTS 凭据与地址自动播种，协议归一为 custom_http。
	asrRows := seedRowsOf(t, st, KindASR)
	if len(asrRows) != 1 {
		t.Fatalf("asr rows = %d", len(asrRows))
	}
	if asrRows[0].Provider != ProviderCustomHTTP || asrRows[0].BaseURL != "https://api.siliconflow.cn" {
		t.Fatalf("asr gateway = %+v", asrRows[0])
	}
	if st.keys[seedMemKey(PlatformTenantID, "env", KindASR)] != "sk-tts" {
		t.Fatal("asr should inherit legacy siliconflow tts api key")
	}
	if asrRows[0].Options == nil || asrRows[0].Options.ResponsePath != "text" {
		t.Fatalf("asr options = %+v", asrRows[0].Options)
	}
}

func TestSeedFromEnvGenericCustomHTTPNoCloneByDefault(t *testing.T) {
	st := newSeedMemStore()
	if err := SeedFromEnv(context.Background(), st, Env{
		TTSProvider: "custom_http", TTSBaseURL: "http://127.0.0.1:18080/", TTSAPIKey: "local-key",
		TTSModel: "my-tts-model",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	tts := seedRowsOf(t, st, KindTTS)
	if len(tts) != 1 {
		t.Fatalf("tts rows = %d", len(tts))
	}
	gw := tts[0]
	if gw.Provider != ProviderCustomHTTP || gw.BaseURL != "http://127.0.0.1:18080" {
		t.Fatalf("tts gateway = %+v", gw)
	}
	if gw.Model != "my-tts-model" || gw.Voice != "" {
		t.Fatalf("generic tts should not inherit siliconflow model/voice: model=%q voice=%q", gw.Model, gw.Voice)
	}
	if gw.Options == nil || gw.Options.Path != "/v1/audio/speech" {
		t.Fatalf("generic tts should carry default request mapping: %+v", gw.Options)
	}
	if gw.Options.ClonePath != "" {
		t.Fatalf("generic tts must not claim clone support without explicit clone path: %q", gw.Options.ClonePath)
	}
	if CloneModeForConfig(KindTTS, gw.Provider, gw.BaseURL, gw.Options) != "" {
		t.Fatal("generic custom_http tts without clonePath must not report clone mode")
	}
	// 通用 custom_http TTS 的上游未必提供转写接口，不应自动播种 ASR。
	if rows := seedRowsOf(t, st, KindASR); len(rows) != 0 {
		t.Fatalf("generic tts should not auto-seed asr, got %d", len(rows))
	}
}

func TestSeedFromEnvCustomHTTPClonePathAndSiliconFlowHost(t *testing.T) {
	st := newSeedMemStore()
	if err := SeedFromEnv(context.Background(), st, Env{
		TTSProvider: "custom_http", TTSBaseURL: "https://gw.example.com", TTSAPIKey: "k",
		TTSModel: "tts-1", TTSClonePath: "/api/voices/clone",
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	gw := seedRowsOf(t, st, KindTTS)[0]
	if gw.Options == nil || gw.Options.ClonePath != "/api/voices/clone" {
		t.Fatalf("clone path not applied: %+v", gw.Options)
	}
	if gw.Options.CloneMethod != "POST" || gw.Options.CloneFileField != "file" ||
		!strings.Contains(gw.Options.CloneRequestTemplate, "{{text}}") {
		t.Fatalf("clone defaults not filled: %+v", gw.Options)
	}
	if CloneModeForConfig(KindTTS, gw.Provider, gw.BaseURL, gw.Options) != "remote" {
		t.Fatal("explicit clone path should expose remote clone")
	}

	// custom_http 指向硅基流动域名时，仍补硅基默认模型/音色与克隆映射。
	st2 := newSeedMemStore()
	if err := SeedFromEnv(context.Background(), st2, Env{
		TTSProvider: "custom_http", TTSBaseURL: "https://api.siliconflow.cn/", TTSAPIKey: "k",
	}); err != nil {
		t.Fatalf("seed sf host: %v", err)
	}
	gw2 := seedRowsOf(t, st2, KindTTS)[0]
	if gw2.Model != "FunAudioLLM/CosyVoice2-0.5B" || gw2.Voice != "FunAudioLLM/CosyVoice2-0.5B:alex" ||
		gw2.Options.ClonePath != "/v1/uploads/audio/voice" {
		t.Fatalf("siliconflow host should get sf defaults: %+v options=%+v", gw2, gw2.Options)
	}
}

func TestSeedFromEnvCustomHTTPValidationIsolated(t *testing.T) {
	st := newSeedMemStore()
	err := SeedFromEnv(context.Background(), st, Env{
		TTSProvider: "custom_http", TTSBaseURL: "http://127.0.0.1:18080", TTSAPIKey: "k",
		// 缺 TTSModel
		LLMProvider: "siliconflow", LLMAPIKey: "sk-llm",
		ASRAPIKey: "sk-asr", ASRBaseURL: "http://127.0.0.1:9000",
	})
	if err == nil || !strings.Contains(err.Error(), "PPTS_TTS_MODEL") {
		t.Fatalf("expected tts model validation error, got %v", err)
	}
	// TTS 配置错误不应阻止 LLM / ASR 播种。
	if rows := seedRowsOf(t, st, KindTTS); len(rows) != 0 {
		t.Fatalf("invalid tts should not seed, got %d", len(rows))
	}
	if rows := seedRowsOf(t, st, KindLLM); len(rows) != 1 {
		t.Fatalf("llm should still seed despite tts error, got %d", len(rows))
	}
	asrRows := seedRowsOf(t, st, KindASR)
	if len(asrRows) != 1 || asrRows[0].Provider != ProviderCustomHTTP {
		t.Fatalf("explicit asr env should seed custom_http: %+v", asrRows)
	}
	if st.keys[seedMemKey(PlatformTenantID, "env", KindASR)] != "sk-asr" {
		t.Fatal("explicit asr key not stored")
	}
}

func TestTTSConfigFromEnv(t *testing.T) {
	cfg, key, err := TTSConfigFromEnv(Env{
		TTSProvider: "custom_http", TTSBaseURL: "http://127.0.0.1:18080/", TTSAPIKey: "k",
		TTSModel: "m", TTSVoice: "v",
	})
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	if key != "k" || cfg.Provider != ProviderCustomHTTP || cfg.BaseURL != "http://127.0.0.1:18080" ||
		cfg.Model != "m" || cfg.Voice != "v" || cfg.Options == nil || cfg.Options.ClonePath != "" {
		t.Fatalf("cfg=%+v key=%q opts=%+v", cfg, key, cfg.Options)
	}
	raw, err := json.Marshal(cfg.Options)
	if err != nil || !strings.Contains(string(raw), `"path":"/v1/audio/speech"`) {
		t.Fatalf("options json = %s err=%v", raw, err)
	}
	if _, _, err := TTSConfigFromEnv(Env{TTSProvider: "openai"}); err == nil ||
		!strings.Contains(err.Error(), "unsupported PPTS_TTS_PROVIDER") {
		t.Fatalf("unknown provider should error, got %v", err)
	}
	// 显式克隆路径要求合法的字符串路径。
	if _, _, err := TTSConfigFromEnv(Env{
		TTSProvider: "siliconflow", TTSAPIKey: "k", TTSClonePath: "/bad path\n",
	}); err == nil {
		t.Fatal("invalid clone path should be rejected")
	}
}

func TestIsSiliconFlowBaseURL(t *testing.T) {
	for _, raw := range []string{
		"https://api.siliconflow.cn", "https://api.siliconflow.cn/v1", "https://siliconflow.com",
		"https://API.SILICONFLOW.CN:443/x",
	} {
		if !isSiliconFlowBaseURL(raw) {
			t.Errorf("%q should be siliconflow host", raw)
		}
	}
	for _, raw := range []string{
		"", "not a url", "http://127.0.0.1:18080", "https://example.com", "https://evil-siliconflow.cn.attacker.com",
	} {
		if isSiliconFlowBaseURL(raw) {
			t.Errorf("%q should not be siliconflow host", raw)
		}
	}
}
