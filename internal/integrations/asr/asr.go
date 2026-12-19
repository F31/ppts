// Package asr 提供语音识别客户端：
//   - OpenAI 兼容协议（POST /v1/audio/transcriptions）；
//   - 自定义 HTTP 协议（按 model_gateways.options 的请求模板与响应字段提取调用任意接口）。
//
// 用于声音克隆向导把样本音频自动转写为参考文本（CosyVoice zero-shot 的 prompt_text）。
package asr

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/F31/ppts/internal/integrations/customhttp"
	"github.com/F31/ppts/internal/observability"
)

// DefaultModel 是 SiliconFlow 上的语音识别模型（托管调用，无需本地部署模型）。
const DefaultModel = "FunAudioLLM/SenseVoiceSmall"

// maxCustomResponseBytes 限制自定义 HTTP 识别响应体体积（转写结果远小于此）。
const maxCustomResponseBytes = 4 << 20

// Config 是语音识别供应商配置。
// Options 非空表示使用自定义 HTTP 协议（protocol=custom_http），
// 此时 APIKey 可为空（允许免鉴权的本机/内网识别服务）。
type Config struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
	Client  *http.Client
	Options *customhttp.Config
}

// UpstreamStatusError 记录上游非 2xx 响应。
// 保留状态码供 API 层区分鉴权失败（401/403）等可操作故障，不必解析错误文本。
type UpstreamStatusError struct {
	StatusCode int
	Body       string
}

func (e *UpstreamStatusError) Error() string {
	return fmt.Sprintf("asr: upstream status %d: %s", e.StatusCode, e.Body)
}

// IsAuthError 判断错误是否来自上游鉴权失败（401/403），对应
// 「ASR 网关 API Key 无效/过期」这类需要到 设置 → 模型服务 修正的配置问题。
func IsAuthError(err error) bool {
	var up *UpstreamStatusError
	return errors.As(err, &up) &&
		(up.StatusCode == http.StatusUnauthorized || up.StatusCode == http.StatusForbidden)
}

// Provider 调用语音识别接口做语音转写。
type Provider struct {
	baseURL string
	apiKey  string
	model   string
	client  *http.Client
	options *customhttp.Config
}

// NewOpenAICompatible 构造语音识别供应商。
// 协议统一为 custom_http：未配置 Options 时使用 OpenAI 兼容默认转写模板（要求 APIKey 必填）；
// 显式配置 Options 时按自定义模板执行，APIKey 可为空（允许免鉴权的本机/内网服务）。
func NewOpenAICompatible(cfg Config) (*Provider, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, errors.New("asr: base url is required")
	}
	explicit := cfg.Options != nil
	merged := customhttp.DefaultASR()
	if cfg.Options != nil {
		merged = cfg.Options.WithDefaults(merged)
	}
	opts := &merged
	key := strings.TrimSpace(cfg.APIKey)
	if key == "" && !explicit {
		return nil, errors.New("asr: api key is required")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultModel
	}
	client := cfg.Client
	if client == nil {
		timeout := cfg.Timeout
		if timeout <= 0 && opts.TimeoutSeconds > 0 {
			timeout = time.Duration(opts.TimeoutSeconds) * time.Second
		}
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
	return &Provider{baseURL: base, apiKey: key, model: model, client: client, options: opts}, nil
}

// Transcribe 上传音频并返回识别文本。filename/contentType 用于让上游判断容器格式。
func (p *Provider) Transcribe(ctx context.Context, audio []byte, filename, contentType string) (string, error) {
	if len(audio) == 0 {
		return "", errors.New("asr: empty audio")
	}
	filename, contentType = normalizeUploadMeta(filename, contentType)
	return p.transcribeCustom(ctx, audio, filename, contentType)
}

// transcribeCustom 按配置的自定义 HTTP 协议发起识别请求并提取文本。
func (p *Provider) transcribeCustom(ctx context.Context, audio []byte, filename, contentType string) (string, error) {
	opts := p.options
	endpoint, err := customhttp.ResolveURL(p.baseURL, opts.Path)
	if err != nil {
		return "", fmt.Errorf("asr: %w", err)
	}
	vars := map[string]any{
		"model":       p.model,
		"filename":    filename,
		"contentType": contentType,
		"audioSize":   len(audio),
		"audioBase64": base64.StdEncoding.EncodeToString(audio),
	}

	var body io.Reader
	var reqContentType string
	switch opts.RequestFormat {
	case customhttp.FormatMultipart:
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		fields, err := customhttp.RenderFields(opts.RequestTemplate, vars)
		if err != nil {
			return "", fmt.Errorf("asr: %w", err)
		}
		for _, field := range fields {
			if err := mw.WriteField(field.Key, field.Value); err != nil {
				return "", err
			}
		}
		fileField := strings.TrimSpace(opts.FileField)
		if fileField == "" {
			fileField = "file"
		}
		disposition := mime.FormatMediaType("form-data", map[string]string{
			"name":     fileField,
			"filename": filename,
		})
		if disposition == "" {
			disposition = fmt.Sprintf(`form-data; name="%s"; filename="%s"`,
				strings.ReplaceAll(fileField, `"`, ""), strings.ReplaceAll(filename, `"`, ""))
		}
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", disposition)
		header.Set("Content-Type", contentType)
		part, err := mw.CreatePart(header)
		if err != nil {
			return "", fmt.Errorf("asr: build multipart: %w", err)
		}
		if _, err := part.Write(audio); err != nil {
			return "", fmt.Errorf("asr: build multipart: %w", err)
		}
		if err := mw.Close(); err != nil {
			return "", fmt.Errorf("asr: build multipart: %w", err)
		}
		body = &buf
		reqContentType = mw.FormDataContentType()
	case customhttp.FormatJSON:
		raw, err := customhttp.Render(opts.RequestTemplate, vars)
		if err != nil {
			return "", fmt.Errorf("asr: %w", err)
		}
		body = bytes.NewReader(raw)
		reqContentType = "application/json"
	default:
		return "", fmt.Errorf("asr: unsupported custom_http requestFormat %q", opts.RequestFormat)
	}

	req, err := http.NewRequestWithContext(ctx, opts.Method, endpoint, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", reqContentType)
	req.Header.Set("Accept", "application/json")
	customhttp.ApplyHeaders(req, *opts, p.apiKey)
	started := time.Now()
	resp, err := p.client.Do(req)
	if err != nil {
		observability.CustomHTTPUpstream("asr", 0, time.Since(started))
		return "", fmt.Errorf("asr: %w", err)
	}
	defer resp.Body.Close()
	observability.CustomHTTPUpstream("asr", resp.StatusCode, time.Since(started))
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxCustomResponseBytes))
	if err != nil {
		return "", fmt.Errorf("asr: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &UpstreamStatusError{StatusCode: resp.StatusCode, Body: strings.TrimSpace(string(respBody))}
	}
	text, err := customhttp.StringAt(respBody, opts.ResponsePath)
	if err != nil {
		return "", fmt.Errorf("asr: %w", err)
	}
	text = cleanTranscript(text)
	if text == "" {
		return "", errors.New("asr: empty transcript")
	}
	return text, nil
}

func normalizeUploadMeta(filename, contentType string) (string, string) {
	filename = filepath.Base(strings.TrimSpace(filename))
	if filename == "" || filename == "." {
		filename = "sample.webm"
	}
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	return filename, contentType
}

// specialToken 匹配 SenseVoice 等模型在文本里附带的能力/语种标记，如 <|zh|><|NEUTRAL|>。
var specialToken = regexp.MustCompile(`<\|[^|]*\|>`)

func cleanTranscript(text string) string {
	text = specialToken.ReplaceAllString(text, "")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.TrimSpace(text)
}
