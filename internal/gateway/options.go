package gateway

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/F31/ppts/internal/integrations/customhttp"
)

// decodeGatewayOptions 解析 model_gateways.options；空对象/null 视为未配置。
func decodeGatewayOptions(raw string) (*customhttp.Config, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" || raw == "null" {
		return nil, nil
	}
	var opt customhttp.Config
	if err := json.Unmarshal([]byte(raw), &opt); err != nil {
		return nil, fmt.Errorf("gateway: decode options: %w", err)
	}
	if opt.IsZero() {
		return nil, nil
	}
	return &opt, nil
}

// defaultTTSOptions 返回 TTS 默认请求映射（OpenAI 语音风格，WAV 响应）。
func defaultTTSOptions() customhttp.Config {
	return customhttp.DefaultTTS()
}

// defaultTTSCloneOptions 返回带远端克隆上传的 TTS 默认映射（SiliconFlow 兼容接口）。
func defaultTTSCloneOptions() customhttp.Config {
	c := customhttp.DefaultTTS()
	c.ClonePath = "/v1/uploads/audio/voice"
	c.CloneMethod = "POST"
	c.CloneRequestTemplate = customhttp.DefaultCloneTemplate
	c.CloneFileField = "file"
	c.CloneResponsePath = "uri"
	return c
}

// encodeGatewayOptions 把配置编码为 JSON 文本（nil/空配置落库为 "{}"）。
func encodeGatewayOptions(opt *customhttp.Config) (string, error) {
	if opt == nil || opt.IsZero() {
		return "{}", nil
	}
	raw, err := json.Marshal(opt)
	if err != nil {
		return "", fmt.Errorf("gateway: encode options: %w", err)
	}
	return string(raw), nil
}
