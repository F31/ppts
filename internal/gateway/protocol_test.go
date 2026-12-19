package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/F31/ppts/internal/integrations/customhttp"
	"github.com/F31/ppts/internal/integrations/tts"
)

func TestProtocolCatalogAndCapabilities(t *testing.T) {
	catalog := ProtocolCatalog()
	if len(catalog) < 4 {
		t.Fatalf("catalog entries = %d, want >= 4", len(catalog))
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

	// TTS：除 CosyVoice 零样本外的网关统一为 custom_http；配置 ClonePath 才具备远端克隆能力。
	if got := EffectiveProtocol(KindTTS, "", "https://api.siliconflow.cn"); got != ProviderCustomHTTP {
		t.Fatalf("empty tts protocol = %q", got)
	}
	if got := EffectiveProtocol(KindTTS, "openai_compatible", "https://api.example.com"); got != ProviderCustomHTTP {
		t.Fatalf("legacy tts protocol = %q", got)
	}
	if CloneModeFor(KindTTS, ProviderCustomHTTP, "https://api.siliconflow.cn") != "" {
		t.Fatal("custom_http without ClonePath must not claim clone")
	}
	cloneOpts := customhttp.DefaultTTS()
	cloneOpts.ClonePath = "/v1/uploads/audio/voice"
	if CloneModeForConfig(KindTTS, ProviderCustomHTTP, "https://api.siliconflow.cn", &cloneOpts) != "remote" {
		t.Fatal("custom_http with ClonePath should support remote clone")
	}
	if CloneModeFor(KindTTS, ProviderCosyVoice, "http://127.0.0.1:50000") != "zero_shot" {
		t.Fatal("cosyvoice should support zero-shot reference")
	}
	if HasCapability(CapabilitiesFor(KindTTS, ProviderOpenAICompatible, "https://api.example.com"), CapabilityCloneRemote) {
		t.Fatal("generic tts gateway must not expose clone capability without ClonePath")
	}

	// ASR：统一 custom_http，带默认转写模板与转写能力。
	if got := EffectiveProtocol(KindASR, "", "https://api.siliconflow.cn"); got != ProviderCustomHTTP {
		t.Fatalf("asr protocol = %q", got)
	}
	if CloneModeFor(KindASR, ProviderCustomHTTP, "https://api.siliconflow.cn") != "" {
		t.Fatal("asr must not claim tts clone capability")
	}
	if !HasCapability(CapabilitiesFor(KindASR, ProviderCustomHTTP, "https://api.siliconflow.cn"), CapabilityTranscribe) {
		t.Fatal("asr gateway must declare transcription capability")
	}
	desc, ok := LookupProtocol(KindASR, ProviderCustomHTTP)
	if !ok || desc.Defaults.Options == nil || desc.Defaults.Options.Path == "" {
		t.Fatalf("asr custom_http descriptor = %+v ok=%v", desc, ok)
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

	cfg := &Config{Kind: KindASR, Provider: ProviderCustomHTTP, BaseURL: srv.URL, APIKey: "sk-asr", Model: "FunAudioLLM/SenseVoiceSmall"}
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

func TestCustomHTTPProtocolAndOptions(t *testing.T) {
	// 协议目录同时提供 TTS / ASR 的 custom_http，默认映射下发到界面。
	for _, kind := range []Kind{KindTTS, KindASR} {
		desc, ok := LookupProtocol(kind, ProviderCustomHTTP)
		if !ok {
			t.Fatalf("missing custom_http descriptor for %s", kind)
		}
		if desc.Defaults.Options == nil || desc.Defaults.Options.Path == "" || desc.Defaults.Options.RequestTemplate == "" {
			t.Fatalf("custom_http defaults incomplete for %s: %+v", kind, desc.Defaults.Options)
		}
		if HasCapability(desc.Capabilities, CapabilityCloneRemote) || HasCapability(desc.Capabilities, CapabilityCloneReference) {
			t.Fatalf("custom_http %s must not claim clone capability: %+v", kind, desc.Capabilities)
		}
	}
	if EffectiveProtocol(KindTTS, ProviderCustomHTTP, "https://api.siliconflow.cn") != ProviderCustomHTTP {
		t.Fatal("custom_http protocol must not be normalized to siliconflow")
	}
	if !HasCapability(CapabilitiesFor(KindTTS, ProviderCustomHTTP, "https://x.example"), CapabilitySpeech) {
		t.Fatal("custom tts must declare speech capability")
	}
	if !HasCapability(CapabilitiesFor(KindASR, ProviderCustomHTTP, "https://x.example"), CapabilityTranscribe) {
		t.Fatal("custom asr must declare transcribe capability")
	}

	// 非 custom_http 协议不接受非空 options（CosyVoice 为内置零样本协议）。
	bad := &customhttp.Config{Path: "/x"}
	if opts, err := PrepareProtocolOptions(KindTTS, ProviderCosyVoice, "http://127.0.0.1:50000", bad); err == nil || opts != nil {
		t.Fatalf("non-custom options should be rejected: opts=%+v err=%v", opts, err)
	}
	if opts, err := PrepareProtocolOptions(KindTTS, ProviderCosyVoice, "http://127.0.0.1:50000", nil); err != nil || opts != nil {
		t.Fatalf("nil options for builtin protocol should be fine: opts=%+v err=%v", opts, err)
	}

	// custom_http 缺省补全默认模板与鉴权头。
	opts, err := PrepareProtocolOptions(KindTTS, ProviderCustomHTTP, "https://tts.example", nil)
	if err != nil {
		t.Fatalf("prepare default tts options: %v", err)
	}
	if opts.Path != "/v1/audio/speech" || opts.ResponseType != customhttp.ResponseBinary ||
		opts.AuthHeader != "Authorization" || opts.AuthPrefix != "Bearer " {
		t.Fatalf("default tts options = %+v", opts)
	}
	asrOpts, err := PrepareProtocolOptions(KindASR, ProviderCustomHTTP, "https://asr.example", nil)
	if err != nil {
		t.Fatalf("prepare default asr options: %v", err)
	}
	if asrOpts.Path != "/v1/audio/transcriptions" || asrOpts.RequestFormat != customhttp.FormatMultipart ||
		asrOpts.ResponseType != customhttp.ResponseJSONText || asrOpts.ResponsePath != "text" {
		t.Fatalf("default asr options = %+v", asrOpts)
	}

	// 占位符必须在该类别允许列表内。
	_, err = PrepareProtocolOptions(KindTTS, ProviderCustomHTTP, "https://tts.example", &customhttp.Config{
		RequestTemplate: `{"input":"{{text}}","x":"{{audioBase64}}"}`,
	})
	if err == nil || !strings.Contains(err.Error(), "audioBase64") {
		t.Fatalf("disallowed TTS placeholder err = %v", err)
	}
	// TTS 不支持 multipart / json_text。
	if _, err := PrepareProtocolOptions(KindTTS, ProviderCustomHTTP, "https://tts.example", &customhttp.Config{RequestFormat: customhttp.FormatMultipart}); err == nil {
		t.Fatal("TTS multipart should be rejected")
	}
	if _, err := PrepareProtocolOptions(KindTTS, ProviderCustomHTTP, "https://tts.example", &customhttp.Config{
		ResponseType: customhttp.ResponseJSONBase64,
	}); err == nil {
		t.Fatal("json response type without responsePath should be rejected")
	}
	if _, err := PrepareProtocolOptions(KindASR, ProviderCustomHTTP, "https://asr.example", &customhttp.Config{
		ResponseType: customhttp.ResponseBinary,
	}); err == nil {
		t.Fatal("ASR binary response type should be rejected")
	}
	// ASR JSON + Base64 模板合法。
	if _, err := PrepareProtocolOptions(KindASR, ProviderCustomHTTP, "https://asr.example", &customhttp.Config{
		RequestFormat:   customhttp.FormatJSON,
		RequestTemplate: `{"model":"{{model}}","audio":"{{audioBase64}}"}`,
	}); err != nil {
		t.Fatalf("valid asr json options rejected: %v", err)
	}

	// 构建供应商：TTS 返回 custom 适配器；ASR 允许空密钥。
	ttsProvider := NewTTSProvider(&Config{Kind: KindTTS, Provider: ProviderCustomHTTP, BaseURL: "https://tts.example", Model: "m", Options: opts})
	if _, ok := ttsProvider.(*tts.CustomHTTPProvider); !ok {
		t.Fatalf("custom tts provider type = %T", ttsProvider)
	}
	asrProvider, err := NewASRProvider(&Config{Kind: KindASR, Provider: ProviderCustomHTTP, BaseURL: "https://asr.example", Model: "m", Options: asrOpts})
	if err != nil || asrProvider == nil {
		t.Fatalf("custom asr provider = %v err=%v", asrProvider, err)
	}
}

func TestPrepareProtocolOptionsCloneMapping(t *testing.T) {
	opts, err := PrepareProtocolOptions(KindTTS, ProviderCustomHTTP, "https://sf.example", &customhttp.Config{
		ClonePath: "/v1/uploads/audio/voice",
	})
	if err != nil {
		t.Fatalf("prepare clone options: %v", err)
	}
	if opts.CloneRequestTemplate == "" || opts.CloneFileField != "file" || opts.CloneMethod != "POST" {
		t.Fatalf("clone defaults missing: %+v", opts)
	}
	if got := CloneModeForConfig(KindTTS, ProviderCustomHTTP, "https://sf.example", opts); got != "remote" {
		t.Fatalf("clone mode = %q, want remote", got)
	}
	if _, err := PrepareProtocolOptions(KindTTS, ProviderCustomHTTP, "https://sf.example", &customhttp.Config{
		ClonePath: "/v1/uploads/audio/voice", CloneRequestTemplate: `{"x":"{{bogus}}"}`,
	}); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("clone template bad placeholder err = %v", err)
	}
	if _, err := PrepareProtocolOptions(KindTTS, ProviderCustomHTTP, "https://sf.example", &customhttp.Config{
		CloneRequestTemplate: `{"model":"{{model}}"}`,
	}); err == nil {
		t.Fatal("clone fields without clonePath should be rejected")
	}
}

func TestProbeCustomHTTPGateway(t *testing.T) {
	wav := probeSilenceWAV()
	var ttsPath, ttsAuth, asrPath, asrModel, asrFile string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/custom/tts":
			ttsPath = r.URL.Path
			ttsAuth = r.Header.Get("X-API-Key")
			_, _ = w.Write(wav)
		case "/custom/asr":
			asrPath = r.URL.Path
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("parse multipart: %v", err)
			}
			asrModel = r.FormValue("model")
			f, _, err := r.FormFile("audio")
			if err != nil {
				t.Errorf("form file: %v", err)
				return
			}
			defer f.Close()
			raw, _ := io.ReadAll(f)
			asrFile = string(raw)
			_, _ = w.Write([]byte(`{"result":{"text":"probe ok"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ttsCfg := &Config{
		Kind: KindTTS, Provider: ProviderCustomHTTP, BaseURL: srv.URL, APIKey: "sk-custom", Model: "tts-m",
		Options: &customhttp.Config{
			Path: "/custom/tts", AuthHeader: "X-API-Key", RequestTemplate: `{"model":"{{model}}","input":"{{text}}"}`,
		},
	}
	if latency, err := Probe(context.Background(), ttsCfg); err != nil || latency < 0 {
		t.Fatalf("custom tts probe latency=%d err=%v", latency, err)
	}
	if ttsPath != "/custom/tts" || ttsAuth != "sk-custom" {
		t.Fatalf("tts probe path=%q auth=%q", ttsPath, ttsAuth)
	}

	asrCfg := &Config{
		Kind: KindASR, Provider: ProviderCustomHTTP, BaseURL: srv.URL, Model: "asr-m",
		Options: &customhttp.Config{
			Path: "/custom/asr", RequestFormat: customhttp.FormatMultipart,
			RequestTemplate: `{"model":"{{model}}"}`,
			FileField:       "audio", ResponseType: customhttp.ResponseJSONText, ResponsePath: "result.text",
		},
	}
	if latency, err := Probe(context.Background(), asrCfg); err != nil || latency < 0 {
		t.Fatalf("custom asr probe latency=%d err=%v", latency, err)
	}
	if asrPath != "/custom/asr" || asrModel != "asr-m" || asrFile != string(wav) {
		t.Fatalf("asr probe path=%q model=%q fileLen=%d", asrPath, asrModel, len(asrFile))
	}
}
