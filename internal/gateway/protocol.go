package gateway

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/F31/ppts/internal/integrations/asr"
	"github.com/F31/ppts/internal/integrations/customhttp"
)

// 本文件是模型网关组件的协议注册表：把「协议标识」映射为能力声明与界面元数据。
//
// 目标：业务层只声明需要什么能力（合成 / 远端克隆 / 零样本参考 / 识别 / 对话），
// 界面只按目录渲染协议选项，新增厂商主要是在这里登记协议并实现对应的强类型适配器，
// 而不是在 api、worker、前端里到处增加 if provider == ... 分支。

// Capability 是网关协议声明的原子能力。前端能力标签、克隆/转写路由校验都以此为准。
type Capability string

const (
	CapabilitySpeech         Capability = "tts.synthesize"
	CapabilityCloneRemote    Capability = "voice_clone.remote"
	CapabilityCloneReference Capability = "voice_clone.reference"
	CapabilityLLM            Capability = "llm.generate"
	CapabilityVision         Capability = "llm.vision"
	CapabilityTranscribe     Capability = "asr.transcribe"
)

// ProtocolDefaults 是选择某协议作为模板时的预填值（仅在用户未自定义时替换）。
type ProtocolDefaults struct {
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	Voice   string `json:"voice"`
	// Options 是 custom_http 等协议的高级请求/响应映射默认值，界面选择协议时预填。
	Options *customhttp.Config `json:"options,omitempty"`
}

// ProtocolDescriptor 是协议目录项：界面据此渲染下拉、提示与默认值，路由据此判定能力。
type ProtocolDescriptor struct {
	ID           string           `json:"id"`
	Kind         Kind             `json:"kind"`
	LabelKey     string           `json:"labelKey"`
	HintKey      string           `json:"hintKey,omitempty"`
	Capabilities []Capability     `json:"capabilities"`
	Defaults     ProtocolDefaults `json:"defaults"`
}

// protocolCatalog 是内置协议目录。新增协议时在此追加一项并实现对应客户端即可。
var protocolCatalog = []ProtocolDescriptor{
	{
		ID: ProviderCosyVoice, Kind: KindTTS,
		LabelKey:     "gateway.providerCosyVoice",
		HintKey:      "gateway.providerCosyVoiceHint",
		Capabilities: []Capability{CapabilitySpeech, CapabilityCloneReference},
		Defaults:     ProtocolDefaults{BaseURL: "http://127.0.0.1:50000", Model: "Fun-CosyVoice3-0.5B"},
	},
	{
		ID: ProviderCustomHTTP, Kind: KindTTS,
		LabelKey:     "gateway.providerCustomHttp",
		HintKey:      "gateway.providerCustomHttpHint",
		Capabilities: []Capability{CapabilitySpeech},
		Defaults:     ProtocolDefaults{Options: optionsPtr(customhttp.DefaultTTS())},
	},
	{
		ID: ProviderOpenAICompatible, Kind: KindLLM,
		LabelKey:     "gateway.protocolLlmOpenAI",
		HintKey:      "gateway.protocolLlmOpenAIHint",
		Capabilities: []Capability{CapabilityLLM, CapabilityVision},
		Defaults:     ProtocolDefaults{Model: "Qwen/Qwen2.5-7B-Instruct"},
	},
	{
		ID: ProviderCustomHTTP, Kind: KindASR,
		LabelKey:     "gateway.protocolAsrCustomHttp",
		HintKey:      "gateway.protocolAsrCustomHttpHint",
		Capabilities: []Capability{CapabilityTranscribe},
		Defaults:     ProtocolDefaults{Options: optionsPtr(customhttp.DefaultASR())},
	},
}

func optionsPtr(c customhttp.Config) *customhttp.Config {
	cp := cloneOptions(&c)
	return cp
}

func cloneOptions(c *customhttp.Config) *customhttp.Config {
	if c == nil {
		return nil
	}
	cp := *c
	if len(c.Headers) > 0 {
		cp.Headers = make(map[string]string, len(c.Headers))
		for k, v := range c.Headers {
			cp.Headers[k] = v
		}
	} else {
		cp.Headers = nil
	}
	return &cp
}

// AllKinds 返回模型网关支持的网关类别（界面类型下拉/列表过滤共用）。
func AllKinds() []Kind { return []Kind{KindTTS, KindLLM, KindASR} }

// LookupKind 校验网关类别是否受支持。
func LookupKind(kind Kind) (Kind, bool) {
	for _, k := range AllKinds() {
		if k == kind {
			return k, true
		}
	}
	return "", false
}

// ProtocolCatalog 返回内置协议目录副本（防止调用方修改注册表）。
func ProtocolCatalog() []ProtocolDescriptor {
	out := make([]ProtocolDescriptor, len(protocolCatalog))
	for i, p := range protocolCatalog {
		p.Capabilities = append([]Capability(nil), p.Capabilities...)
		if p.Defaults.Options != nil {
			p.Defaults.Options = cloneOptions(p.Defaults.Options)
		}
		out[i] = p
	}
	return out
}

// ProtocolsForKind 返回某类网关的协议目录项。
func ProtocolsForKind(kind Kind) []ProtocolDescriptor {
	var out []ProtocolDescriptor
	for _, p := range protocolCatalog {
		if p.Kind != kind {
			continue
		}
		p.Capabilities = append([]Capability(nil), p.Capabilities...)
		if p.Defaults.Options != nil {
			p.Defaults.Options = cloneOptions(p.Defaults.Options)
		}
		out = append(out, p)
	}
	return out
}

// ValidateProtocolInput 校验管理面提交的协议标识（兼容历史别名，落库前归一）。
func ValidateProtocolInput(kind Kind, provider string) error {
	p := strings.ToLower(strings.TrimSpace(provider))
	switch kind {
	case KindTTS:
		switch p {
		case "", ProviderCustomHTTP, ProviderCosyVoice, "siliconflow", ProviderOpenAICompatible:
			return nil
		}
	case KindASR:
		switch p {
		case "", ProviderCustomHTTP, "siliconflow", ProviderOpenAICompatible:
			return nil
		}
	case KindLLM:
		switch p {
		case "", ProviderOpenAICompatible, "siliconflow":
			return nil
		}
	}
	return fmt.Errorf("不支持的协议 %q（%s）", provider, kind)
}

// EffectiveProtocol 把库里的 provider 归一为实际协议标识：
//   - TTS：cosyvoice 保留内置零样本协议；其余（含历史 siliconflow / openai_compatible）统一为 custom_http；
//   - ASR：统一为 custom_http（历史硅基流动/OpenAI 兼容行迁移为默认转写模板）；
//   - LLM：OpenAI 兼容网关统一按 openai_compatible 处理。
func EffectiveProtocol(kind Kind, provider, baseURL string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	switch kind {
	case KindTTS:
		if p == ProviderCosyVoice {
			return ProviderCosyVoice
		}
		return ProviderCustomHTTP
	case KindASR:
		return ProviderCustomHTTP
	case KindLLM:
		return ProviderOpenAICompatible
	default:
		if p == "" {
			return ProviderOpenAICompatible
		}
		return p
	}
}

// NormalizeProviderForKind 是管理面写入时的协议归一（落库值）。
//
// 兼容层：历史协议标识（TTS/ASR 的 siliconflow、openai_compatible）仍可被接受并归一为
// custom_http，供旧客户端/迁移前导入使用；新代码与界面只应提交 ProviderCustomHTTP /
// ProviderCosyVoice / ProviderOpenAICompatible。运行期不再按域名推断协议。
func NormalizeProviderForKind(kind Kind, provider, baseURL string) string {
	return EffectiveProtocol(kind, provider, baseURL)
}

// LookupProtocol 查找指定类别下的协议描述符。
func LookupProtocol(kind Kind, protocol string) (ProtocolDescriptor, bool) {
	protocol = strings.ToLower(strings.TrimSpace(protocol))
	for _, p := range protocolCatalog {
		if p.Kind == kind && p.ID == protocol {
			return p, true
		}
	}
	return ProtocolDescriptor{}, false
}

// CapabilitiesFor 返回网关实际具备的能力清单（忽略 options，供不携带配置的调用方使用）。
func CapabilitiesFor(kind Kind, provider, baseURL string) []Capability {
	return CapabilitiesForConfig(kind, provider, baseURL, nil)
}

// CapabilitiesForConfig 返回网关在给定 options 下实际具备的能力清单。
// TTS custom_http 配置了 ClonePath 时额外声明远端音色克隆能力。
func CapabilitiesForConfig(kind Kind, provider, baseURL string, options *customhttp.Config) []Capability {
	protocol := EffectiveProtocol(kind, provider, baseURL)
	var caps []Capability
	if desc, ok := LookupProtocol(kind, protocol); ok {
		caps = append([]Capability(nil), desc.Capabilities...)
	} else if desc, ok := LookupProtocol(kind, ProviderOpenAICompatible); ok {
		caps = append([]Capability(nil), desc.Capabilities...)
	}
	if kind == KindTTS && protocol == ProviderCustomHTTP && options != nil && strings.TrimSpace(options.ClonePath) != "" {
		if !HasCapability(caps, CapabilityCloneRemote) {
			caps = append(caps, CapabilityCloneRemote)
		}
	}
	return caps
}

// HasCapability 判断能力清单是否包含指定能力。
func HasCapability(caps []Capability, want Capability) bool {
	for _, c := range caps {
		if c == want {
			return true
		}
	}
	return false
}

// CloneModeFor 返回 TTS 网关的声音克隆方式（忽略 options）。
func CloneModeFor(kind Kind, provider, baseURL string) string {
	return CloneModeForConfig(kind, provider, baseURL, nil)
}

// CloneModeForConfig 返回 TTS 网关的声音克隆方式：remote（远端注册音色）/ zero_shot（本地零样本参考）；
// 不支持克隆返回空串。TTS custom_http 需配置 ClonePath 才具备远端克隆能力。
func CloneModeForConfig(kind Kind, provider, baseURL string, options *customhttp.Config) string {
	if kind != KindTTS {
		return ""
	}
	caps := CapabilitiesForConfig(kind, provider, baseURL, options)
	switch {
	case HasCapability(caps, CapabilityCloneRemote):
		return "remote"
	case HasCapability(caps, CapabilityCloneReference):
		return "zero_shot"
	default:
		return ""
	}
}

// PrepareProtocolOptions 校验并规整协议级选项（model_gateways.options）：
//   - 非 custom_http 协议不接受非空 options，避免配置保存了却被静默忽略；
//   - custom_http 按网关类别补齐默认值，并校验占位符、响应类型与字段路径。
func PrepareProtocolOptions(kind Kind, provider, baseURL string, opts *customhttp.Config) (*customhttp.Config, error) {
	protocol := NormalizeProviderForKind(kind, provider, baseURL)
	if _, ok := LookupProtocol(kind, protocol); !ok {
		return nil, fmt.Errorf("不支持的协议 %q（%s）", provider, kind)
	}
	if protocol != ProviderCustomHTTP {
		if opts != nil && !opts.IsZero() {
			return nil, errors.New("options 仅支持 custom_http 协议")
		}
		return nil, nil
	}
	merged := customhttp.Config{}
	if opts != nil {
		merged = *opts
		if len(opts.Headers) > 0 {
			merged.Headers = make(map[string]string, len(opts.Headers))
			for k, v := range opts.Headers {
				merged.Headers[k] = v
			}
		}
	}
	if err := merged.Validate(); err != nil {
		return nil, err
	}
	switch kind {
	case KindTTS:
		merged = merged.WithDefaults(customhttp.DefaultTTS())
		if merged.RequestFormat != customhttp.FormatJSON {
			return nil, errors.New("TTS 自定义协议仅支持 json 请求格式")
		}
		switch merged.ResponseType {
		case customhttp.ResponseBinary:
		case customhttp.ResponseJSONBase64, customhttp.ResponseJSONURL:
			if strings.TrimSpace(merged.ResponsePath) == "" {
				return nil, errors.New("JSON 响应类型需要填写响应字段路径")
			}
		default:
			return nil, errors.New("TTS 自定义协议响应类型仅支持 binary / json_base64 / json_url")
		}
		if err := customhttp.ValidateTemplate(merged.RequestTemplate, "model", "text", "voice", "language", "sampleRate", "speed"); err != nil {
			return nil, err
		}
		if strings.TrimSpace(merged.ClonePath) != "" {
			merged = merged.WithCloneDefaults()
			if merged.CloneRequestTemplate != "" {
				if err := customhttp.ValidateTemplate(merged.CloneRequestTemplate, "model", "name", "text", "filename"); err != nil {
					return nil, fmt.Errorf("克隆请求模板: %w", err)
				}
			}
		}
	case KindASR:
		merged = merged.WithDefaults(customhttp.DefaultASR())
		if merged.RequestFormat != customhttp.FormatJSON && merged.RequestFormat != customhttp.FormatMultipart {
			return nil, errors.New("ASR 自定义协议请求格式仅支持 json 或 multipart")
		}
		if merged.ResponseType != customhttp.ResponseJSONText {
			return nil, errors.New("ASR 自定义协议仅支持 json_text 响应类型")
		}
		if strings.TrimSpace(merged.ResponsePath) == "" {
			return nil, errors.New("ASR 自定义协议需要填写响应字段路径")
		}
		if err := customhttp.ValidateTemplate(merged.RequestTemplate, "model", "filename", "contentType", "audioSize", "audioBase64"); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("custom_http 不支持网关类别 %q", kind)
	}
	// 鉴权默认值显式落库，便于界面回显与后续修改；运行时 AuthHeaderAndPrefix 仍兼容空值。
	if strings.TrimSpace(merged.AuthHeader) == "" && merged.AuthPrefix == "" {
		merged.AuthHeader = "Authorization"
		merged.AuthPrefix = "Bearer "
	}
	if err := merged.Validate(); err != nil {
		return nil, err
	}
	return &merged, nil
}

// NewASRProvider 从运行时配置构建语音识别客户端。
// 所有 ASR 网关统一使用 custom_http 适配器；未配置 options 时使用 OpenAI 兼容默认转写模板。
func NewASRProvider(cfg *Config) (*asr.Provider, error) {
	if cfg == nil {
		return nil, errors.New("gateway: nil config")
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		model = asr.DefaultModel
	}
	out := asr.Config{BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Model: model}
	if cfg.Options != nil {
		out.Options = cloneOptions(cfg.Options)
	} else {
		d := customhttp.DefaultASR()
		out.Options = &d
	}
	return asr.NewOpenAICompatible(out)
}

// probeASR 发送一段 0.25 秒静音 WAV 调用转写接口做最小真实探活。
// 只验证连通性/鉴权/模型可见性：上游若返回 2xx 但文本为空，asr 客户端会报 empty transcript，
// 这属于连通成功（静音样本本就没有文字），不能当成探活失败。
func probeASR(parent context.Context, cfg *Config) error {
	provider, err := NewASRProvider(cfg)
	if err != nil {
		return &probeError{ProbeCodeUpstream, fmt.Sprintf("gateway: asr config invalid: %v", err)}
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	_, err = provider.Transcribe(ctx, probeSilenceWAV(), "probe.wav", "audio/wav")
	if err == nil || strings.Contains(err.Error(), "asr: empty transcript") {
		return nil
	}
	return classifyASRProbeError(cfg, err)
}

var asrStatusRe = regexp.MustCompile(`upstream status (\d+)`)

func classifyASRProbeError(cfg *Config, err error) error {
	if isTransportError(err) {
		return &probeError{ProbeCodeUnreachable,
			fmt.Sprintf("gateway: asr endpoint %s is unreachable (connection refused or timed out): %v", cfg.BaseURL, err)}
	}
	msg := truncate(err.Error(), 240)
	status := 0
	if m := asrStatusRe.FindStringSubmatch(msg); len(m) == 2 {
		status, _ = strconv.Atoi(m[1])
	}
	lower := strings.ToLower(msg)
	quota := strings.Contains(lower, "quota") || strings.Contains(lower, "balance") ||
		strings.Contains(lower, "insufficient") || strings.Contains(lower, "credit")
	switch {
	case status == 402 || (quota && (status == 403 || status == 429)):
		return &probeError{ProbeCodeQuota, "gateway: asr upstream quota/balance exhausted: " + msg}
	case status == 401 || status == 403:
		return &probeError{ProbeCodeCredentials, "gateway: asr upstream rejected credentials: " + msg}
	case status == 429:
		return &probeError{ProbeCodeRateLimited, "gateway: asr upstream rate limited: " + msg}
	case status == 400 || status == 404:
		// 转写接口 400/404 常见于模型名不存在或路径不兼容，按「模型/配置未命中」提示去检查模型名。
		return &probeError{ProbeCodeModel, "gateway: asr upstream rejected model or path: " + msg}
	default:
		return &probeError{ProbeCodeUpstream, "gateway: asr probe failed: " + msg}
	}
}

// probeSilenceWAV 生成 16 kHz 单声道 16-bit PCM 静音 WAV（0.25 秒），用于转写探活。
func probeSilenceWAV() []byte {
	const sr = 16000
	const samples = sr / 4
	dataSize := uint32(samples * 2)
	out := make([]byte, 44+dataSize)
	copy(out[0:4], "RIFF")
	putU32LE(out[4:8], 36+dataSize)
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	putU32LE(out[16:20], 16)
	putU16LE(out[20:22], 1)
	putU16LE(out[22:24], 1)
	putU32LE(out[24:28], sr)
	putU32LE(out[28:32], sr*2)
	putU16LE(out[32:34], 2)
	putU16LE(out[34:36], 16)
	copy(out[36:40], "data")
	putU32LE(out[40:44], dataSize)
	return out
}

func putU32LE(b []byte, v uint32) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
	b[3] = byte(v >> 24)
}

func putU16LE(b []byte, v uint16) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
}
