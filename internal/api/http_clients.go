package api

import (
	"time"

	"github.com/F31/ppts/internal/integrations/httpguard"
)

// guardedExternalHTTPClient 用于网关音色列表/探活等出站请求，禁止访问云元数据等危险地址。
var guardedExternalHTTPClient = httpguard.NewClient(httpguard.OptionsFromEnv(), 15*time.Second)

func validateGatewayBaseURL(raw string) error {
	return httpguard.ValidateURL(raw, httpguard.OptionsFromEnv())
}
