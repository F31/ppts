package asr

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTranscribeSendsMultipartAndCleansTokens(t *testing.T) {
	var gotPath, gotAuth, gotModel, gotFile string
	var gotFilename string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("parse multipart: %v", err)
		}
		gotModel = r.FormValue("model")
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Fatalf("form file: %v", err)
		}
		defer file.Close()
		gotFilename = header.Filename
		raw, _ := io.ReadAll(file)
		gotFile = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"<|zh|><|NEUTRAL|>你好，这是一段测试录音。<|endofprompt|>"}`))
	}))
	defer srv.Close()

	p, err := NewOpenAICompatible(Config{BaseURL: srv.URL + "/", APIKey: "test-key"})
	if err != nil {
		t.Fatal(err)
	}
	text, err := p.Transcribe(context.Background(), []byte("fake-audio"), "sample.webm", "audio/webm")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text != "你好，这是一段测试录音。" {
		t.Fatalf("unexpected text %q", text)
	}
	if gotPath != "/v1/audio/transcriptions" {
		t.Fatalf("path = %q", gotPath)
	}
	if gotAuth != "Bearer test-key" {
		t.Fatalf("auth = %q", gotAuth)
	}
	if gotModel != DefaultModel {
		t.Fatalf("model = %q", gotModel)
	}
	if gotFilename != "sample.webm" || gotFile != "fake-audio" {
		t.Fatalf("file = %q/%q", gotFilename, gotFile)
	}
}

func TestTranscribeBaseWithV1AndUpstreamError(t *testing.T) {
	status := http.StatusOK
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"message":"model not found"}`))
			return
		}
		_, _ = w.Write([]byte(`{"text":"hello world"}`))
	}))
	defer srv.Close()

	p, err := NewOpenAICompatible(Config{BaseURL: srv.URL + "/v1", APIKey: "k", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	text, err := p.Transcribe(context.Background(), []byte("x"), "", "")
	if err != nil || text != "hello world" {
		t.Fatalf("text=%q err=%v", text, err)
	}
	if gotPath != "/v1/audio/transcriptions" {
		t.Fatalf("path = %q", gotPath)
	}

	status = http.StatusNotFound
	if _, err := p.Transcribe(context.Background(), []byte("x"), "a.wav", "audio/wav"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("want upstream status error, got %v", err)
	}
}

func TestNewOpenAICompatibleRequiresCreds(t *testing.T) {
	if _, err := NewOpenAICompatible(Config{APIKey: "k"}); err == nil {
		t.Fatal("empty base url should fail")
	}
	if _, err := NewOpenAICompatible(Config{BaseURL: "http://x"}); err == nil {
		t.Fatal("empty api key should fail")
	}
}

func TestUpstreamStatusErrorAndAuthClassification(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":30014,"message":"Token is invalid."}`))
	}))
	defer srv.Close()
	p, err := NewOpenAICompatible(Config{BaseURL: srv.URL, APIKey: "bad-key"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Transcribe(context.Background(), []byte("x"), "a.wav", "audio/wav")
	var up *UpstreamStatusError
	if !errors.As(err, &up) || up.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want typed 401 upstream error, got %#v", err)
	}
	if !strings.Contains(err.Error(), "Token is invalid.") {
		t.Fatalf("upstream body should be preserved: %v", err)
	}
	if !IsAuthError(err) {
		t.Fatal("401 must be classified as auth error")
	}
	if !IsAuthError(&UpstreamStatusError{StatusCode: http.StatusForbidden}) {
		t.Fatal("403 must be classified as auth error")
	}
	if IsAuthError(&UpstreamStatusError{StatusCode: http.StatusInternalServerError}) {
		t.Fatal("500 must not be classified as auth error")
	}
	// 只靠文本匹配不能误判为鉴权失败（分类必须依赖类型化状态码）。
	if IsAuthError(errors.New("asr: upstream status 401: Token is invalid.")) {
		t.Fatal("plain text error must not be classified as auth error")
	}
}
