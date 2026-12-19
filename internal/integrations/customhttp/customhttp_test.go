package customhttp

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestRenderPreservesTypesAndEscapesStrings(t *testing.T) {
	tpl := `{"model":"{{model}}","input":"{{text}}","voice":"{{voice}}","sample_rate":"{{sampleRate}}","speed":"{{speed}}","stream":"{{stream}}","messages":[{"role":"user","content":"请朗读：{{text}}"}]}`
	vars := map[string]any{
		"model":      "tts-1",
		"text":       `你好 "世界"` + "\n第二行",
		"voice":      "alloy",
		"sampleRate": 24000,
		"speed":      1.25,
		"stream":     false,
	}
	raw, err := Render(tpl, vars)
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("render output is not valid JSON: %v (%s)", err, raw)
	}
	if got["model"] != "tts-1" || got["voice"] != "alloy" {
		t.Fatalf("string fields = %v", got)
	}
	if got["input"] != vars["text"] {
		t.Fatalf("escaped text = %q want %q", got["input"], vars["text"])
	}
	// 整个字符串值恰好为一个占位符时保留数字/布尔类型。
	if sr, ok := got["sample_rate"].(float64); !ok || sr != 24000 {
		t.Fatalf("sample_rate should be number, got %T %v", got["sample_rate"], got["sample_rate"])
	}
	if sp, ok := got["speed"].(float64); !ok || sp != 1.25 {
		t.Fatalf("speed should be number, got %T %v", got["speed"], got["speed"])
	}
	if st, ok := got["stream"].(bool); !ok || st {
		t.Fatalf("stream should be bool false, got %T %v", got["stream"], got["stream"])
	}
	msgs := got["messages"].([]any)
	content := msgs[0].(map[string]any)["content"]
	if content != "请朗读："+vars["text"].(string) {
		t.Fatalf("interpolated content = %q", content)
	}
}

func TestRenderRejectsUnknownPlaceholderAndBadTemplate(t *testing.T) {
	if _, err := Render(`{"model":"{{model}}","x":"{{nope}}"}`, map[string]any{"model": "m"}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("unknown placeholder err = %v", err)
	}
	if _, err := Render(`["not","object"]`, nil); err == nil {
		t.Fatal("template must be a JSON object")
	}
	if _, err := Render(`{"a":1} trailing`, nil); err == nil {
		t.Fatal("trailing content should be rejected")
	}
	if err := ValidateTemplate(`{"text":"{{text}}"}`, "model", "text"); err != nil {
		t.Fatalf("valid template rejected: %v", err)
	}
	if err := ValidateTemplate(`{"text":"{{voice}}"}`, "model", "text"); err == nil || !strings.Contains(err.Error(), "voice") {
		t.Fatalf("disallowed placeholder err = %v", err)
	}
}

func TestLookupAndBase64Extraction(t *testing.T) {
	body := []byte(`{"data":{"items":[{"audio":"QUJD"}]},"choices":[{"message":{"content":"你好"}}]}`)
	if s, err := StringAt(body, "choices.0.message.content"); err != nil || s != "你好" {
		t.Fatalf("StringAt = %q err=%v", s, err)
	}
	if s, err := StringAt(body, "choices[0].message.content"); err != nil || s != "你好" {
		t.Fatalf("StringAt bracket = %q err=%v", s, err)
	}
	audio, err := Base64At(body, "data.items[0].audio")
	if err != nil || string(audio) != "ABC" {
		t.Fatalf("Base64At = %q err=%v", string(audio), err)
	}
	dataURI := []byte(`{"audio":"` + "data:audio/wav;base64," + base64.StdEncoding.EncodeToString([]byte("RIFF-WAV")) + `"}`)
	audio, err = Base64At(dataURI, "audio")
	if err != nil || string(audio) != "RIFF-WAV" {
		t.Fatalf("Base64At data uri = %q err=%v", string(audio), err)
	}
	if _, err := StringAt(body, "choices.1.message.content"); err == nil {
		t.Fatal("out of range index should error")
	}
	if _, err := StringAt(body, "missing.field"); err == nil {
		t.Fatal("missing field should error")
	}
	if _, err := StringAt(body, "data"); err == nil {
		t.Fatal("non-string field should error")
	}
	if _, err := Lookup([]byte(`not json`), "text"); err == nil {
		t.Fatal("invalid JSON should error")
	}
}

func TestValidateRejectsUnsafeConfig(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"bad method", Config{Method: "TRACE"}, "method"},
		{"bad format", Config{RequestFormat: "xml"}, "requestFormat"},
		{"bad response type", Config{ResponseType: "xml"}, "responseType"},
		{"bad timeout", Config{TimeoutSeconds: 301}, "timeoutSeconds"},
		{"bad path scheme", Config{Path: "ftp://host/x"}, "http(s)"},
		{"bad template", Config{RequestTemplate: `{"a":`}, "模板"},
		{"bad header name", Config{Headers: map[string]string{"Bad Header": "x"}}, "请求头名称"},
		{"header injection", Config{Headers: map[string]string{"X-Test": "a\r\nb"}}, "换行"},
		{"bad response path", Config{ResponsePath: "a..b"}, "空段"},
		{"bad file field", Config{FileField: `f"x`}, "fileField"},
		{"bad auth prefix", Config{AuthPrefix: "Bearer\r\n"}, "authPrefix"},
	}
	for _, tc := range cases {
		err := tc.cfg.Validate()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want contains %q", tc.name, err, tc.want)
		}
	}
	valid := Config{Path: "https://example.com/v1/audio/speech", Method: "post", Headers: map[string]string{"X-Key": "v"}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestWithDefaultsAndAuthHeader(t *testing.T) {
	got := (Config{}).WithDefaults(DefaultASR())
	if got.Path != "/v1/audio/transcriptions" || got.RequestFormat != FormatMultipart ||
		got.ResponseType != ResponseJSONText || got.ResponsePath != "text" || got.FileField != "file" {
		t.Fatalf("asr defaults = %+v", got)
	}
	if !(Config{}).IsZero() || (Config{Path: "/x"}).IsZero() || (Config{Headers: map[string]string{}}).IsZero() == false {
		t.Fatal("IsZero mismatch")
	}

	cfg := Config{}
	if h, p := cfg.AuthHeaderAndPrefix(); h != "Authorization" || p != "Bearer " {
		t.Fatalf("default auth = %q %q", h, p)
	}
	cfg = Config{AuthHeader: "X-API-Key"}
	if h, p := cfg.AuthHeaderAndPrefix(); h != "X-API-Key" || p != "" {
		t.Fatalf("custom header auth = %q %q", h, p)
	}
	cfg = Config{AuthHeader: "Authorization", AuthPrefix: "Token "}
	if h, p := cfg.AuthHeaderAndPrefix(); h != "Authorization" || p != "Token " {
		t.Fatalf("custom prefix auth = %q %q", h, p)
	}

	req, _ := http.NewRequest(http.MethodPost, "http://example.com", nil)
	req.Header.Set("Content-Type", "application/json")
	ApplyHeaders(req, Config{Headers: map[string]string{"X-Org": "demo"}, AuthHeader: "X-API-Key"}, "sk-1")
	if req.Header.Get("X-API-Key") != "sk-1" || req.Header.Get("X-Org") != "demo" || req.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("headers = %v", req.Header)
	}
	req2, _ := http.NewRequest(http.MethodPost, "http://example.com", nil)
	ApplyHeaders(req2, Config{}, "")
	if req2.Header.Get("Authorization") != "" {
		t.Fatal("empty apiKey should not send auth header")
	}
}

func TestResolveURLAndReference(t *testing.T) {
	if got, err := ResolveURL("https://api.example.com/", "/v1/audio/speech"); err != nil || got != "https://api.example.com/v1/audio/speech" {
		t.Fatalf("ResolveURL = %q err=%v", got, err)
	}
	if got, err := ResolveURL("https://api.example.com", "https://other.example.com/x"); err != nil || got != "https://other.example.com/x" {
		t.Fatalf("ResolveURL absolute = %q err=%v", got, err)
	}
	if _, err := ResolveURL("https://api.example.com", "ftp://x/y"); err == nil {
		t.Fatal("non-http url must fail")
	}
	if _, err := ResolveURL("not-a-url", "/x"); err == nil {
		t.Fatal("invalid base url must fail")
	}
	if got, err := ResolveReference("https://api.example.com/v1", "audio/out.wav"); err != nil || got != "https://api.example.com/v1/audio/out.wav" {
		t.Fatalf("ResolveReference = %q err=%v", got, err)
	}
}
