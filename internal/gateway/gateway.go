// Package gateway 管理 TTS/LLM 模型网关配置（G3 可视化配置）。
//
// 配置持久化在 model_gateways 表，API key 以 AES-GCM 密文保存；
// 平台默认行（tenant_id = 零 UUID）为全局兜底，租户行覆盖平台行。
// 运行时解析带 30s TTL 缓存：Web 侧保存后最迟 30 秒在 worker 生效，无需重启。
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/F31/ppts/internal/integrations/customhttp"
	"github.com/F31/ppts/internal/tenant"
)

// ErrNotFound 表示该租户（含平台回退）没有可用的网关配置。
var ErrNotFound = errors.New("gateway: not found")

// ErrExists 表示目标 (name, kind) 已存在同名的另一类网关，无法迁移类型。
var ErrExists = errors.New("gateway: already exists")

// ErrModelNotConfigured 表示调用方点名要求了某个模型，但本租户与平台行里都没有
// 对应的启用网关。
//
// 它与 ErrNotFound 分开，是因为两者对用户的含义完全不同：ErrNotFound 是"没配过任何 TTS"，
// ErrModelNotConfigured 是"配过，但没有你选的那一个"——后者必须指出是哪个模型名，
// 否则用户只会看到一个笼统的失败，不知道该去补配置还是换选项。
var ErrModelNotConfigured = errors.New("gateway: requested model is not configured")

// ResolveModel 按模型名解析运行时配置；model 为空等价于 Resolve（租户默认 → 平台默认）。
//
// 匹配范围只有 enabled 行，先比 Model 字段、再比 Name，且**先在本租户找完再退平台**：
// 租户自己配的同名模型优先于平台行，否则私有化部署里租户的网关永远被平台配置盖住。
//
// 找不到时返回 ErrModelNotConfigured，绝不静默回落到默认模型。界面上的"语音模型"
// 下拉一旦选了 A 却用 B 合成，音频里看不出任何区别，用户会以为选项生效了——
// 这种假成功比直接报错难查得多。
func ResolveModel(ctx context.Context, store StoreResolver, tenantID string, kind Kind, model string) (*Config, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return store.Resolve(ctx, tenantID, kind)
	}
	tenants := []string{tenantID}
	if tenantID != PlatformTenantID {
		tenants = append(tenants, PlatformTenantID)
	}
	for _, tid := range tenants {
		gws, err := store.List(ctx, tid, kind)
		if err != nil {
			return nil, err
		}
		// 两轮扫描：Model 精确匹配优先于 Name。若混在一轮里，某行的 name 恰好等于
		// 另一行的 model 时会按行序取到错误的那个。
		for _, gw := range gws {
			if gw == nil || !gw.Enabled || strings.TrimSpace(gw.Model) != model {
				continue
			}
			return store.ResolveNamed(ctx, tid, gw.Name, kind)
		}
		for _, gw := range gws {
			if gw == nil || !gw.Enabled || strings.TrimSpace(gw.Name) != model {
				continue
			}
			return store.ResolveNamed(ctx, tid, gw.Name, kind)
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrModelNotConfigured, model)
}

// Kind 区分网关用途。
type Kind string

const (
	KindTTS Kind = "tts"
	KindLLM Kind = "llm"
	KindASR Kind = "asr"
)

// PlatformTenantID 是平台默认行的租户（与 Web 开发身份一致）。
const PlatformTenantID = "00000000-0000-0000-0000-000000000000"

// Gateway 是管理面模型（API key 已掩码，不回显明文）。
type Gateway struct {
	TenantID    string `json:"tenantId"`
	Name        string `json:"name"`
	Kind        Kind   `json:"kind"`
	Provider    string `json:"provider"`
	BaseURL     string `json:"baseUrl"`
	Model       string `json:"model"`
	VisionModel string `json:"visionModel"`
	Voice       string `json:"voice"`
	SampleRate  int    `json:"sampleRate"`
	// Options 是协议级非机密配置（当前用于 custom_http 的请求模板/响应提取）。
	Options   *customhttp.Config `json:"options,omitempty"`
	IsDefault bool               `json:"isDefault"`
	Enabled   bool               `json:"enabled"`
	Version   int                `json:"version"`
	HasKey    bool               `json:"hasKey"`
	KeyMasked string             `json:"keyMasked"`
	// KeyUnreadable 表示这一行确实存了密文，但用当前 AES 密钥解不开（跨实例搬迁、
	// 轮换密钥、AAD 与 tenant/name/kind 不匹配）。它不是「没配 key」：前者需要管理员
	// 修复密钥或重新录入凭据，后者只需要用户填一次。管理面必须把两者分开显示，
	// 否则用户会对着「未配置 key」反复重填，而运行时始终是解密失败。
	KeyUnreadable bool  `json:"keyUnreadable,omitempty"`
	CreatedAt     int64 `json:"createdAt"`
	UpdatedAt     int64 `json:"updatedAt"`
}

// Config 是运行时解析结果（含解密后的 API key，仅进程内使用，不得外泄）。
type Config struct {
	Name        string
	Kind        Kind
	Provider    string
	BaseURL     string
	APIKey      string
	Model       string
	VisionModel string
	Voice       string
	SampleRate  int
	// Options 是协议级非机密配置（custom_http 请求/响应映射），仅进程内使用。
	Options *customhttp.Config
	Version int
}

// Store 管理网关配置的持久化（管理面）。
type Store interface {
	List(ctx context.Context, tenantID string, kind Kind) ([]*Gateway, error)
	Get(ctx context.Context, tenantID, name string, kind Kind) (*Gateway, error)
	// ResolveNamed 返回指定命名行的解密运行时配置（探活/调试用）。
	ResolveNamed(ctx context.Context, tenantID, name string, kind Kind) (*Config, error)
	Create(ctx context.Context, gw *Gateway, apiKey string) error
	// Update 更新网关；apiKey 为空时保留原 key。
	Update(ctx context.Context, gw *Gateway, apiKey string) error
	// ChangeKind 把网关从 oldKind 迁移到 gw.Kind（主键含 kind，需重建行并重加密凭据）；
	// apiKey 为空时复用旧 key。目标 (name, gw.Kind) 已存在时返回 ErrExists。
	ChangeKind(ctx context.Context, gw *Gateway, oldKind Kind, apiKey string) error
	Delete(ctx context.Context, tenantID, name string, kind Kind) error
	SetDefault(ctx context.Context, tenantID, name string, kind Kind) error
}

// Resolver 按租户解析运行时配置（租户默认 → 平台默认 → ErrNotFound），带 TTL 缓存。
type Resolver interface {
	Resolve(ctx context.Context, tenantID string, kind Kind) (*Config, error)
	Invalidate(tenantID string, kind Kind)
}

// StoreResolver 组合管理面与运行时解析能力（PGStore 实现）。
type StoreResolver interface {
	Store
	Resolver
}

// CredentialCipher 复用 BYOS 的加密原语（密钥来源：PPTS_GATEWAY_AES_KEY_BASE64，
// 未设置时回退 PPTS_BYOS_AES_KEY_BASE64）。
type CredentialCipher = tenant.CredentialCipher

func gatewayAAD(tenantID, name, kind string) []byte {
	return []byte("ppts:gateway:" + tenantID + ":" + name + ":" + string(kind))
}

// MaskKey 把 API key 掩码为 "前3****末3"（短 key 全掩码）。
func MaskKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	if len(key) <= 8 {
		return "****"
	}
	return key[:3] + "****" + key[len(key)-3:]
}

// credsPayload 是加密保存的凭据结构。
type credsPayload struct {
	APIKey string `json:"api_key"`
}

// encodeCreds 加密凭据。
func encodeCreds(cipher CredentialCipher, tenantID, name, kind, apiKey string) ([]byte, error) {
	if cipher == nil {
		return nil, errors.New("gateway: cipher not configured")
	}
	raw, err := json.Marshal(credsPayload{APIKey: apiKey})
	if err != nil {
		return nil, err
	}
	return cipher.Encrypt(raw, gatewayAAD(tenantID, name, kind))
}

// decodeCreds 解密凭据。
func decodeCreds(cipher CredentialCipher, tenantID, name, kind string, enc []byte) (string, error) {
	if cipher == nil {
		return "", errors.New("gateway: cipher not configured")
	}
	raw, err := cipher.Decrypt(enc, gatewayAAD(tenantID, name, kind))
	if err != nil {
		return "", fmt.Errorf("gateway: decrypt creds: %w", err)
	}
	var p credsPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return "", fmt.Errorf("gateway: decode creds: %w", err)
	}
	return p.APIKey, nil
}
