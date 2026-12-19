package asr

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/F31/ppts/internal/integrations/customhttp"
)

func TestTranscribeCustomMultipart(t *testing.T) {
	var gotPath, gotAuth, gotModel, gotLang, gotFileField, gotFilename, gotFile string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("X-API-Key")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatalf("parse multipart: %v", err)
		}
		gotModel = r.FormValue("model")
		gotLang = r.FormValue("lang")
		file, header, err := r.FormFile("audio")
		if err != nil {
			t.Fatalf("form file: %v", err)
		}
		defer file.Close()
		gotFileField = "audio"
		gotFilename = header.Filename
		raw, _ := io.ReadAll(file)
		gotFile = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"text":"<|zh|><|NEUTRAL|>你好，这是自定义识别。<|endofprompt|>"}}`)
	}))
	defer srv.Close()

	p, err := NewOpenAICompatible(Config{
		BaseURL: srv.URL, APIKey: "sk-custom", Model: "my-asr",
		Options: &customhttp.Config{
			Path:            "/recognize",
			AuthHeader:      "X-API-Key",
			RequestFormat:   customhttp.FormatMultipart,
			RequestTemplate: `{"model":"{{model}}","lang":"zh"}`,
			FileField:       "audio",
			ResponseType:    customhttp.ResponseJSONText,
			ResponsePath:    "data.text",
		},
	})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	text, err := p.Transcribe(context.Background(), []byte("fake-audio"), "sample.wav", "audio/wav")
	if err != nil {
		t.Fatalf("transcribe: %v", err)
	}
	if text != "你好，这是自定义识别。" {
		t.Fatalf("text = %q", text)
	}
	if gotPath != "/recognize" || gotAuth != "sk-custom" || gotModel != "my-asr" || gotLang != "zh" {
		t.Fatalf("request path=%q auth=%q model=%q lang=%q", gotPath, gotAuth, gotModel, gotLang)
	}
	if gotFileField != "audio" || gotFilename != "sample.wav" || gotFile != "fake-audio" {
		t.Fatalf("file field=%q name=%q data=%q", gotFileField, gotFilename, gotFile)
	}
}

func TestTranscribeCustomJSONBase64AndEmptyKey(t *testing.T) {
	var gotPath, gotAuth, gotModel, gotAudio, gotFilename string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		gotModel, _ = body["model"].(string)
		gotAudio, _ = body["audio"].(string)
		gotFilename, _ = body["filename"].(string)
		_, _ = io.WriteString(w, `{"result":{"transcript":"hello world"}}`)
	}))
	defer srv.Close()

	p, err := NewOpenAICompatible(Config{
		BaseURL: srv.URL, Model: "json-asr",
		Options: &customhttp.Config{
			Path:            "/asr-json",
			RequestFormat:   customhttp.FormatJSON,
			RequestTemplate: `{"model":"{{model}}","audio":"{{audioBase64}}","filename":"{{filename}}","size":"{{audioSize}}"}`,
			ResponseType:    customhttp.ResponseJSONText,
			ResponsePath:    "result.transcript",
		},
	})
	if err != nil {
		t.Fatalf("new provider: %v", err)
	}
	audio := []byte("wav-bytes")
	text, err := p.Transcribe(context.Background(), audio, "record.wav", "audio/wav")
	if err != nil || text != "hello world" {
		t.Fatalf("text=%q err=%v", text, err)
	}
	if gotPath != "/asr-json" || gotAuth != "" {
		t.Fatalf("path=%q auth=%q (empty key must not send auth)", gotPath, gotAuth)
	}
	if gotModel != "json-asr" || gotAudio != base64.StdEncoding.EncodeToString(audio) || gotFilename != "record.wav" {
		t.Fatalf("body model=%q filename=%q audio=%q", gotModel, gotFilename, gotAudio)
	}
}

func TestTranscribeCustomUpstreamErrorPreservesStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"message":"bad key"}`)
	}))
	defer srv.Close()
	p, err := NewOpenAICompatible(Config{
		BaseURL: srv.URL, APIKey: "k", Model: "m",
		Options: &customhttp.Config{Path: "/recognize"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.Transcribe(context.Background(), []byte("x"), "a.wav", "audio/wav")
	if err == nil || !strings.Contains(err.Error(), "upstream status 401") {
		t.Fatalf("err = %v", err)
	}
}
