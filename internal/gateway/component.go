package gateway

import (
	"context"
	"strings"

	"github.com/F31/ppts/internal/integrations/asr"
	"github.com/F31/ppts/internal/integrations/llm"
	"github.com/F31/ppts/internal/integrations/tts"
)

// Component 是模型网关组件对业务层的统一入口。
//
// 业务层（api / app / worker）只通过 Component 获取已解析的强类型客户端，
// 不直接构造各协议的 Provider，也不自行拼装 HTTP 请求。组件内部负责：
//   - 解析租户/平台网关配置（Resolve / ResolveModel）；
//   - 按协议注册表构建并缓存客户端（TTS / LLM / ASR）；
//   - 能力登记与探活（见 protocol.go / providers.go）。
//
// 组件本身不依赖任何业务包，可独立测试与复用。
type Component struct {
	Store StoreResolver
	Cache *ProviderCache
}

// NewComponent 创建网关组件。store 为 nil 时只能使用 For 系列方法（传入已有配置）。
func NewComponent(store StoreResolver) *Component {
	return &Component{Store: store, Cache: NewProviderCache()}
}

// SpeechFor 按已解析配置构建/获取 TTS 客户端（缓存）。
func (c *Component) SpeechFor(cfg *Config) tts.TTSProvider { return c.Cache.TTS(cfg) }

// LLMFor 按已解析配置构建/获取 LLM 客户端（缓存）。
func (c *Component) LLMFor(cfg *Config) (*llm.SiliconFlowProvider, error) { return c.Cache.LLM(cfg) }

// ASRFor 按已解析配置构建/获取 ASR 客户端（缓存）。
func (c *Component) ASRFor(cfg *Config) (*asr.Provider, error) { return c.Cache.ASR(cfg) }

// Speech 解析 TTS 网关（model 为空取默认，否则按模型名精确匹配）并返回客户端与配置。
// 找不到时返回 ErrModelNotConfigured / ErrNotFound，由调用方转成用户可读的错误码。
func (c *Component) Speech(ctx context.Context, tenantID, model string) (tts.TTSProvider, *Config, error) {
	cfg, err := ResolveModel(ctx, c.Store, tenantID, KindTTS, model)
	if err != nil {
		return nil, nil, err
	}
	return c.Cache.TTS(cfg), cfg, nil
}

// LLM 解析租户默认 LLM 网关并返回客户端与配置。
func (c *Component) LLM(ctx context.Context, tenantID string) (*llm.SiliconFlowProvider, *Config, error) {
	cfg, err := c.Store.Resolve(ctx, tenantID, KindLLM)
	if err != nil {
		return nil, nil, err
	}
	p, err := c.Cache.LLM(cfg)
	if err != nil {
		return nil, nil, err
	}
	return p, cfg, nil
}

// Transcribe 解析默认 ASR 网关并返回转写客户端与配置；ASR 是独立网关类别，
// 不再从 TTS/LLM 网关借用凭据（未配置 ASR 时返回 ErrNotFound，由调用方决定是否走兼容回退）。
func (c *Component) Transcribe(ctx context.Context, tenantID string) (*asr.Provider, *Config, error) {
	cfg, err := c.Store.Resolve(ctx, tenantID, KindASR)
	if err != nil {
		return nil, nil, err
	}
	p, err := c.Cache.ASR(cfg)
	if err != nil {
		return nil, nil, err
	}
	return p, cfg, nil
}

// ResolveNamed 解析指定名称的网关（先本租户，再平台共享），供按网关名绑定的能力使用
// （例如声音克隆创建时选定网关、试听时回到绑定网关）。
func ResolveNamed(ctx context.Context, store StoreResolver, tenantID, name string, kind Kind) (*Config, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, ErrNotFound
	}
	cfg, err := store.ResolveNamed(ctx, tenantID, name, kind)
	if err == nil {
		return cfg, nil
	}
	if err != ErrNotFound {
		return nil, err
	}
	if tenantID != PlatformTenantID {
		cfg, perr := store.ResolveNamed(ctx, PlatformTenantID, name, kind)
		if perr == nil {
			return cfg, nil
		}
		if perr != ErrNotFound {
			return nil, perr
		}
	}
	return nil, ErrNotFound
}
