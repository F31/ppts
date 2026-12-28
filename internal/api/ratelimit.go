package api

import (
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/F31/ppts/internal/config"
)

// 认证端点的限流与登录失败锁定（P2-B1）。
//
// 计数后端可替换（见 ratelimit_shared.go）：多副本下走共享存储，共享存储不可用时
// 退回进程内计数并置 ppts_ratelimit_degraded=1。这是刻意的分层 —— 限流绝不能因为
// 存储故障而变成"不限流"，也不能在存储故障时装作一切正常。
//
// 账号维度的连续失败计数与锁定复用 sharedLimiter 后端（PG 共享计数 + 进程内降级），
// 登录成功后通过 Reset 原子清零；多副本部署下不再按副本数放大尝试次数。
// 修改密码当前密码错误同样按用户维度限流，防止劫持会话后暴力试密码。

// authLimits 汇总各认证端点的限流器。
type authLimits struct {
	register  *sharedLimiter
	login     *sharedLimiter
	forgot    *sharedLimiter
	resend    *sharedLimiter
	loginFail *sharedLimiter
	changePwd *sharedLimiter
}

// newAuthLimits 按环境可覆盖的档位构建（默认值见下）。
func newAuthLimits(cfg authRateConfig, backend limiterBackend) *authLimits {
	return &authLimits{
		register:  newSharedLimiter(backend, "auth.register", time.Hour, cfg.registerPerHour),
		login:     newSharedLimiter(backend, "auth.login", 15*time.Minute, cfg.loginPer15Min),
		forgot:    newSharedLimiter(backend, "auth.forgot", time.Hour, cfg.forgotPerHour),
		resend:    newSharedLimiter(backend, "auth.resend", time.Hour, cfg.resendPerHour),
		loginFail: newSharedLimiter(backend, "auth.login_fail", 15*time.Minute, cfg.loginFailMax),
		changePwd: newSharedLimiter(backend, "auth.change_password", 15*time.Minute, 10),
	}
}

type authRateConfig struct {
	registerPerHour int
	loginPer15Min   int
	forgotPerHour   int
	resendPerHour   int
	loginFailMax    int
	loginLockFor    time.Duration
}

// 认证端点的限流默认值。集中命名而不是散在结构体字面量里：这些数字要能被
// 运维对着告警阈值讨论，写成一堆匿名字面量时没人说得清「30」是每刻钟还是每分。
const (
	defaultRegisterPerHour = 60
	defaultLoginPer15Min   = 30
	defaultForgotPerHour   = 5
	defaultResendPerHour   = 5
	defaultLoginFailMax    = 5
	defaultLoginLockFor    = 15 * time.Minute
)

func defaultAuthRateConfig() authRateConfig {
	// 只有注册速率开放覆盖：它是唯一会因活动/压测而被临时调高的档位，
	// 其余几档改动属于安全策略变更，应当走代码评审而不是环境变量。
	registerPerHour := config.Int("PPTS_AUTH_REGISTER_PER_HOUR", defaultRegisterPerHour)
	if registerPerHour <= 0 {
		registerPerHour = defaultRegisterPerHour
	}
	return authRateConfig{
		registerPerHour: registerPerHour,
		loginPer15Min:   defaultLoginPer15Min,
		forgotPerHour:   defaultForgotPerHour,
		resendPerHour:   defaultResendPerHour,
		loginFailMax:    defaultLoginFailMax,
		loginLockFor:    defaultLoginLockFor,
	}
}

// clientIP 取客户端 IP：信任代理时优先 X-Forwarded-For 首个地址（PPTS_TRUST_PROXY=true）。
func clientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			if i := strings.IndexByte(xff, ','); i >= 0 {
				return strings.TrimSpace(xff[:i])
			}
			return strings.TrimSpace(xff)
		}
		if rip := r.Header.Get("X-Real-IP"); rip != "" {
			return strings.TrimSpace(rip)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
