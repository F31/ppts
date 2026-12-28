// Package storefactory 从配置/环境变量构建按租户策略路由的对象存储 Registry（G3-6）。
//
// 支持的后端：
//   - local：PPTS_OBJECT_ROOT（+ PPTS_OBJECT_SECRET 用于本地签名链接）
//   - s3：PPTS_S3_ENDPOINT/BUCKET/ACCESS_KEY/SECRET_KEY/REGION/USE_SSL（S3 兼容）
//
// 默认后端由 PPTS_OBJECT_BACKEND 指定（缺省 local）。租户策略 storage_backend
// 通过 resolver 决定实际后端；未注册的后端会显式失败。
package storefactory

import (
	"encoding/base64"
	"errors"

	"github.com/F31/ppts/internal/config"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/integrations/objectstore/s3"
	"github.com/F31/ppts/internal/tenant"
)

// Config 描述可注册的后端集合。
type Config struct {
	Default     string
	LocalRoot   string
	LocalSecret string
	S3          *S3Config
	BYOS        *BYOSConfig
}

// BYOSConfig enables dynamic customer-owned S3-compatible backends.
type BYOSConfig struct {
	Credentials BYOSCredentialReader
	Cipher      tenant.CredentialCipher
}

// S3Config 是 S3 兼容后端配置。
type S3Config struct {
	Endpoint  string
	Bucket    string
	AccessKey string
	SecretKey string
	Region    string
	UseSSL    bool
}

// New 按配置构建 Registry；默认后端未注册时返回错误。
func New(cfg Config, resolver objectstore.BackendResolver) (*objectstore.Registry, error) {
	stores := map[string]objectstore.ObjectStore{}
	if cfg.LocalRoot != "" {
		stores["local"] = objectstore.NewLocal(cfg.LocalRoot, []byte(cfg.LocalSecret))
	}
	if cfg.S3 != nil {
		st, err := s3.New(s3.Config{
			Endpoint: cfg.S3.Endpoint, Bucket: cfg.S3.Bucket,
			AccessKey: cfg.S3.AccessKey, SecretKey: cfg.S3.SecretKey,
			Region: cfg.S3.Region, UseSSL: cfg.S3.UseSSL,
		})
		if err != nil {
			return nil, err
		}
		var s3Store objectstore.ObjectStore = st
		if rr, ok := resolver.(s3.RegionResolver); ok {
			s3Store = s3.NewRegionRouter(st, rr)
		}
		stores["s3"] = s3Store
	}
	if len(stores) == 0 {
		return nil, errors.New("objectstore: no backend configured")
	}
	def := cfg.Default
	if def == "" {
		def = "local"
	}
	registry, err := objectstore.NewRegistry(def, stores, resolver)
	if err != nil {
		return nil, err
	}
	if cfg.BYOS != nil {
		registry.WithDynamicResolver(NewBYOSResolver(cfg.BYOS.Credentials, cfg.BYOS.Cipher))
	}
	return registry, nil
}

// FromEnv 从环境变量构建 Registry。
func FromEnv(resolver objectstore.BackendResolver) (*objectstore.Registry, error) {
	defaultBackend := config.String("PPTS_OBJECT_BACKEND", "")
	localRoot := config.String("PPTS_OBJECT_ROOT", "")
	// 仅在 local 后端需要启用时才补默认根目录；纯 S3 部署且不配本地根目录时保持原行为（不建本地密钥文件）。
	s3Endpoint := config.String("PPTS_S3_ENDPOINT", "")
	if localRoot == "" && (s3Endpoint == "" || defaultBackend == "" || defaultBackend == "local") {
		localRoot = "var/ppts-objects"
	}
	localSecret := ""
	if localRoot != "" {
		secret, err := resolveLocalSecret(localRoot, config.String("PPTS_OBJECT_SECRET", ""))
		if err != nil {
			return nil, err
		}
		localSecret = secret
	}
	cfg := Config{
		Default:     defaultBackend,
		LocalRoot:   localRoot,
		LocalSecret: localSecret,
	}
	if endpoint := config.String("PPTS_S3_ENDPOINT", ""); endpoint != "" {
		// 没配按明文。写错（例如 not-a-bool）拒绝启动，不把「配错了」当成 false。
		useSSL, _, err := config.ParseBool("PPTS_S3_USE_SSL")
		if err != nil {
			return nil, err
		}
		cfg.S3 = &S3Config{
			Endpoint:  endpoint,
			Bucket:    config.String("PPTS_S3_BUCKET", ""),
			AccessKey: config.String("PPTS_S3_ACCESS_KEY", ""),
			SecretKey: config.String("PPTS_S3_SECRET_KEY", ""),
			Region:    config.String("PPTS_S3_REGION", ""),
			UseSSL:    useSSL,
		}
	}
	if rawKey := config.String("PPTS_BYOS_AES_KEY_BASE64", ""); rawKey != "" {
		key, err := base64.StdEncoding.DecodeString(rawKey)
		if err != nil {
			return nil, err
		}
		cipher, err := tenant.NewAESGCMCipher(key)
		if err != nil {
			return nil, err
		}
		creds, ok := resolver.(BYOSCredentialReader)
		if !ok {
			return nil, errors.New("objectstore: BYOS credentials require resolver implementing BYOSCredentialReader")
		}
		cfg.BYOS = &BYOSConfig{Credentials: creds, Cipher: cipher}
	}
	return New(cfg, resolver)
}

// WithEnvelopeEncryptionFromEnv wraps store when PPTS_OBJECT_ENCRYPTION_KEY_BASE64 is set.
func WithEnvelopeEncryptionFromEnv(store objectstore.ObjectStore, resolver objectstore.EnvelopeEncryptionResolver) (objectstore.ObjectStore, error) {
	rawKey := config.String("PPTS_OBJECT_ENCRYPTION_KEY_BASE64", "")
	if rawKey == "" {
		return store, nil
	}
	key, err := base64.StdEncoding.DecodeString(rawKey)
	if err != nil {
		return nil, err
	}
	return objectstore.WithEnvelopeEncryption(store, resolver, key)
}
