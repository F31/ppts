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
	"encoding/json"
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
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/F31/ppts/internal/integrations/customhttp"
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

// Provider 调用语音识别接口做语音转写。
type Provider struct {
	baseURL string
	apiKey  string
	model   string
	client  *http.Client
	options *customhttp.Config
}

// NewOpenAICompatible 构造语音识别供应商。
// 未配置 Options 时按 OpenAI 兼容协议要求 BaseURL 与 APIKey 必填；
// 配置 Options 时按自定义 HTTP 模板执行，APIKey 可为空。
func NewOpenAICompatible(cfg Config) (*Provider, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		return nil, errors.New("asr: base url is required")
	}
	var opts *customhttp.Config
	if cfg.Options != nil {
		merged := cfg.Options.WithDefaults(customhttp.DefaultASR())
		opts = &merged
	}
	key := strings.TrimSpace(cfg.APIKey)
	if key == "" && opts == nil {
		return nil, errors.New("asr: api key is required")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = DefaultModel
	}
	client := cfg.Client
	if client == nil {
		timeout := cfg.Timeout
		if timeout <= 0 && opts != nil && opts.TimeoutSeconds > 0 {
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
	filename, contentType = normalizeUploadMeta(filename, contentType)
	if p.options != nil {
		return p.transcribeCustom(ctx, audio, filename, contentType)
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
		fields, err := renderFormFields(opts.RequestTemplate, vars)
		if err != nil {
			return "", fmt.Errorf("asr: %w", err)
		}
		for _, field := range fields {
			if err := mw.WriteField(field.key, field.value); err != nil {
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
	resp, err := p.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("asr: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxCustomResponseBytes))
	if err != nil {
		return "", fmt.Errorf("asr: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("asr: upstream status %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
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

type formField struct {
	key   string
	value string
}

// renderFormFields 把请求模板渲染为有序的 multipart 表单字段。
func renderFormFields(template string, vars map[string]any) ([]formField, error) {
	raw, err := customhttp.Render(template, vars)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("custom_http form template decode: %w", err)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]formField, 0, len(keys))
	for _, k := range keys {
		switch v := obj[k].(type) {
		case nil:
			continue
		case string:
			out = append(out, formField{key: k, value: v})
		case json.Number:
			out = append(out, formField{key: k, value: v.String()})
		case bool:
			out = append(out, formField{key: k, value: strconv.FormatBool(v)})
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			out = append(out, formField{key: k, value: string(b)})
		}
	}
	return out, nil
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
