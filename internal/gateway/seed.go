package gateway

import (
	"context"
	"encoding/base64"
	"errors"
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
	TTSProvider string
	TTSBaseURL  string
	TTSAPIKey   string
	TTSModel    string
	TTSVoice    string
	LLMProvider string
	LLMBaseURL  string
	LLMAPIKey   string
	LLMModel    string
	LLMVision   string
	ASRProvider string
	ASRBaseURL  string
	ASRAPIKey   string
	ASRModel    string
}

// EnvFromEnv 读取 PPTS_TTS_* / PPTS_LLM_* 环境变量。
func EnvFromEnv() Env {
	return Env{
		TTSProvider: config.String("PPTS_TTS_PROVIDER", ""),
		TTSBaseURL:  config.String("PPTS_TTS_BASE_URL", ""),
		TTSAPIKey:   config.String("PPTS_TTS_API_KEY", ""),
		TTSModel:    config.String("PPTS_TTS_MODEL", ""),
		TTSVoice:    config.String("PPTS_TTS_VOICE", ""),
		LLMProvider: config.String("PPTS_LLM_PROVIDER", ""),
		LLMBaseURL:  config.String("PPTS_LLM_BASE_URL", ""),
		LLMAPIKey:   config.String("PPTS_LLM_API_KEY", ""),
		LLMModel:    config.String("PPTS_LLM_MODEL", ""),
		LLMVision:   config.String("PPTS_LLM_VISION_MODEL", ""),
		ASRProvider: config.String("PPTS_ASR_PROVIDER", ""),
		ASRBaseURL:  config.String("PPTS_ASR_BASE_URL", ""),
		ASRAPIKey:   config.String("PPTS_ASR_API_KEY", ""),
		ASRModel:    config.String("PPTS_ASR_MODEL", ""),
	}
}

// SeedFromEnv 把环境变量配置幂等写入平台默认行：
// 仅当平台租户在该 kind 下尚无任何网关时写入（名为 "env"，is_default=true）。
// 已存在 DB 配置时以 DB 为准，env 不再覆盖。错误由调用方记录（不阻断启动）。
// TTS/ASR 统一以 custom_http 协议落库（带默认请求映射），LLM 保持 openai_compatible。
func SeedFromEnv(ctx context.Context, store Store, env Env) error {
	if env.TTSProvider == "siliconflow" && env.TTSAPIKey != "" {
		voice := strings.TrimSpace(env.TTSVoice)
		if voice == "" {
			voice = "FunAudioLLM/CosyVoice2-0.5B:alex"
		}
		opts := defaultTTSCloneOptions()
		if err := seedKind(ctx, store, KindTTS, env.TTSAPIKey, &Gateway{
			TenantID: PlatformTenantID, Name: "env", Kind: KindTTS,
			Provider: ProviderCustomHTTP, BaseURL: defaultIfEmpty(env.TTSBaseURL, "https://api.siliconflow.cn"),
			Model: defaultIfEmpty(env.TTSModel, "FunAudioLLM/CosyVoice2-0.5B"),
			Voice: voice, Options: &opts, IsDefault: true, Enabled: true,
		}); err != nil {
			return err
		}
	}
	if env.LLMProvider == "siliconflow" && env.LLMAPIKey != "" {
		if err := seedKind(ctx, store, KindLLM, env.LLMAPIKey, &Gateway{
			TenantID: PlatformTenantID, Name: "env", Kind: KindLLM,
			Provider: "openai_compatible", BaseURL: defaultIfEmpty(env.LLMBaseURL, "https://api.siliconflow.cn"),
			Model: defaultIfEmpty(env.LLMModel, "Qwen/Qwen2.5-7B-Instruct"),
			// 视觉模型**不填默认值**：留空即表示不启用"视觉锚点"。需要时显式设置 PPTS_LLM_VISION_MODEL。
			VisionModel: strings.TrimSpace(env.LLMVision),
			IsDefault:   true, Enabled: true,
		}); err != nil {
			return err
		}
	}
	// 语音识别独立网关：显式 PPTS_ASR_* 优先；未单独配置时沿用硅基流动 TTS 的
	// BaseURL/API Key（同一把 Key 可调 /v1/audio/transcriptions），让旧部署升级后
	// 无需重新录入密钥即可获得独立 ASR 网关；用户后续可在模型服务页单独替换。
	asrProvider, asrBase, asrKey, asrModel := strings.TrimSpace(env.ASRProvider), strings.TrimSpace(env.ASRBaseURL), strings.TrimSpace(env.ASRAPIKey), strings.TrimSpace(env.ASRModel)
	if asrKey == "" && env.TTSProvider == "siliconflow" && env.TTSAPIKey != "" {
		asrKey = env.TTSAPIKey
		if asrProvider == "" {
			asrProvider = "siliconflow"
		}
		if asrBase == "" {
			asrBase = env.TTSBaseURL
		}
	}
	if asrKey != "" {
		if asrProvider == "" {
			asrProvider = ProviderOpenAICompatible
		}
		if asrBase == "" && asrProvider == "siliconflow" {
			asrBase = "https://api.siliconflow.cn"
		}
		if asrBase != "" {
			opts := customhttp.DefaultASR()
			if err := seedKind(ctx, store, KindASR, asrKey, &Gateway{
				TenantID: PlatformTenantID, Name: "env", Kind: KindASR,
				Provider:  NormalizeProviderForKind(KindASR, asrProvider, asrBase),
				BaseURL:   strings.TrimRight(asrBase, "/"),
				Model:     defaultIfEmpty(asrModel, asr.DefaultModel),
				Options:   &opts,
				IsDefault: true, Enabled: true,
			}); err != nil {
				return err
			}
		}
	}
	return nil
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
