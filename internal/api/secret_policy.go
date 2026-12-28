package api

import (
	"errors"
	"strings"
)

// ValidateAuthSecretStrength 校验 HS256 JWT 密钥与全局密码 pepper 的强度，拒绝模板占位值。
// 供 cmd/ppts 启动装配调用，避免 NewHandler 测试夹具中的短测试密钥触发拒绝。
func ValidateAuthSecretStrength(jwtSecret, pepper string, requirePepper bool) error {
	if jwtSecret != "" && (strings.TrimSpace(jwtSecret) == "CHANGE_ME" || len(strings.TrimSpace(jwtSecret)) < 32) {
		return errors.New("PPTS_JWT_SECRET must be at least 32 characters and not CHANGE_ME")
	}
	if requirePepper {
		p := strings.TrimSpace(pepper)
		if p == "" || p == "CHANGE_ME" || len(p) < 16 {
			return errors.New("PPTS_PASSWORD_PEPPER must be at least 16 characters and not CHANGE_ME when email auth is enabled")
		}
	}
	return nil
}
