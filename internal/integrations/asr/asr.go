// Package asr 提供 OpenAI 兼容的语音识别客户端（POST /v1/audio/transcriptions），
// 用于声音克隆向导把样本音频自动转写为参考文本（CosyVoice zero-shot 的 prompt_text）。
package asr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// DefaultModel 是 SiliconFlow 上的语音识别模型（托管调用，无需本地部署模型）。
const DefaultModel = "FunAudioLLM/SenseVoiceSmall"

// Config 是 OpenAI 兼容语音识别供应商配置。
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
	Client  *http.Client
}

// Provider 调用 /v1/audio/transcriptions 做语音转写。
type Provider struct {
	baseURL string
	apiKey  string
	model   string
	client  *http.Client
}

// NewOpenAICompatible 构造语音识别供应商；BaseURL 与 APIKey 必填。
func NewOpenAICompatible(cfg Config) (*Provider, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, errors.New("asr: base url is required")
	}
	key := strings.TrimSpace(cfg.APIKey)
	if key == "" {
		return nil, errors.New("asr: api key is required")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultModel
	}
	client := cfg.Client
	if client == nil {
		timeout := cfg.Timeout
		if timeout <= 0 {
			timeout = 45 * time.Second
		}
		// 每次识别用独立连接，不复用空闲长连接：上游偶发断连或网络切换时，
		// 复用陈旧连接会让整次请求卡到超时，影响参考文本自动填写。
		client = &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				Proxy: http.ProxyFromEnvironment,
				DialContext: (&net.Dialer{
					Timeout:   10 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				TLSHandshakeTimeout: 8 * time.Second,
				DisableKeepAlives:   true,
			},
		}
	}
	return &Provider{baseURL: base, apiKey: key, model: model, client: client}, nil
}

// endpoint 拼 audio/transcriptions；base 末尾已带 /v1 时不再重复拼接。
func (p *Provider) endpoint() string {
	if strings.HasSuffix(p.baseURL, "/v1") {
		return p.baseURL + "/audio/transcriptions"
	}
	return p.baseURL + "/v1/audio/transcriptions"
}

// Transcribe 上传音频并返回识别文本。filename/contentType 用于让上游判断容器格式。
func (p *Provider) Transcribe(ctx context.Context, audio []byte, filename, contentType string) (string, error) {
	if len(audio) == 0 {
		return "", errors.New("asr: empty audio")
	}
	filename = filepath.Base(strings.TrimSpace(filename))
	if filename == "" || filename == "." {
		filename = "sample.webm"
	}
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	// mime.FormatMediaType 会正确转义 filename 里的引号与反斜杠。
	disposition := mime.FormatMediaType("form-data", map[string]string{
		"name":     "file",
		"filename": filename,
	})
	if disposition == "" {
		disposition = `form-data; name="file"; filename="sample.webm"`
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("model", p.model); err != nil {
		return "", err
	}
	header := make(map[string][]string)
	header["Content-Disposition"] = []string{disposition}
	header["Content-Type"] = []string{contentType}
	part, err := mw.CreatePart(header)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(audio); err != nil {
		return "", err
	}
	if err := mw.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint(), &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("asr: upstream status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", fmt.Errorf("asr: decode response: %w", err)
	}
	text := cleanTranscript(out.Text)
	if text == "" {
		return "", errors.New("asr: empty transcript")
	}
	return text, nil
}

// specialToken 匹配 SenseVoice 等模型在文本里附带的能力/语种标记，如 <|zh|><|NEUTRAL|>。
var specialToken = regexp.MustCompile(`<\|[^|]*\|>`)

func cleanTranscript(text string) string {
	text = specialToken.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.TrimSpace(text)
}
