package httpguard

import "github.com/F31/ppts/internal/config"

// OptionsFromEnv 从环境变量读取私网/回环策略；默认放行自托管常见私网与回环地址，
// 但链路本地/云元数据地址在 ValidateIP 中始终封禁。
func OptionsFromEnv() Options {
	return Options{
		AllowPrivate:  config.Bool("PPTS_GATEWAY_ALLOW_PRIVATE", true),
		AllowLoopback: config.Bool("PPTS_GATEWAY_ALLOW_LOOPBACK", true),
	}
}
