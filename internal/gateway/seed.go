package gateway

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/F31/ppts/internal/config"
	"github.com/F31/ppts/internal/integrations/asr"
	"github.com/F31/ppts/internal/integrations/customhttp"
	"github.com/F31/ppts/internal/tenant"
)

// CipherFromEnv 加载 AES-GCM 密钥：优先 PPTS_GATEWAY_AES_KEY_BASE64，
// 回退 PPTS_BYOS_AES_KEY_BASE64。未配置时返回错误（网关功能禁用）。
func CipherFromEnv() (CredentialCipher, error) {
	raw := config.String("PPTS_GATEWAY_AES_KEY_BASE64", "")
	if raw == "" {
		raw = config.String("PPTS_BYOS_AES_KEY_BASE64", "")
	}
	if raw == "" {
		return nil, errors.New("gateway: no AES key configured (PPTS_GATEWAY_AES_KEY_BASE64 or PPTS_BYOS_AES_KEY_BASE64)")
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	return tenant.NewAESGCMCipher(key)
}

// Env 是从进程环境构造的网关种子配置。
type Env struct {
	TTSProvider  string
	TTSBaseURL   string
	TTSAPIKey    string
	TTSModel     string
	TTSVoice     string
	TTSClonePath string
	LLMProvider  string
	LLMBaseURL   string
	LLMAPIKey    string
	LLMModel     string
	LLMVision    string
	ASRProvider  string
	ASRBaseURL   string
	ASRAPIKey    string
	ASRModel     string
}

// EnvFromEnv 读取 PPTS_TTS_* / PPTS_LLM_* 环境变量。
func EnvFromEnv() Env {
	return Env{
		TTSProvider:  config.String("PPTS_TTS_PROVIDER", ""),
		TTSBaseURL:   config.String("PPTS_TTS_BASE_URL", ""),
		TTSAPIKey:    config.String("PPTS_TTS_API_KEY", ""),
		TTSModel:     config.String("PPTS_TTS_MODEL", ""),
		TTSVoice:     config.String("PPTS_TTS_VOICE", ""),
		TTSClonePath: config.String("PPTS_TTS_CLONE_PATH", ""),
		LLMProvider:  config.String("PPTS_LLM_PROVIDER", ""),
		LLMBaseURL:   config.String("PPTS_LLM_BASE_URL", ""),
		LLMAPIKey:    config.String("PPTS_LLM_API_KEY", ""),
		LLMModel:     config.String("PPTS_LLM_MODEL", ""),
		LLMVision:    config.String("PPTS_LLM_VISION_MODEL", ""),
		ASRProvider:  config.String("PPTS_ASR_PROVIDER", ""),
		ASRBaseURL:   config.String("PPTS_ASR_BASE_URL", ""),
		ASRAPIKey:    config.String("PPTS_ASR_API_KEY", ""),
		ASRModel:     config.String("PPTS_ASR_MODEL", ""),
	}
}

// SeedFromEnv 把环境变量配置幂等写入平台默认行：
// 仅当平台租户在该 kind 下尚无任何网关时写入（名为 "env"，is_default=true）。
// 已存在 DB 配置时以 DB 为准，env 不再覆盖。错误由调用方记录（不阻断启动）。
// TTS/ASR 统一以 custom_http 协议落库（带默认请求映射），LLM 为 openai_compatible。
// 多个类别各自播种：某一类的配置/存储错误不会阻止其它类别落库，错误合并返回。
func SeedFromEnv(ctx context.Context, store Store, env Env) error {
	var errs []error
	ttsProvider := strings.ToLower(strings.TrimSpace(env.TTSProvider))
	switch ttsProvider {
	case "siliconflow", "custom_http":
		if strings.TrimSpace(env.TTSAPIKey) != "" {
			gw, err := ttsGatewayFromEnv(env, ttsProvider)
			if err != nil {
				errs = append(errs, err)
			} else if err := seedKind(ctx, store, KindTTS, env.TTSAPIKey, gw); err != nil {
				errs = append(errs, err)
			}
		}
	}
	llmProvider := strings.ToLower(strings.TrimSpace(env.LLMProvider))
	if (llmProvider == "siliconflow" || llmProvider == "openai_compatible") && strings.TrimSpace(env.LLMAPIKey) != "" {
		if err := seedKind(ctx, store, KindLLM, env.LLMAPIKey, &Gateway{
			TenantID: PlatformTenantID, Name: "env", Kind: KindLLM,
			Provider: ProviderOpenAICompatible, BaseURL: defaultIfEmpty(env.LLMBaseURL, "https://api.siliconflow.cn"),
			Model: defaultIfEmpty(env.LLMModel, "Qwen/Qwen2.5-7B-Instruct"),
			// 视觉模型**不填默认值**：留空即表示不启用"视觉锚点"。需要时显式设置 PPTS_LLM_VISION_MODEL。
			VisionModel: strings.TrimSpace(env.LLMVision),
			IsDefault:   true, Enabled: true,
		}); err != nil {
			errs = append(errs, err)
		}
	}
	asrGW, asrKey, err := asrGatewayFromEnv(env)
	if err != nil {
		errs = append(errs, err)
	} else if asrGW != nil {
		if err := seedKind(ctx, store, KindASR, asrKey, asrGW); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ttsGatewayFromEnv 按 env 构造平台默认 TTS 网关（协议统一 custom_http）。
//
//   - 历史 PPTS_TTS_PROVIDER=siliconflow 或 BaseURL 落在 siliconflow 域名：补默认模型、音色与
//     硅基兼容的远端克隆映射（/v1/uploads/audio/voice），保持旧部署升级后行为一致；
//   - 通用 PPTS_TTS_PROVIDER=custom_http：BaseURL 与 Model 必须显式给出，不再默认指向硅基流动；
//     除非显式设置 PPTS_TTS_CLONE_PATH，否则不声明远端克隆能力（避免在界面上误称支持克隆）。
func ttsGatewayFromEnv(env Env, provider string) (*Gateway, error) {
	legacy := provider == "siliconflow"
	base := strings.TrimRight(strings.TrimSpace(env.TTSBaseURL), "/")
	if base == "" {
		if legacy {
			base = "https://api.siliconflow.cn"
		} else {
			return nil, errors.New("gateway: PPTS_TTS_BASE_URL is required when PPTS_TTS_PROVIDER=custom_http")
		}
	}
	sfHost := legacy || isSiliconFlowBaseURL(base)
	model := strings.TrimSpace(env.TTSModel)
	if model == "" {
		if !sfHost {
			return nil, errors.New("gateway: PPTS_TTS_MODEL is required when PPTS_TTS_PROVIDER=custom_http points to a non-SiliconFlow endpoint")
		}
		model = "FunAudioLLM/CosyVoice2-0.5B"
	}
	voice := strings.TrimSpace(env.TTSVoice)
	if voice == "" && sfHost {
		voice = "FunAudioLLM/CosyVoice2-0.5B:alex"
	}
	opts := defaultTTSOptions()
	switch clonePath := strings.TrimSpace(env.TTSClonePath); {
	case clonePath != "":
		opts.ClonePath = clonePath
		opts = opts.WithCloneDefaults()
	case sfHost:
		opts = defaultTTSCloneOptions()
	}
	if err := opts.Validate(); err != nil {
		return nil, fmt.Errorf("gateway: TTS options from env: %w", err)
	}
	return &Gateway{
		TenantID: PlatformTenantID, Name: "env", Kind: KindTTS,
		Provider: ProviderCustomHTTP, BaseURL: base,
		Model: model, Voice: voice, Options: &opts, IsDefault: true, Enabled: true,
	}, nil
}

// asrGatewayFromEnv 按 env 构造平台默认 ASR 网关（协议统一 custom_http）。
//
// 显式 PPTS_ASR_* 优先；未单独配置密钥时，只有历史硅基流动 TTS 部署沿用同一把
// BaseURL/API Key（同一把 Key 可调 /v1/audio/transcriptions），避免通用 custom_http TTS
// 的上游未必提供转写接口却被误播种。无可用配置返回 (nil, "", nil)。
func asrGatewayFromEnv(env Env) (*Gateway, string, error) {
	provider := strings.ToLower(strings.TrimSpace(env.ASRProvider))
	base := strings.TrimRight(strings.TrimSpace(env.ASRBaseURL), "/")
	key := strings.TrimSpace(env.ASRAPIKey)
	model := strings.TrimSpace(env.ASRModel)
	ttsProvider := strings.ToLower(strings.TrimSpace(env.TTSProvider))
	if key == "" && env.TTSAPIKey != "" && ttsProvider == "siliconflow" {
		key = strings.TrimSpace(env.TTSAPIKey)
		if base == "" {
			base = strings.TrimRight(strings.TrimSpace(env.TTSBaseURL), "/")
		}
	}
	if key == "" {
		return nil, "", nil
	}
	legacy := provider == "siliconflow" || provider == "openai_compatible"
	if base == "" {
		if legacy || ttsProvider == "siliconflow" {
			base = "https://api.siliconflow.cn"
		} else {
			return nil, "", errors.New("gateway: PPTS_ASR_BASE_URL is required to seed ASR gateway")
		}
	}
	if model == "" {
		model = asr.DefaultModel
	}
	opts := customhttp.DefaultASR()
	return &Gateway{
		TenantID: PlatformTenantID, Name: "env", Kind: KindASR,
		Provider: ProviderCustomHTTP, BaseURL: base, Model: model,
		Options: &opts, IsDefault: true, Enabled: true,
	}, key, nil
}

// TTSConfigFromEnv 按与 SeedFromEnv 相同的规则构建 env 回退 TTS 配置，返回网关配置与单独解出的 API Key。
func TTSConfigFromEnv(env Env) (*Config, string, error) {
	provider := strings.ToLower(strings.TrimSpace(env.TTSProvider))
	switch provider {
	case "siliconflow", "custom_http":
	default:
		return nil, "", fmt.Errorf("unsupported PPTS_TTS_PROVIDER=%q (supported: fake, custom_http, siliconflow)", env.TTSProvider)
	}
	gw, err := ttsGatewayFromEnv(env, provider)
	if err != nil {
		return nil, "", err
	}
	return &Config{
		Name: gw.Name, Kind: gw.Kind, Provider: gw.Provider, BaseURL: gw.BaseURL,
		Model: gw.Model, Voice: gw.Voice, Options: gw.Options,
	}, strings.TrimSpace(env.TTSAPIKey), nil
}

// isSiliconFlowBaseURL 判断 env 端点是否属于硅基流动域名。
// 仅用于环境变量播种时决定是否补硅基专属默认值；运行期协议选择不再依赖域名。
func isSiliconFlowBaseURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "siliconflow.cn" || host == "siliconflow.com" {
		return true
	}
	return strings.HasSuffix(host, ".siliconflow.cn") || strings.HasSuffix(host, ".siliconflow.com")
}

func seedKind(ctx context.Context, store Store, kind Kind, apiKey string, gw *Gateway) error {
	existing, err := store.List(ctx, PlatformTenantID, kind)
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		return nil // DB 已有配置，以 DB 为准。
	}
	return store.Create(ctx, gw, apiKey)
}

func defaultIfEmpty(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return strings.TrimRight(strings.TrimSpace(v), "/")
}
