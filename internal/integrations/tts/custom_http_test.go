package tts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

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

func TestCustomHTTPProviderCloneVoice(t *testing.T) {
	var gotPath, gotAuth, gotModel, gotName, gotText, gotFile, gotContentType string
	var gotAudio []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(4 << 20); err != nil {
			t.Errorf("parse multipart: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotModel = r.FormValue("model")
		gotName = r.FormValue("customName")
		gotText = r.FormValue("text")
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("file field: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		gotFile = header.Filename
		gotContentType = header.Header.Get("Content-Type")
		gotAudio, _ = io.ReadAll(file)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"uri":"speech:ppts-test:abc"}`)
	}))
	defer srv.Close()

	opts := &customhttp.Config{
		Path:              "/v1/audio/speech",
		ResponseType:      customhttp.ResponseBinary,
		ClonePath:         "/v1/uploads/audio/voice",
		CloneResponsePath: "uri",
	}
	p := NewCustomHTTPProvider(CustomHTTPConfig{BaseURL: srv.URL, APIKey: "sk-clone", Model: "FunAudioLLM/CosyVoice2-0.5B", Options: opts})
	if !p.SupportsVoiceClone() {
		t.Fatal("配置了 ClonePath 应声明支持远端克隆")
	}
	id, err := p.CloneVoice(context.Background(), VoiceCloneRequest{
		Name: "我的声音", Text: "参考文本", Audio: []byte("RIFF-sample"), Filename: "sample.wav", ContentType: "audio/wav",
	})
	if err != nil {
		t.Fatalf("CloneVoice: %v", err)
	}
	if id != "speech:ppts-test:abc" {
		t.Fatalf("voice id = %q", id)
	}
	if gotPath != "/v1/uploads/audio/voice" || gotAuth != "Bearer sk-clone" {
		t.Fatalf("clone request path=%q auth=%q", gotPath, gotAuth)
	}
	if gotModel != "FunAudioLLM/CosyVoice2-0.5B" || gotName != "我的声音" || gotText != "参考文本" {
		t.Fatalf("clone fields model=%q name=%q text=%q", gotModel, gotName, gotText)
	}
	if gotFile != "sample.wav" || gotContentType != "audio/wav" || string(gotAudio) != "RIFF-sample" {
		t.Fatalf("clone file name=%q ct=%q bytes=%q", gotFile, gotContentType, string(gotAudio))
	}

	noClone := NewCustomHTTPProvider(CustomHTTPConfig{BaseURL: srv.URL, Model: "m", Options: &customhttp.Config{Path: "/tts"}})
	if noClone.SupportsVoiceClone() {
		t.Fatal("未配置 ClonePath 不应声明支持克隆")
	}
	if _, err := noClone.CloneVoice(context.Background(), VoiceCloneRequest{Text: "x", Audio: []byte("a")}); err == nil {
		t.Fatal("未配置克隆应报错")
	}
}

func TestCustomHTTPProviderChunksOnLoopback(t *testing.T) {
	var mu sync.Mutex
	inputs := map[string]int{}
	var textBuf strings.Builder
	for i := 0; i < 12; i++ {
		fmt.Fprintf(&textBuf, "第%d页介绍本地语音模型的接入方式与注意事项，讲稿需要被稳定合成；", i)
	}
	long := textBuf.String()
	chunks := splitTTSChunks(long, localTTSChunkRunes)
	if len(chunks) < 3 {
		t.Fatalf("测试文本应切成至少 3 块，实际 %d", len(chunks))
	}
	indexOf := make(map[string]int, len(chunks))
	for i, c := range chunks {
		indexOf[c] = i
	}
	var inFlight, maxInFlight int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Input string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		idx, ok := indexOf[body.Input]
		if !ok {
			t.Errorf("unexpected chunk input: %q", body.Input)
		}
		mu.Lock()
		inputs[body.Input]++
		inFlight++
		if inFlight > maxInFlight {
			maxInFlight = inFlight
		}
		mu.Unlock()
		time.Sleep(25 * time.Millisecond)
		mu.Lock()
		inFlight--
		mu.Unlock()
		// 用首采样值标记块序号，最终音频里可按顺序读回，验证并发后仍保序拼接。
		wav := smallWAV(t)
		putU16(wav[44:46], uint16((idx+1)*100))
		_, _ = w.Write(wav)
	}))
	defer srv.Close()
	p := NewCustomHTTPProvider(CustomHTTPConfig{BaseURL: srv.URL, Model: "local", Options: &customhttp.Config{Path: "/tts"}})
	res, err := p.Synthesize(context.Background(), SynthesisRequest{Text: long})
	if err != nil {
		t.Fatalf("synthesize: %v", err)
	}
	mu.Lock()
	gotRequests, peak := len(inputs), maxInFlight
	mu.Unlock()
	if gotRequests != len(chunks) {
		t.Fatalf("应每块请求一次：got=%d want=%d", gotRequests, len(chunks))
	}
	for _, c := range chunks {
		if inputs[c] != 1 {
			t.Fatalf("chunk requested %d times: %q", inputs[c], c)
		}
	}
	if peak < 2 {
		t.Fatalf("分块应受限并发执行，实际峰值并发 %d", peak)
	}
	if peak > localTTSChunkConcurrency {
		t.Fatalf("分块并发超过上限：peak=%d limit=%d", peak, localTTSChunkConcurrency)
	}
	samples, sr, ch, ok := wavPCM16(res.Audio)
	if !ok || sr != 16000 || ch != 1 {
		t.Fatalf("拼接结果不是 16kHz 单声道 PCM16 WAV: ok=%v sr=%d ch=%d", ok, sr, ch)
	}
	if len(samples) != len(chunks)*16000 {
		t.Fatalf("拼接样本数 = %d, want %d", len(samples), len(chunks)*16000)
	}
	for i := range chunks {
		if got := int(samples[i*16000]); got != (i+1)*100 {
			t.Fatalf("第 %d 块在拼接结果中的顺序/内容不对: sample=%d want=%d", i, got, (i+1)*100)
		}
	}
	if res.RealDurationMS < int64(len(chunks))*900 {
		t.Fatalf("拼接后时长应随块数增长，duration=%d chunks=%d", res.RealDurationMS, len(chunks))
	}
}
