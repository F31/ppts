// Package customhttp 实现「自定义 HTTP 协议」的通用请求构造与响应提取。
//
// 目标：非内置厂商的 TTS / ASR 接口无需改代码，只需在模型服务页填写
// 请求路径、请求体模板（JSON 占位符）与响应字段提取方式即可接入。
// 本包只负责配置校验、模板渲染、鉴权头与 JSON 字段提取，不绑定具体能力；
// 各能力适配器（tts / asr）在自身包里定义变量表与默认模板。
package customhttp

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/F31/ppts/internal/integrations/httpguard"
)

// 请求体格式。
const (
	FormatJSON      = "json"
	FormatMultipart = "multipart"
)

// DefaultCloneTemplate 是远端音色克隆上传的默认表单字段模板。
// 占位符：model / name / text / filename；文件本身通过 CloneFileField 单独上传。
const DefaultCloneTemplate = `{"model":"{{model}}","customName":"{{name}}","text":"{{text}}"}`

// 环境变量/模板占位符限制。
const (
	maxTemplateBytes = 64 << 10
)

// Field 是渲染后表单的一个有序字段（multipart 表单字段或查询参数）。
type Field struct {
	Key   string
	Value string
}

// 响应提取方式。
const (
	// ResponseBinary：响应体本身即音频字节（TTS 默认）。
	ResponseBinary = "binary"
	// ResponseJSONBase64：响应 JSON 中某字段为 Base64 音频（支持 data URI 前缀）。
	ResponseJSONBase64 = "json_base64"
	// ResponseJSONURL：响应 JSON 中某字段为音频 URL（可为相对路径）。
	ResponseJSONURL = "json_url"
	// ResponseJSONText：响应 JSON 中某字段为文本（ASR 默认）。
	ResponseJSONText = "json_text"
)

// Config 描述任意 HTTP 接口的请求构造与响应提取方式，
// 作为 model_gateways.options 的 JSON 存储（不含密钥）。
type Config struct {
	// Path 是相对 BaseURL 的请求路径（如 /v1/audio/speech）；以 http(s):// 开头时作为完整地址。
	Path string `json:"path,omitempty"`
	// Method 默认 POST；支持 POST / PUT / PATCH / GET。
	Method string `json:"method,omitempty"`
	// AuthHeader / AuthPrefix 控制 API Key 如何随请求发送：
	//   默认 Authorization + "Bearer "；
	//   自定义 AuthHeader 且未填 AuthPrefix 时按无前缀发送（如 X-API-Key: <key>）。
	AuthHeader string `json:"authHeader,omitempty"`
	AuthPrefix string `json:"authPrefix,omitempty"`
	// Headers 是附加静态请求头。
	Headers map[string]string `json:"headers,omitempty"`
	// RequestFormat：json（默认）或 multipart（ASR 默认）。
	RequestFormat string `json:"requestFormat,omitempty"`
	// RequestTemplate 是 JSON 对象模板，支持 {{placeholder}} 占位符；
	// 整个字符串值恰好为一个占位符时保留数字/布尔类型，其余做字符串替换。
	RequestTemplate string `json:"requestTemplate,omitempty"`
	// FileField 是 multipart 上传文件的表单字段名（默认 file）。
	FileField string `json:"fileField,omitempty"`
	// ResponseType：binary / json_base64 / json_url / json_text。
	ResponseType string `json:"responseType,omitempty"`
	// ResponsePath 是 JSON 响应字段路径（点分隔，支持数组下标，如 choices.0.message.content）。
	ResponsePath string `json:"responsePath,omitempty"`
	// TimeoutSeconds 是单次请求超时（1-300 秒；0 使用适配器默认）。
	TimeoutSeconds int `json:"timeoutSeconds,omitempty"`

	// 以下为远端音色克隆上传配置（仅 TTS 使用）：配置了 ClonePath 表示支持声音克隆。
	// ClonePath 是克隆上传接口路径（相对 BaseURL 或完整 URL）。
	ClonePath string `json:"clonePath,omitempty"`
	// CloneMethod 默认 POST；支持 POST / PUT / PATCH。
	CloneMethod string `json:"cloneMethod,omitempty"`
	// CloneRequestTemplate 是克隆请求的字段模板（multipart 表单字段），
	// 支持 model / name / text / filename 占位符；响应中的音色 ID 由 CloneResponsePath 提取。
	CloneRequestTemplate string `json:"cloneRequestTemplate,omitempty"`
	// CloneFileField 是克隆上传文件的表单字段名（默认 file）。
	CloneFileField string `json:"cloneFileField,omitempty"`
	// CloneResponsePath 是克隆响应中音色 ID 的字段路径；为空时自动尝试 uri / id / data.uri / data.id。
	CloneResponsePath string `json:"cloneResponsePath,omitempty"`
}

// DefaultTTS 返回 TTS 自定义 HTTP 的默认配置（OpenAI 语音风格，WAV 响应）。
func DefaultTTS() Config {
	return Config{
		Path:            "/v1/audio/speech",
		Method:          http.MethodPost,
		RequestFormat:   FormatJSON,
		RequestTemplate: `{"model":"{{model}}","input":"{{text}}","voice":"{{voice}}","response_format":"wav","speed":"{{speed}}"}`,
		ResponseType:    ResponseBinary,
	}
}

// DefaultASR 返回 ASR 自定义 HTTP 的默认配置（multipart 上传，JSON 取 text 字段）。
func DefaultASR() Config {
	return Config{
		Path:            "/v1/audio/transcriptions",
		Method:          http.MethodPost,
		RequestFormat:   FormatMultipart,
		RequestTemplate: `{"model":"{{model}}"}`,
		FileField:       "file",
		ResponseType:    ResponseJSONText,
		ResponsePath:    "text",
	}
}

// WithDefaults 用 d 填充 c 中未设置的字段（不覆盖用户显式值）。
// AuthHeader / AuthPrefix 不在此处理：空前缀本身有意义，由 AuthHeaderAndPrefix 统一解释。
func (c Config) WithDefaults(d Config) Config {
	out := c
	if strings.TrimSpace(out.Path) == "" {
		out.Path = d.Path
	}
	if strings.TrimSpace(out.Method) == "" {
		out.Method = d.Method
	}
	if strings.TrimSpace(out.Method) != "" {
		out.Method = strings.ToUpper(strings.TrimSpace(out.Method))
	}
	if strings.TrimSpace(out.RequestFormat) == "" {
		out.RequestFormat = d.RequestFormat
	}
	if strings.TrimSpace(out.RequestFormat) != "" {
		out.RequestFormat = strings.ToLower(strings.TrimSpace(out.RequestFormat))
	}
	if strings.TrimSpace(out.RequestTemplate) == "" {
		out.RequestTemplate = d.RequestTemplate
	}
	if strings.TrimSpace(out.FileField) == "" {
		out.FileField = d.FileField
	}
	if strings.TrimSpace(out.ResponseType) == "" {
		out.ResponseType = d.ResponseType
	}
	if strings.TrimSpace(out.ResponseType) != "" {
		out.ResponseType = strings.ToLower(strings.TrimSpace(out.ResponseType))
	}
	if strings.TrimSpace(out.ResponsePath) == "" {
		out.ResponsePath = d.ResponsePath
	}
	if len(out.Headers) > 0 {
		headers := make(map[string]string, len(out.Headers))
		for k, v := range out.Headers {
			headers[k] = v
		}
		out.Headers = headers
	}
	return out
}

// WithCloneDefaults 在启用了克隆（ClonePath 非空）时补齐克隆请求默认值。
func (c Config) WithCloneDefaults() Config {
	out := c
	if strings.TrimSpace(out.ClonePath) == "" {
		return out
	}
	if strings.TrimSpace(out.CloneMethod) == "" {
		out.CloneMethod = http.MethodPost
	} else {
		out.CloneMethod = strings.ToUpper(strings.TrimSpace(out.CloneMethod))
	}
	if strings.TrimSpace(out.CloneRequestTemplate) == "" {
		out.CloneRequestTemplate = DefaultCloneTemplate
	}
	if strings.TrimSpace(out.CloneFileField) == "" {
		out.CloneFileField = "file"
	}
	return out
}

// IsZero 判断配置是否完全为空（用于区分「未配置 options」与「显式配置」）。
func (c Config) IsZero() bool {
	return c.Path == "" && c.Method == "" && c.AuthHeader == "" && c.AuthPrefix == "" &&
		len(c.Headers) == 0 && c.RequestFormat == "" && c.RequestTemplate == "" &&
		c.FileField == "" && c.ResponseType == "" && c.ResponsePath == "" && c.TimeoutSeconds == 0 &&
		c.ClonePath == "" && c.CloneMethod == "" && c.CloneRequestTemplate == "" &&
		c.CloneFileField == "" && c.CloneResponsePath == ""
}

// AuthHeaderAndPrefix 返回实际发送鉴权所用的请求头名称与前缀。
//
// 规则：
//   - 都没填：Authorization + "Bearer "（OpenAI 兼容惯例）；
//   - 只填 AuthPrefix：Authorization + 该前缀；
//   - 填了自定义 AuthHeader 且未填 AuthPrefix：该头 + 无前缀（X-API-Key: <key>）；
//   - 都填：按配置发送。
func (c Config) AuthHeaderAndPrefix() (string, string) {
	header := strings.TrimSpace(c.AuthHeader)
	prefix := c.AuthPrefix
	if header == "" {
		header = "Authorization"
		if prefix == "" {
			prefix = "Bearer "
		}
		return header, prefix
	}
	return header, prefix
}

// ApplyHeaders 给请求应用静态请求头与鉴权头（apiKey 为空时不发送鉴权头）。
func ApplyHeaders(req *http.Request, cfg Config, apiKey string) {
	for k, v := range cfg.Headers {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		req.Header.Set(key, strings.TrimSpace(v))
	}
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return
	}
	header, prefix := cfg.AuthHeaderAndPrefix()
	req.Header.Set(header, prefix+key)
}

var (
	headerNameRe   = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	fieldNameRe    = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	placeholderRe  = regexp.MustCompile(`\{\{\s*([A-Za-z0-9_]+)\s*\}\}`)
	allowedMethods = map[string]bool{
		http.MethodPost:  true,
		http.MethodPut:   true,
		http.MethodPatch: true,
		http.MethodGet:   true,
	}
)

// Validate 校验配置本身的格式与安全性（不检查具体能力允许的占位符/格式）。
func (c *Config) Validate() error {
	if c == nil {
		return nil
	}
	if p := strings.TrimSpace(c.Path); p != "" {
		if strings.ContainsAny(p, " \t\r\n") {
			return errors.New("请求路径不能包含空白或换行")
		}
		if strings.Contains(p, "://") || strings.HasPrefix(p, "//") {
			u, err := url.Parse(p)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return errors.New("请求路径的完整 URL 必须是 http(s)://host/...")
			}
			if err := httpguard.ValidateURL(p, httpguard.DefaultOptions()); err != nil {
				return err
			}
		} else if strings.HasPrefix(p, "//") {
			return errors.New("请求路径应为相对路径（如 /v1/audio/speech）或完整 http(s) URL")
		}
	}
	if m := strings.TrimSpace(c.Method); m != "" && !allowedMethods[strings.ToUpper(m)] {
		return errors.New("method 仅支持 POST / PUT / PATCH / GET")
	}
	switch strings.ToLower(strings.TrimSpace(c.RequestFormat)) {
	case "", FormatJSON, FormatMultipart:
	default:
		return errors.New("requestFormat 仅支持 json 或 multipart")
	}
	switch strings.ToLower(strings.TrimSpace(c.ResponseType)) {
	case "", ResponseBinary, ResponseJSONBase64, ResponseJSONURL, ResponseJSONText:
	default:
		return errors.New("responseType 仅支持 binary / json_base64 / json_url / json_text")
	}
	if c.TimeoutSeconds < 0 || c.TimeoutSeconds > 300 {
		return errors.New("timeoutSeconds 需在 1-300 秒之间")
	}
	if f := strings.TrimSpace(c.FileField); f != "" && !fieldNameRe.MatchString(f) {
		return fmt.Errorf("fileField %q 只能包含字母、数字、下划线、点和连字符", f)
	}
	if p := strings.TrimSpace(c.ResponsePath); p != "" {
		if _, err := splitJSONPath(p); err != nil {
			return err
		}
	}
	for k, v := range c.Headers {
		if !headerNameRe.MatchString(strings.TrimSpace(k)) {
			return fmt.Errorf("请求头名称非法: %q", k)
		}
		if strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("请求头 %s 的值不能包含换行", k)
		}
	}
	if tpl := strings.TrimSpace(c.RequestTemplate); tpl != "" {
		if len(tpl) > maxTemplateBytes {
			return errors.New("请求体模板过大（超过 64 KiB）")
		}
		if _, err := parseTemplateObject(tpl); err != nil {
			return err
		}
	}
	if h := strings.TrimSpace(c.AuthHeader); h != "" && !headerNameRe.MatchString(h) {
		return fmt.Errorf("authHeader 名称非法: %q", h)
	}
	if strings.ContainsAny(c.AuthPrefix, "\r\n") {
		return errors.New("authPrefix 不能包含换行")
	}
	if err := c.validateClone(); err != nil {
		return err
	}
	return nil
}

func (c *Config) validateClone() error {
	hasAnyClone := c.ClonePath != "" || c.CloneMethod != "" || c.CloneRequestTemplate != "" ||
		c.CloneFileField != "" || c.CloneResponsePath != ""
	if !hasAnyClone {
		return nil
	}
	if strings.TrimSpace(c.ClonePath) == "" {
		return errors.New("填写克隆相关字段时必须同时填写 clonePath")
	}
	if p := strings.TrimSpace(c.ClonePath); p != "" {
		if strings.ContainsAny(p, " \t\r\n") {
			return errors.New("克隆请求路径不能包含空白或换行")
		}
		if strings.Contains(p, "://") || strings.HasPrefix(p, "//") {
			u, err := url.Parse(p)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return errors.New("克隆请求路径的完整 URL 必须是 http(s)://host/...")
			}
			if err := httpguard.ValidateURL(p, httpguard.DefaultOptions()); err != nil {
				return err
			}
		}
	}
	switch strings.ToUpper(strings.TrimSpace(c.CloneMethod)) {
	case "", http.MethodPost, http.MethodPut, http.MethodPatch:
	default:
		return errors.New("cloneMethod 仅支持 POST / PUT / PATCH")
	}
	if f := strings.TrimSpace(c.CloneFileField); f != "" && !fieldNameRe.MatchString(f) {
		return fmt.Errorf("cloneFileField %q 只能包含字母、数字、下划线、点和连字符", f)
	}
	if tpl := strings.TrimSpace(c.CloneRequestTemplate); tpl != "" {
		if len(tpl) > maxTemplateBytes {
			return errors.New("克隆请求模板过大（超过 64 KiB）")
		}
		if _, err := parseTemplateObject(tpl); err != nil {
			return err
		}
	}
	if p := strings.TrimSpace(c.CloneResponsePath); p != "" {
		if _, err := splitJSONPath(p); err != nil {
			return err
		}
	}
	return nil
}

// ValidateTemplate 校验请求体模板是合法 JSON 对象，且占位符都在 allowed 范围内。
func ValidateTemplate(template string, allowed ...string) error {
	tpl := strings.TrimSpace(template)
	if tpl == "" {
		return errors.New("请求体模板不能为空")
	}
	if _, err := parseTemplateObject(tpl); err != nil {
		return err
	}
	allowedSet := make(map[string]bool, len(allowed))
	for _, name := range allowed {
		allowedSet[name] = true
	}
	for _, m := range placeholderRe.FindAllStringSubmatch(tpl, -1) {
		name := m[1]
		if allowedSet[name] {
			continue
		}
		if len(allowed) == 0 {
			return fmt.Errorf("请求体模板包含未知占位符 {{%s}}", name)
		}
		return fmt.Errorf("请求体模板占位符 {{%s}} 不受支持（可用：%s）", name, strings.Join(allowed, "、"))
	}
	return nil
}

// Render 用 vars 渲染 JSON 对象模板，返回重新编码后的 JSON 字节。
func Render(template string, vars map[string]any) ([]byte, error) {
	obj, err := parseTemplateObject(strings.TrimSpace(template))
	if err != nil {
		return nil, err
	}
	rendered, err := renderValue(obj, vars)
	if err != nil {
		return nil, err
	}
	return json.Marshal(rendered)
}

// RenderFields 把模板渲染为有序表单字段（multipart 上传等场景使用）。
// 返回字段按名称排序，值为原始字符串；占位符整段替换时数字/布尔按字面量输出。
func RenderFields(template string, vars map[string]any) ([]Field, error) {
	raw, err := Render(template, vars)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, fmt.Errorf("custom_http form template decode: %w", err)
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Field, 0, len(keys))
	for _, k := range keys {
		switch v := obj[k].(type) {
		case nil:
			continue
		case string:
			out = append(out, Field{Key: k, Value: v})
		case json.Number:
			out = append(out, Field{Key: k, Value: v.String()})
		case bool:
			out = append(out, Field{Key: k, Value: strconv.FormatBool(v)})
		default:
			b, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			out = append(out, Field{Key: k, Value: string(b)})
		}
	}
	return out, nil
}

func parseTemplateObject(tpl string) (map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(tpl))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("请求体模板不是合法 JSON: %w", err)
	}
	if dec.More() {
		return nil, errors.New("请求体模板只能包含一个 JSON 对象")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("请求体模板只能包含一个 JSON 对象")
	}
	obj, ok := root.(map[string]any)
	if !ok {
		return nil, errors.New("请求体模板必须是 JSON 对象")
	}
	return obj, nil
}

func renderValue(v any, vars map[string]any) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		for k, item := range x {
			r, err := renderValue(item, vars)
			if err != nil {
				return nil, err
			}
			x[k] = r
		}
		return x, nil
	case []any:
		for i, item := range x {
			r, err := renderValue(item, vars)
			if err != nil {
				return nil, err
			}
			x[i] = r
		}
		return x, nil
	case string:
		if loc := placeholderRe.FindStringSubmatchIndex(x); loc != nil && loc[0] == 0 && loc[1] == len(x) {
			name := x[loc[2]:loc[3]]
			val, ok := vars[name]
			if !ok {
				return nil, fmt.Errorf("请求体模板包含未知占位符 {{%s}}", name)
			}
			return normalizeVar(val), nil
		}
		var firstErr error
		out := placeholderRe.ReplaceAllStringFunc(x, func(m string) string {
			if firstErr != nil {
				return m
			}
			sub := placeholderRe.FindStringSubmatch(m)
			val, ok := vars[sub[1]]
			if !ok {
				firstErr = fmt.Errorf("请求体模板包含未知占位符 {{%s}}", sub[1])
				return m
			}
			return stringifyVar(val)
		})
		if firstErr != nil {
			return nil, firstErr
		}
		return out, nil
	default:
		return v, nil
	}
}

func normalizeVar(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string, bool, int, int64, float64, json.Number:
		return x
	case int32:
		return int64(x)
	case float32:
		return float64(x)
	default:
		return fmt.Sprint(x)
	}
}

func stringifyVar(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	default:
		return fmt.Sprint(x)
	}
}

// ResolveURL 把 BaseURL 与请求路径（或完整 URL）拼成最终请求地址。
func ResolveURL(baseURL, path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("custom_http: request path is required")
	}
	if strings.Contains(path, "://") || strings.HasPrefix(path, "//") {
		u, err := url.Parse(path)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "", errors.New("custom_http: request url must be http(s)://host/...")
		}
		return u.String(), nil
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	bu, err := url.Parse(base)
	if err != nil || (bu.Scheme != "http" && bu.Scheme != "https") || bu.Host == "" {
		return "", errors.New("custom_http: base url must be http(s)://host")
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	// 用户常把 BaseURL 写成 https://host/v1；此时模板路径仍以 /v1/ 开头，
	// 直接相拼会得到 /v1/v1/...。只在两边都带 /v1 时去掉重复前缀。
	if strings.HasSuffix(base, "/v1") && strings.HasPrefix(path, "/v1/") {
		path = strings.TrimPrefix(path, "/v1")
	}
	return base + path, nil
}

// ResolveReference 把响应里返回的地址（可能是相对路径）解析为绝对 URL。
func ResolveReference(baseURL, target string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", errors.New("custom_http: empty reference url")
	}
	if strings.Contains(target, "://") || strings.HasPrefix(target, "//") {
		u, err := url.Parse(target)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "", errors.New("custom_http: reference url must be http(s)://host/...")
		}
		return u.String(), nil
	}
	base := strings.TrimSpace(baseURL)
	if base == "" {
		return "", errors.New("custom_http: base url is required")
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	bu, err := url.Parse(base)
	if err != nil || (bu.Scheme != "http" && bu.Scheme != "https") || bu.Host == "" {
		return "", errors.New("custom_http: base url must be http(s)://host")
	}
	ru, err := url.Parse(target)
	if err != nil {
		return "", fmt.Errorf("custom_http: invalid reference url: %w", err)
	}
	resolved := bu.ResolveReference(ru)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return "", errors.New("custom_http: reference url must use http(s)")
	}
	return resolved.String(), nil
}

// splitJSONPath 把点分隔路径拆为段，支持 `a.b[0].c` / `a.0.c`。
func splitJSONPath(path string) ([]string, error) {
	p := strings.TrimSpace(path)
	p = strings.TrimPrefix(p, "$.")
	p = strings.TrimPrefix(p, "$")
	if p == "" {
		return nil, nil
	}
	var segs []string
	for _, part := range strings.Split(p, ".") {
		if part == "" {
			return nil, fmt.Errorf("响应字段路径 %q 不能包含空段", path)
		}
		if strings.ContainsAny(part, " \t\r\n") {
			return nil, fmt.Errorf("响应字段路径 %q 不能包含空白", path)
		}
		for {
			open := strings.IndexByte(part, '[')
			closeIdx := strings.IndexByte(part, ']')
			if open < 0 {
				if closeIdx >= 0 {
					return nil, fmt.Errorf("响应字段路径 %q 的方括号不匹配", path)
				}
				segs = append(segs, part)
				break
			}
			if closeIdx < 0 || closeIdx < open {
				return nil, fmt.Errorf("响应字段路径 %q 的方括号不匹配", path)
			}
			name := part[:open]
			if name != "" {
				segs = append(segs, name)
			}
			idx := part[open+1 : closeIdx]
			if idx == "" {
				return nil, fmt.Errorf("响应字段路径 %q 的数组下标为空", path)
			}
			if _, err := strconv.Atoi(idx); err != nil {
				return nil, fmt.Errorf("响应字段路径 %q 的数组下标必须是数字", path)
			}
			segs = append(segs, idx)
			part = part[closeIdx+1:]
			if part == "" {
				break
			}
			if !strings.HasPrefix(part, "[") {
				return nil, fmt.Errorf("响应字段路径 %q 的方括号后不能再跟字符", path)
			}
		}
	}
	if len(segs) == 0 {
		return nil, fmt.Errorf("响应字段路径 %q 为空", path)
	}
	return segs, nil
}

// Lookup 按字段路径从 JSON 响应体提取值。
func Lookup(body []byte, path string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("custom_http: response is not valid JSON: %w", err)
	}
	segs, err := splitJSONPath(path)
	if err != nil {
		return nil, err
	}
	if len(segs) == 0 {
		return root, nil
	}
	cur := root
	traversed := make([]string, 0, len(segs))
	for _, seg := range segs {
		traversed = append(traversed, seg)
		switch node := cur.(type) {
		case map[string]any:
			v, ok := node[seg]
			if !ok {
				return nil, fmt.Errorf("custom_http: response field %q not found at %q", seg, strings.Join(traversed, "."))
			}
			cur = v
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil {
				return nil, fmt.Errorf("custom_http: response field %q is an array, need index at %q", seg, strings.Join(traversed, "."))
			}
			if idx < 0 || idx >= len(node) {
				return nil, fmt.Errorf("custom_http: array index %d out of range at %q", idx, strings.Join(traversed, "."))
			}
			cur = node[idx]
		default:
			return nil, fmt.Errorf("custom_http: cannot descend into %q at %q", seg, strings.Join(traversed[:len(traversed)-1], "."))
		}
	}
	return cur, nil
}

// StringAt 从 JSON 响应体提取字符串字段。
func StringAt(body []byte, path string) (string, error) {
	v, err := Lookup(body, path)
	if err != nil {
		return "", err
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("custom_http: response field %q must be a string, got %T", path, v)
	}
	return s, nil
}

// Base64At 从 JSON 响应体提取 Base64 字符串并解码为字节（支持 data URI 前缀）。
func Base64At(body []byte, path string) ([]byte, error) {
	s, err := StringAt(body, path)
	if err != nil {
		return nil, err
	}
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "data:") {
		if comma := strings.IndexByte(s, ','); comma >= 0 {
			s = s[comma+1:]
		}
	}
	s = strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, s)
	if s == "" {
		return nil, fmt.Errorf("custom_http: response field %q is empty base64", path)
	}
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		if raw, rawErr := base64.RawStdEncoding.DecodeString(s); rawErr == nil {
			return raw, nil
		}
		return nil, fmt.Errorf("custom_http: decode base64 field %q: %w", path, err)
	}
	return data, nil
}

// URLAt 从 JSON 响应体提取 URL 字符串。
func URLAt(body []byte, path string) (string, error) {
	s, err := StringAt(body, path)
	if err != nil {
		return "", err
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("custom_http: response field %q is an empty url", path)
	}
	return s, nil
}
