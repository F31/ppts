package api

import (
	"net/url"
	"strings"
)

// NormalizePublicBaseURL 校验并规范化邮件链接基址：必须是合法 http/https 绝对地址、
// 不含用户信息与 query/fragment。非法或空返回 ""。
func NormalizePublicBaseURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return strings.TrimRight(u.String(), "/")
}
