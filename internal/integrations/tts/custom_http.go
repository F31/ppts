package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"sync"
	"time"

	"github.com/F31/ppts/internal/integrations/customhttp"
	"github.com/F31/ppts/internal/observability"
)

// maxCustomAudioBytes 限制自定义 HTTP 响应体 / 音频下载体积，避免异常大响应拖垮进程。
const maxCustomAudioBytes = 64 << 20

// CustomHTTPConfig 是自定义 HTTP 协议 TTS 的构建配置。
type CustomHTTPConfig struct {
	BaseURL    string
	APIKey     string
	Model      string
	Voice      string
	SampleRate int
	// Options 为 model_gateways.options 解析结果；为空时使用 customhttp.DefaultTTS()。
	Options    *customhttp.Config
	HTTPClient *http.Client
}

// CustomHTTPProvider 用可配置的 HTTP 模板调用任意 TTS 接口，返回 PCM16 WAV 音频。
//
// 基础能力为合成；配置了 ClonePath 时声明支持远端音色克隆上传。
// 请求与响应映射由 Options 决定：
//   - 请求体模板支持 model / text / voice / language / sampleRate / speed 占位符；
//   - 响应支持二进制 WAV、JSON Base64 音频或 JSON 音频 URL；
//   - 本机回环地址自动按 100 字分块合成，避免慢速本地模型单请求超时；
//   - 克隆上传按 CloneRequestTemplate 渲染表单字段并上传参考音频，按 CloneResponsePath 提取音色 ID；
//   - 响应统一规范化为标准 PCM16 WAV 并估算对齐，满足上层时间轴与校验约束。
type CustomHTTPProvider struct {
	baseURL    string
	apiKey     string
	model      string
	voice      string
	sampleRate int
	opts       customhttp.Config
	client     *http.Client
}

// NewCustomHTTPProvider 创建自定义 HTTP TTS 供应商并填充默认请求/响应映射。
func NewCustomHTTPProvider(cfg CustomHTTPConfig) *CustomHTTPProvider {
	opts := customhttp.DefaultTTS()
	if cfg.Options != nil {
		opts = cfg.Options.WithDefaults(opts)
	}
	opts = opts.WithCloneDefaults()
	client := cfg.HTTPClient
	if client == nil {
		timeout := 60 * time.Second
		if opts.TimeoutSeconds > 0 {
			timeout = time.Duration(opts.TimeoutSeconds) * time.Second
		}
		client = &http.Client{Timeout: timeout}
	}
	return &CustomHTTPProvider{
		baseURL:    strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		apiKey:     strings.TrimSpace(cfg.APIKey),
		model:      strings.TrimSpace(cfg.Model),
		voice:      strings.TrimSpace(cfg.Voice),
		sampleRate: cfg.SampleRate,
		opts:       opts,
		client:     client,
	}
}

func (p *CustomHTTPProvider) Capabilities(_ context.Context, voiceID string) (VoiceCapabilities, error) {
	if strings.TrimSpace(voiceID) == "" {
		voiceID = p.voice
	}
	return VoiceCapabilities{
		VoiceID:        voiceID,
		Languages:      []string{"zh-CN", "en-US"},
		MaxInputChars:  5000,
		SupportsPauses: false,
		Streaming:      false,
		Region:         "custom",
		ModelID:        p.model,
	}, nil
}

func (p *CustomHTTPProvider) Synthesize(ctx context.Context, req SynthesisRequest) (SynthesisResult, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return SynthesisResult{}, errors.New("tts: custom_http empty text")
	}
	voice := strings.TrimSpace(req.VoiceID)
	if voice == "" {
		voice = p.voice
	}
	rate := req.SpeechControl.RatePercent
	if rate <= 0 {
		rate = 100
	}
	sampleRate := req.SampleRate
	if sampleRate <= 0 {
		sampleRate = p.sampleRate
	}
	language := strings.TrimSpace(req.Language)
	if language == "" {
		language = "zh-CN"
	}
	chunks := []string{text}
	// 本机回环语音模型（如 Qwen3-TTS）推理慢且单请求有上限：自动分块后拼接，
	// 避免长文本撑爆单次 HTTP 超时并把本地推理服务拖垮。远程接口保持单次请求。
	if IsLoopbackBaseURL(p.baseURL) && (p.opts.ResponseType == "" || p.opts.ResponseType == customhttp.ResponseBinary) {
		chunks = splitTTSChunks(text, localTTSChunkRunes)
	}
	observability.CustomHTTPChunks(len(chunks))
	parts := make([][]byte, len(chunks))
	if len(chunks) == 1 {
		part, err := p.synthesizeOnce(ctx, chunks[0], voice, language, sampleRate, rate)
		if err != nil {
			return SynthesisResult{}, err
		}
		parts[0] = part
	} else if err := p.synthesizeChunks(ctx, chunks, parts, voice, language, sampleRate, rate); err != nil {
		return SynthesisResult{}, err
	}
	var audio []byte
	var err error
	if len(parts) == 1 {
		audio = parts[0]
	} else {
		audio, err = concatWAV16(parts)
		if err != nil {
			return SynthesisResult{}, fmt.Errorf("tts: custom_http concat chunks: %w", err)
		}
	}
	if len(audio) == 0 {
		return SynthesisResult{}, errors.New("tts: custom_http returned empty audio")
	}
	durationMS, err := wavDurationMSFromRIFF(audio)
	if err != nil {
		return SynthesisResult{}, fmt.Errorf("tts: custom_http response is not valid PCM16 WAV (check response_format / request template): %w", err)
	}
	audio, err = normalizeWAV16(audio)
	if err != nil {
		return SynthesisResult{}, fmt.Errorf("tts: custom_http normalize wav: %w", err)
	}
	alignment := buildEstimatedVADAlignment(req.Text, audio, durationMS)
	return SynthesisResult{
		Audio:           audio,
		Format:          "audio/wav",
		RealDurationMS:  durationMS,
		Alignment:       &alignment,
		BillingUnit:     "char",
		BillingQuantity: int64(len([]rune(req.Text))),
	}, nil
}

// localTTSChunkConcurrency 限制本机回环分块的并发度：本地推理算力有限，
// 2 路并发即可明显压低长文本总延迟，又不会把单机服务一次性打满。
// 远程网关不分块、始终单次请求，不受此常量影响。
const localTTSChunkConcurrency = 2

// synthesizeChunks 受限并发合成各分块，结果按原始顺序写入 parts（保序拼接）。
// 首个错误会取消其余在途请求并原样返回；不会把取消错误误报为根因。
func (p *CustomHTTPProvider) synthesizeChunks(ctx context.Context, chunks []string, parts [][]byte, voice, language string, sampleRate, rate int) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan int, len(chunks))
	for i := range chunks {
		jobs <- i
	}
	close(jobs)
	workers := localTTSChunkConcurrency
	if workers > len(chunks) {
		workers = len(chunks)
	}
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		firstErr error
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				if runCtx.Err() != nil {
					return
				}
				part, err := p.synthesizeOnce(runCtx, chunks[i], voice, language, sampleRate, rate)
				if err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
						cancel()
					}
					mu.Unlock()
					return
				}
				parts[i] = part
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return ctx.Err()
}

// synthesizeOnce 按模板发一次合成请求并解析出 WAV 音频字节。
func (p *CustomHTTPProvider) synthesizeOnce(ctx context.Context, text, voice, language string, sampleRate, rate int) ([]byte, error) {
	body, err := customhttp.Render(p.opts.RequestTemplate, map[string]any{
		"model":      p.model,
		"text":       text,
		"voice":      voice,
		"language":   language,
		"sampleRate": sampleRate,
		"speed":      float64(rate) / 100.0,
	})
	if err != nil {
		return nil, fmt.Errorf("tts: custom_http render request: %w", err)
	}
	endpoint, err := customhttp.ResolveURL(p.baseURL, p.opts.Path)
	if err != nil {
		return nil, fmt.Errorf("tts: custom_http %w", err)
	}
	method := p.opts.Method
	if strings.TrimSpace(method) == "" {
		method = http.MethodPost
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("tts: custom_http build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "audio/wav, application/json")
	customhttp.ApplyHeaders(httpReq, p.opts, p.apiKey)

	started := time.Now()
	resp, err := p.client.Do(httpReq)
	if err != nil {
		observability.CustomHTTPUpstream("tts", 0, time.Since(started))
		return nil, &RetryableError{Err: err}
	}
	defer resp.Body.Close()
	observability.CustomHTTPUpstream("tts", resp.StatusCode, time.Since(started))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return nil, customHTTPError(resp.StatusCode, msg)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCustomAudioBytes+1))
	if err != nil {
		return nil, &RetryableError{Err: err}
	}
	if len(raw) > maxCustomAudioBytes {
		return nil, errors.New("tts: custom_http response exceeds 64 MiB")
	}
	audio, err := p.resolveAudio(ctx, raw)
	if err != nil {
		return nil, err
	}
	if len(audio) == 0 {
		return nil, errors.New("tts: custom_http returned empty audio")
	}
	return audio, nil
}

// SupportsVoiceClone 报告当前配置是否支持远端音色克隆上传（配置了 ClonePath）。
func (p *CustomHTTPProvider) SupportsVoiceClone() bool {
	return strings.TrimSpace(p.opts.ClonePath) != ""
}

// CloneVoice 按配置上传参考音频注册远端克隆音色，返回后续合成可用的音色 ID。
func (p *CustomHTTPProvider) CloneVoice(ctx context.Context, req VoiceCloneRequest) (string, error) {
	if !p.SupportsVoiceClone() {
		return "", errors.New("tts: custom_http gateway does not support voice cloning")
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return "", errors.New("tts: clone voice reference text is required")
	}
	if len(req.Audio) == 0 {
		return "", errors.New("tts: clone voice sample audio is required")
	}
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = p.model
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "ppts-voice"
	}
	filename := strings.TrimSpace(req.Filename)
	if filename == "" {
		filename = "sample.wav"
	}
	filename = sanitizeFilename(filename)
	contentType := strings.TrimSpace(req.ContentType)
	if contentType == "" {
		contentType = "audio/wav"
	}
	endpoint, err := customhttp.ResolveURL(p.baseURL, p.opts.ClonePath)
	if err != nil {
		return "", fmt.Errorf("tts: custom_http clone %w", err)
	}
	fields, err := customhttp.RenderFields(p.opts.CloneRequestTemplate, map[string]any{
		"model":    model,
		"name":     name,
		"text":     text,
		"filename": filename,
	})
	if err != nil {
		return "", fmt.Errorf("tts: custom_http render clone request: %w", err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, field := range fields {
		if err := mw.WriteField(field.Key, field.Value); err != nil {
			return "", fmt.Errorf("tts: custom_http clone form: %w", err)
		}
	}
	fileField := strings.TrimSpace(p.opts.CloneFileField)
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
		return "", fmt.Errorf("tts: custom_http clone upload: %w", err)
	}
	if _, err := part.Write(req.Audio); err != nil {
		return "", fmt.Errorf("tts: custom_http clone upload: %w", err)
	}
	if err := mw.Close(); err != nil {
		return "", fmt.Errorf("tts: custom_http clone upload: %w", err)
	}
	method := strings.TrimSpace(p.opts.CloneMethod)
	if method == "" {
		method = http.MethodPost
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, endpoint, &buf)
	if err != nil {
		return "", fmt.Errorf("tts: custom_http clone request: %w", err)
	}
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	httpReq.Header.Set("Accept", "application/json")
	customhttp.ApplyHeaders(httpReq, p.opts, p.apiKey)
	started := time.Now()
	resp, err := p.client.Do(httpReq)
	if err != nil {
		observability.CustomHTTPUpstream("clone", 0, time.Since(started))
		return "", &RetryableError{Err: err}
	}
	defer resp.Body.Close()
	observability.CustomHTTPUpstream("clone", resp.StatusCode, time.Since(started))
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", &RetryableError{Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", customHTTPCloneError(resp.StatusCode, respBody)
	}
	voiceID, err := extractCloneVoiceID(respBody, p.opts.CloneResponsePath)
	if err != nil {
		return "", err
	}
	return voiceID, nil
}

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, `"`, "")
	name = strings.ReplaceAll(name, "\\", "")
	name = strings.ReplaceAll(name, "/", "_")
	if idx := strings.LastIndexAny(name, ":/\\"); idx >= 0 && idx < len(name)-1 {
		name = name[idx+1:]
	}
	if name == "" || name == "." {
		return "sample.wav"
	}
	return name
}

// extractCloneVoiceID 从克隆响应中提取音色 ID；未显式配置路径时按常见字段依次尝试。
func extractCloneVoiceID(body []byte, path string) (string, error) {
	if p := strings.TrimSpace(path); p != "" {
		id, err := customhttp.StringAt(body, p)
		if err != nil {
			return "", fmt.Errorf("tts: custom_http clone response: %w", err)
		}
		if strings.TrimSpace(id) == "" {
			return "", fmt.Errorf("tts: custom_http clone response field %q is empty", p)
		}
		return strings.TrimSpace(id), nil
	}
	for _, cand := range []string{"uri", "id", "data.uri", "data.id", "voice", "voice_id", "data.voice_id"} {
		v, err := customhttp.Lookup(body, cand)
		if err != nil {
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s), nil
		}
	}
	return "", fmt.Errorf("tts: custom_http clone response missing voice id: %s", truncateCustomRunes(strings.TrimSpace(string(body)), 200))
}

// customHTTPCloneError 包装克隆上传错误（保持 tts: 前缀）。
func customHTTPCloneError(status int, body []byte) error {
	err := customHTTPError(status, body)
	var retry *RetryableError
	if errors.As(err, &retry) {
		return &RetryableError{Err: fmt.Errorf("tts: custom_http clone failed: %w", retry.Err)}
	}
	return fmt.Errorf("tts: custom_http clone failed: %w", err)
}

// resolveAudio 按响应类型从 HTTP 响应体提取 WAV 音频字节。
func (p *CustomHTTPProvider) resolveAudio(ctx context.Context, raw []byte) ([]byte, error) {
	switch p.opts.ResponseType {
	case "", customhttp.ResponseBinary:
		return raw, nil
	case customhttp.ResponseJSONBase64:
		audio, err := customhttp.Base64At(raw, p.opts.ResponsePath)
		if err != nil {
			return nil, fmt.Errorf("tts: custom_http decode audio: %w", err)
		}
		return audio, nil
	case customhttp.ResponseJSONURL:
		target, err := customhttp.URLAt(raw, p.opts.ResponsePath)
		if err != nil {
			return nil, fmt.Errorf("tts: custom_http response url: %w", err)
		}
		endpoint, err := customhttp.ResolveReference(p.baseURL, target)
		if err != nil {
			return nil, fmt.Errorf("tts: custom_http audio url: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, fmt.Errorf("tts: custom_http audio request: %w", err)
		}
		resp, err := p.client.Do(req)
		if err != nil {
			return nil, &RetryableError{Err: err}
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			return nil, customHTTPError(resp.StatusCode, msg)
		}
		audio, err := io.ReadAll(io.LimitReader(resp.Body, maxCustomAudioBytes+1))
		if err != nil {
			return nil, &RetryableError{Err: err}
		}
		if len(audio) > maxCustomAudioBytes {
			return nil, errors.New("tts: custom_http audio response exceeds 64 MiB")
		}
		return audio, nil
	default:
		return nil, fmt.Errorf("tts: custom_http unsupported responseType %q", p.opts.ResponseType)
	}
}

// customHTTPError 把非 2xx 响应归为 HTTPError（429/5xx 可重试），并尽量提取上游错误文案。
func customHTTPError(status int, body []byte) error {
	msg := strings.TrimSpace(string(body))
	if len(msg) > 400 {
		msg = truncateCustomRunes(msg, 400)
	}
	var parsed struct {
		Message string `json:"message"`
		Error   struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		if parsed.Error.Message != "" {
			msg = parsed.Error.Message
		} else if parsed.Message != "" {
			msg = parsed.Message
		}
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	base := &HTTPError{Status: status, Message: fmt.Sprintf("tts: custom_http http %d: %s", status, msg)}
	if status == http.StatusTooManyRequests || status >= 500 {
		return &RetryableError{Err: base}
	}
	return base
}

func truncateCustomRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}
