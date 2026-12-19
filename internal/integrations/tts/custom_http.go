package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/F31/ppts/internal/integrations/customhttp"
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
// 声明能力仅为基础合成（不声称克隆），请求与响应映射由 Options 决定：
//   - 请求体模板支持 model / text / voice / language / sampleRate / speed 占位符；
//   - 响应支持二进制 WAV、JSON Base64 音频或 JSON 音频 URL；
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
	body, err := customhttp.Render(p.opts.RequestTemplate, map[string]any{
		"model":      p.model,
		"text":       text,
		"voice":      voice,
		"language":   language,
		"sampleRate": sampleRate,
		"speed":      float64(rate) / 100.0,
	})
	if err != nil {
		return SynthesisResult{}, fmt.Errorf("tts: custom_http render request: %w", err)
	}
	endpoint, err := customhttp.ResolveURL(p.baseURL, p.opts.Path)
	if err != nil {
		return SynthesisResult{}, fmt.Errorf("tts: custom_http %w", err)
	}
	httpReq, err := http.NewRequestWithContext(ctx, p.opts.Method, endpoint, bytes.NewReader(body))
	if err != nil {
		return SynthesisResult{}, fmt.Errorf("tts: custom_http build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "audio/wav, application/json")
	customhttp.ApplyHeaders(httpReq, p.opts, p.apiKey)

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return SynthesisResult{}, &RetryableError{Err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return SynthesisResult{}, customHTTPError(resp.StatusCode, msg)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCustomAudioBytes+1))
	if err != nil {
		return SynthesisResult{}, &RetryableError{Err: err}
	}
	if len(raw) > maxCustomAudioBytes {
		return SynthesisResult{}, errors.New("tts: custom_http response exceeds 64 MiB")
	}
	audio, err := p.resolveAudio(ctx, raw)
	if err != nil {
		return SynthesisResult{}, err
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
