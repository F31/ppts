package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/F31/ppts/internal/audit"
	"github.com/F31/ppts/internal/config"
	"github.com/F31/ppts/internal/mail"
	"github.com/F31/ppts/internal/observability"
	"github.com/F31/ppts/internal/usage"
)

// authDeps 是认证路由的依赖集合。
type authDeps struct {
	pool       *pgxpool.Pool
	store      *authStore
	jwtSecret  string
	pepper     string
	mailer     mail.Sender
	baseURL    string // 邮件链接基址（PPTS_PUBLIC_BASE_URL）；空则按请求推导
	limits     *authLimits
	trustProxy bool
	// requireEmailVerified 为 true 时，未验证邮箱的账号登录被拒（默认 false，软提示）。
	requireEmailVerified bool
	logger               *log.Logger
	dummy                string
	// settings 为第二批注册治理/运营商配置。
	settings authSettings
	// quota 用于注册时发放默认免费额度；nil 时跳过。
	quota usage.Store
	audit audit.Recorder
	// senderForTenant 按租户解析发件箱（DB 配置→平台默认→ErrNotFound），供认证邮件使用；
	// 未命中时回退 d.mailer（env/log）。
	senderForTenant func(ctx context.Context, tenantID string) (mail.Sender, error)
}

func (d *authDeps) recordAuth(r *http.Request, tenantID, userID, action string, meta map[string]any) {
	if d.audit == nil || tenantID == "" {
		return
	}
	ctx := audit.WithClientIP(r.Context(), d.ip(r))
	_ = d.audit.Record(ctx, audit.Event{TenantID: tenantID, ActorUser: userID, Action: action, ResourceType: "auth", ResourceID: userID, Metadata: meta})
}

// registerAuthRoutes 挂载邮箱/手机自助注册、登录、验证、重置、登出端点。
// 所有写端点均带 IP 限流；登录另有账号失败锁定。
func registerAuthRoutes(mux *http.ServeMux, d *authDeps) {
	mux.HandleFunc("POST /auth/register", d.handleRegister)
	mux.HandleFunc("POST /auth/email-login", d.handleLogin)
	mux.HandleFunc("POST /auth/logout", d.handleLogout)
	mux.HandleFunc("POST /auth/verify-email", d.handleVerifyEmail)
	mux.HandleFunc("POST /auth/resend-verification", d.handleResendVerification)
	mux.HandleFunc("POST /auth/forgot-password", d.handleForgotPassword)
	mux.HandleFunc("POST /auth/reset-password", d.handleResetPassword)
	mux.HandleFunc("GET /auth/config", d.handleAuthConfig)
}

// ---------------------------------------------------------------------------
// 通用工具
// ---------------------------------------------------------------------------

func (d *authDeps) ip(r *http.Request) string { return clientIP(r, d.trustProxy) }

func (d *authDeps) tooMany(w http.ResponseWriter) {
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"code": "rate_limited", "message": "too many attempts, please try again later",
	})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	return dec.Decode(dst)
}

// setSessionCookie 写入 HttpOnly 会话 Cookie。Secure 标志在 HTTPS（或可信代理声明的
// X-Forwarded-Proto=https）时置位；SameSite=Lax 兼容 OAuth 回跳。
func (d *authDeps) setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   requestIsHTTPS(r, d.trustProxy),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(jwtTTL.Seconds()),
	})
}

func (d *authDeps) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   requestIsHTTPS(r, d.trustProxy),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func requestIsHTTPS(r *http.Request, trustProxy bool) bool {
	if r.TLS != nil {
		return true
	}
	if trustProxy {
		if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
			return strings.EqualFold(strings.TrimSpace(proto), "https")
		}
	}
	return config.Bool("PPTS_COOKIE_SECURE", false)
}

// publicBase 只返回可信的邮件链接基址：优先显式配置的 PPTS_PUBLIC_BASE_URL；
// 默认绝不使用可被攻击者伪造的请求 Host 拼接重置/验证链接（防 Host 头污染）。
func (d *authDeps) publicBase(r *http.Request) string {
	if base := NormalizePublicBaseURL(d.baseURL); base != "" {
		return base
	}
	// 显式本地开发旁路；生产必须保持关闭。
	if config.Bool("PPTS_AUTH_ALLOW_HOST_BASE_URL", false) {
		scheme := "http"
		if requestIsHTTPS(r, d.trustProxy) {
			scheme = "https"
		}
		return scheme + "://" + r.Host
	}
	return ""
}

// mailerFor 解析该租户实际使用的发件箱：优先数据库配置（租户→平台默认），
// 未配置时回退进程级 env/log mailer（可能为 nil）。
func (d *authDeps) mailerFor(ctx context.Context, tenantID string) mail.Sender {
	if d.senderForTenant != nil {
		if s, err := d.senderForTenant(ctx, tenantID); err == nil && s != nil {
			return s
		}
	}
	return d.mailer
}

func (d *authDeps) sendVerifyEmail(ctx context.Context, tenantID, to, token, base string) {
	base = NormalizePublicBaseURL(base)
	if base == "" {
		sender := d.mailerFor(ctx, tenantID)
		if sender != nil {
			if d.logger != nil {
				d.logger.Printf("auth: PPTS_PUBLIC_BASE_URL is not configured/valid; refusing to send verify email (to=%s)", to)
			}
			return
		}
		if d.logger != nil {
			if config.Bool("PPTS_AUTH_DEV_LOG_LINKS", false) {
				d.logger.Printf("auth: mailer not configured; dev verify link: /verify-email?token=%s", token)
			} else {
				d.logger.Printf("auth: mailer and PPTS_PUBLIC_BASE_URL not configured; verify email skipped (enable PPTS_AUTH_DEV_LOG_LINKS only for local dev)")
			}
		}
		return
	}
	sender := d.mailerFor(ctx, tenantID)
	if sender == nil || to == "" {
		if d.logger != nil {
			if config.Bool("PPTS_AUTH_DEV_LOG_LINKS", false) {
				d.logger.Printf("auth: mailer not configured; dev verification link: %s/verify-email?token=%s", base, token)
			} else {
				d.logger.Printf("auth: mailer not configured; verification link suppressed (to=%s; set PPTS_AUTH_DEV_LOG_LINKS=true only for local dev)", to)
			}
		}
		return
	}
	link := base + "/verify-email?token=" + token
	msg := mail.Message{
		To:      to,
		Subject: "验证你的 PPTS 账号邮箱",
		Text:    "欢迎使用 PPTS。请点击下面的链接完成邮箱验证（48 小时内有效）：\n\n" + link + "\n\n如果这不是你本人的操作，请忽略本邮件。",
	}
	if err := sender.Send(ctx, msg); err != nil && d.logger != nil {
		d.logger.Printf("auth: send verify email to %s failed: %v", to, err)
	}
}

func (d *authDeps) sendResetEmail(ctx context.Context, tenantID, to, token, base string) {
	base = NormalizePublicBaseURL(base)
	sender := d.mailerFor(ctx, tenantID)
	if base == "" {
		if sender != nil {
			if d.logger != nil {
				d.logger.Printf("auth: PPTS_PUBLIC_BASE_URL is not configured/valid; refusing to send password reset email (to=%s)", to)
			}
			return
		}
		if d.logger != nil {
			if config.Bool("PPTS_AUTH_DEV_LOG_LINKS", false) {
				d.logger.Printf("auth: mailer not configured; dev reset token path: /reset-password?token=%s", token)
			} else {
				d.logger.Printf("auth: mailer and PPTS_PUBLIC_BASE_URL not configured; password reset email skipped")
			}
		}
		return
	}
	if sender == nil || to == "" {
		if d.logger != nil {
			if config.Bool("PPTS_AUTH_DEV_LOG_LINKS", false) {
				d.logger.Printf("auth: mailer not configured; dev password reset link: %s/reset-password?token=%s", base, token)
			} else {
				d.logger.Printf("auth: mailer not configured; reset link suppressed (to=%s; set PPTS_AUTH_DEV_LOG_LINKS=true only for local dev)", to)
			}
		}
		return
	}
	link := base + "/reset-password?token=" + token
	msg := mail.Message{
		To:      to,
		Subject: "重置你的 PPTS 账号密码",
		Text:    "我们收到了重置密码的请求。请点击下面的链接设置新密码（1 小时内有效）：\n\n" + link + "\n\n如果这不是你本人的操作，请忽略本邮件，你的密码不会改变。",
	}
	if err := sender.Send(ctx, msg); err != nil && d.logger != nil {
		d.logger.Printf("auth: send reset email to %s failed: %v", to, err)
	}
}

// ---------------------------------------------------------------------------
// 注册
// ---------------------------------------------------------------------------

// Registration uses fixed UTC-aligned windows in both shared and memory backends.
func registrationLimited(w http.ResponseWriter, window time.Duration, code string) {
	now := time.Now()
	seconds := int64((bucketStart(now, window).Add(window).Sub(now) + time.Second - 1) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"code": code, "message": "registration limit reached; retry after the indicated wait",
		"retry_after_seconds": seconds,
	})
}

func (d *authDeps) handleRegister(w http.ResponseWriter, r *http.Request) {
	if !d.settings.registrationEnabled {
		observability.AuthEvent("register_disabled")
		writeJSON(w, http.StatusForbidden, map[string]any{"code": "registration_disabled", "message": "registration is currently disabled"})
		return
	}
	ip := d.ip(r)
	hourAllowed := d.limits.register.allow(r.Context(), ip)
	dailyBlocked := false
	if d.settings.registerDailyPerIP > 0 {
		var err error
		dailyBlocked, err = registrationDailyBlocked(r.Context(), d.pool, ip, d.settings.registerDailyPerIP, time.Now())
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"code": "unavailable", "message": "registration limit service unavailable"})
			return
		}
	}
	if !hourAllowed || dailyBlocked {
		window, code := registrationLimitWindow(dailyBlocked)
		registrationLimited(w, window, code)
		return
	}
	var body struct {
		Account     string `json:"account"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		AccountType string `json:"account_type"`
		OrgName     string `json:"org_name"`
		InviteCode  string `json:"invite_code"`
		Username    string `json:"username"`
		FullName    string `json:"full_name"`
		Gender      string `json:"gender"`
		BirthDate   string `json:"birth_date"`
		Phone       string `json:"phone"`
	}
	if err := decodeJSON(r, &body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if d.settings.inviteCode != "" && strings.TrimSpace(body.InviteCode) != d.settings.inviteCode {
		observability.AuthEvent("register_invalid_invite")
		writeJSON(w, http.StatusForbidden, map[string]any{"code": "invalid_invite_code", "message": "invalid invite code"})
		return
	}
	rawAccount := body.Account
	if strings.TrimSpace(rawAccount) == "" {
		rawAccount = body.Email
	}
	acct, err := classifyAccount(rawAccount)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_account", "message": "invalid email or phone number"})
		return
	}
	if err := validatePassword(body.Password, accountLocalPart(acct)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "weak_password", "message": err.Error()})
		return
	}
	accountType := strings.TrimSpace(body.AccountType)
	if accountType != accountTypePersonal && accountType != accountTypeOrganization {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_account_type", "message": "account_type must be personal or organization"})
		return
	}
	tenantName := defaultPersonalTenantName(acct.String())
	if accountType == accountTypeOrganization {
		if err := validateOrgName(strings.TrimSpace(body.OrgName)); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_org_name", "message": err.Error()})
			return
		}
		tenantName = strings.TrimSpace(body.OrgName)
	}
	if d.jwtSecret == "" {
		http.Error(w, "email registration is not enabled", http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()

	exists, err := d.store.accountExists(ctx, acct)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if exists {
		observability.AuthEvent("register_conflict")
		writeJSON(w, http.StatusConflict, map[string]any{"code": "registration_failed", "message": "registration failed"})
		return
	}

	hash, err := hashPassword(body.Password, d.pepper)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	tenantID := uuid.New().String()
	userID := uuid.New().String()
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	// Reserve the success slot in the account-creation transaction: failures
	// roll it back, including concurrent attempts exceeding the daily limit.
	if d.settings.registerDailyPerIP > 0 {
		allowed, err := reserveRegistrationSuccess(ctx, tx, ip, d.settings.registerDailyPerIP, time.Now())
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		if !allowed {
			registrationLimited(w, 24*time.Hour, "registration_daily_limited")
			return
		}
	}

	if _, err := tx.Exec(ctx, `INSERT INTO tenants(id, name, status, type) VALUES($1,$2,'active',$3)`, tenantID, tenantName, accountType); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	var emailArg, phoneArg *string
	if acct.Kind == accountKindEmail {
		emailArg = &acct.Email
	} else {
		phoneArg = &acct.Phone
	}
	if _, err := tx.Exec(ctx, `INSERT INTO users(id, email, phone) VALUES($1,$2,$3)`, userID, emailArg, phoneArg); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	profilePhone := body.Phone
	if acct.Kind == accountKindPhone {
		profilePhone = acct.Phone
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO user_profiles (user_id, username, full_name, gender, birth_date, phone)
		 VALUES ($1, NULLIF($2, ''), NULLIF($3, ''), NULLIF($4, ''), NULLIF($5, '')::date, NULLIF($6, ''))
		 ON CONFLICT (user_id) DO NOTHING`,
		userID, body.Username, body.FullName, body.Gender, body.BirthDate, profilePhone); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if _, err := tx.Exec(ctx, `INSERT INTO tenant_members(tenant_id, user_id, role) VALUES($1,$2,'owner')`, tenantID, userID); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO credentials(tenant_id, user_id, email, phone, password_hash, algo) VALUES($1,$2,$3,$4,$5,'bcrypt')`,
		tenantID, userID, emailArg, phoneArg, hash); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := tx.Commit(context.Background()); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// 邮箱账号：签发验证令牌并发信（发信失败不影响注册成功，用户可稍后重发）。
	if acct.Kind == accountKindEmail {
		if token, err := d.store.issueToken(ctx, userID, purposeEmailVerify, emailVerifyTTL); err == nil {
			d.sendVerifyEmail(ctx, tenantID, acct.Email, token, d.publicBase(r))
		} else if d.logger != nil {
			d.logger.Printf("auth: issue verify token for %s failed: %v", userID, err)
		}
	}

	// 发放默认免费额度（防滥用同时给新账号可用空间）；失败不影响注册成功。
	if d.quota != nil && d.settings.defaultGenSeconds > 0 {
		if err := d.quota.SetLimit(ctx, tenantID, usage.KindGenSeconds, d.settings.defaultGenSeconds, d.settings.priceVersion); err != nil && d.logger != nil {
			d.logger.Printf("auth: grant default quota for tenant %s failed: %v", tenantID, err)
		}
	}

	observability.AuthEvent("register_success")
	d.recordAuth(r, tenantID, userID, "auth.register", map[string]any{"account": acct.String(), "account_kind": accountKindName(acct.Kind), "tenant_type": accountType})
	token, err := issueToken(tenantID, userID, 0, d.jwtSecret)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	d.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusCreated, map[string]any{
		"access_token":   token,
		"tenant_id":      tenantID,
		"tenant_name":    tenantName,
		"tenant_type":    accountType,
		"user_id":        userID,
		"account":        acct.String(),
		"account_kind":   accountKindName(acct.Kind),
		"email_verified": acct.Kind != accountKindEmail,
		"operator":       d.settings.isOperator(userID),
	})
}

func accountKindName(k accountKind) string {
	if k == accountKindPhone {
		return "phone"
	}
	return "email"
}

// ---------------------------------------------------------------------------
// 登录 / 登出
// ---------------------------------------------------------------------------

func (d *authDeps) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !d.limits.login.allow(r.Context(), d.ip(r)) {
		d.tooMany(w)
		return
	}
	var body struct {
		Account  string `json:"account"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	raw := body.Account
	if strings.TrimSpace(raw) == "" {
		raw = body.Email
	}
	acct, err := classifyAccount(raw)
	if err != nil {
		http.Error(w, "invalid account", http.StatusBadRequest)
		return
	}
	if d.jwtSecret == "" {
		http.Error(w, "email authentication is not enabled", http.StatusServiceUnavailable)
		return
	}
	key := acct.String()
	ctx := r.Context()
	row, err := d.store.lookupLogin(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		_ = verifyPassword(d.dummy, body.Password, d.pepper)
		if !d.limits.loginFail.allow(ctx, key) {
			observability.AuthEvent("login_locked")
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"code": "account_locked", "message": "too many failed attempts, please try again later",
			})
			return
		}
		observability.AuthEvent("login_failure")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"code": "invalid_credentials", "message": "invalid account or password"})
		return
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !verifyPassword(row.Hash, body.Password, d.pepper) {
		if !d.limits.loginFail.allow(ctx, key) {
			observability.AuthEvent("login_locked")
			writeJSON(w, http.StatusTooManyRequests, map[string]any{
				"code": "account_locked", "message": "too many failed attempts, please try again later",
			})
			return
		}
		observability.AuthEvent("login_failure")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"code": "invalid_credentials", "message": "invalid account or password"})
		return
	}
	if row.userAccount.Status != "active" {
		writeJSON(w, http.StatusForbidden, map[string]any{"code": "account_disabled", "message": "account is disabled"})
		return
	}
	emailVerified := row.userAccount.EmailVerified
	isEmailAccount := row.userAccount.Email != ""
	if isEmailAccount && !emailVerified && d.requireEmailVerified {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"code": "email_unverified", "message": "please verify your email before signing in",
		})
		return
	}
	resetSharedLimiter(ctx, d.limits.loginFail, key)
	observability.AuthEvent("login_success")
	d.recordAuth(r, row.TenantID, row.UserID, "auth.login", map[string]any{"account": key, "account_kind": accountKindName(acct.Kind)})

	token, err := issueToken(row.TenantID, row.UserID, row.userAccount.TokenVersion, d.jwtSecret)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	d.setSessionCookie(w, r, token)
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token":   token,
		"tenant_id":      row.TenantID,
		"tenant_name":    row.TenantName,
		"tenant_type":    row.TenantType,
		"user_id":        row.UserID,
		"account":        key,
		"account_kind":   accountKindName(acct.Kind),
		"email_verified": !isEmailAccount || emailVerified,
		"operator":       d.settings.isOperator(row.UserID),
	})
}

func (d *authDeps) handleLogout(w http.ResponseWriter, r *http.Request) {
	if prin, ok := PrincipalFromContext(r.Context()); ok {
		d.recordAuth(r, prin.TenantID, prin.UserID, "auth.logout", nil)
	}
	// 无状态 JWT：清除 Cookie 即登出当前会话。全端登出/改密通过提升 token_version 实现。
	d.clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// handleChangePassword 修改当前登录账号的密码（需已认证）。
// 校验当前密码 → 校验新密码强度 → 更新哈希 → 提升会话代次（其他设备/会话立即失效）
// → 为当前会话签发新令牌保持登录。
func (d *authDeps) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	prin, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, `{"code":"unauthenticated","message":"missing principal"}`, http.StatusUnauthorized)
		return
	}
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if d.jwtSecret == "" {
		http.Error(w, "email authentication is not enabled", http.StatusServiceUnavailable)
		return
	}
	ctx := r.Context()
	if d.limits != nil && d.limits.changePwd != nil && !d.limits.changePwd.allow(ctx, prin.UserID) {
		d.tooMany(w)
		return
	}
	u, err := d.store.userByID(ctx, prin.UserID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	account := u.Email
	if account == "" {
		account = u.Phone
	}
	if account == "" {
		// OIDC/开发等无本地凭据账号：没有可修改的本地密码。
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "no_local_credential", "message": "this account has no local password"})
		return
	}
	row, err := d.store.lookupLogin(ctx, account)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"code": "no_local_credential", "message": "this account has no local password"})
			return
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !verifyPassword(row.Hash, body.CurrentPassword, d.pepper) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_current_password", "message": "current password is incorrect"})
		return
	}
	local := account
	if at := strings.IndexByte(local, '@'); at > 0 {
		local = local[:at]
	}
	if err := validatePassword(body.NewPassword, local); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "weak_password", "message": err.Error()})
		return
	}
	hash, err := hashPassword(body.NewPassword, d.pepper)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := d.store.updatePassword(ctx, prin.UserID, hash); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// 提升会话代次使此前所有 JWT（其他浏览器/设备）立即失效，再为当前会话签发新令牌。
	if err := d.store.bumpTokenVersion(ctx, prin.UserID); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	newVersion := row.userAccount.TokenVersion + 1
	token, err := issueToken(prin.TenantID, prin.UserID, newVersion, d.jwtSecret)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	d.setSessionCookie(w, r, token)
	if d.limits != nil && d.limits.changePwd != nil {
		resetSharedLimiter(ctx, d.limits.changePwd, prin.UserID)
	}
	observability.AuthEvent("password_changed")
	d.recordAuth(r, prin.TenantID, prin.UserID, "auth.password_change", nil)
	writeJSON(w, http.StatusOK, map[string]any{"changed": true})
}

// ---------------------------------------------------------------------------
// 邮箱验证
// ---------------------------------------------------------------------------

func (d *authDeps) handleVerifyEmail(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Token) == "" {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	userID, err := d.store.consumeToken(r.Context(), strings.TrimSpace(body.Token), purposeEmailVerify)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_token", "message": "verification link is invalid or expired"})
		return
	}
	if err := d.store.markEmailVerified(r.Context(), userID); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	observability.AuthEvent("verify_email")
	writeJSON(w, http.StatusOK, map[string]any{"email_verified": true})
}

func (d *authDeps) handleResendVerification(w http.ResponseWriter, r *http.Request) {
	if !d.limits.resend.allow(r.Context(), d.ip(r)) {
		d.tooMany(w)
		return
	}
	var body struct {
		Account string `json:"account"`
		Email   string `json:"email"`
	}
	if err := decodeJSON(r, &body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	raw := body.Account
	if strings.TrimSpace(raw) == "" {
		raw = body.Email
	}
	acct, err := classifyAccount(raw)
	if err != nil || acct.Kind != accountKindEmail {
		// 统一 200，不泄露账号是否存在（R-16）。
		writeJSON(w, http.StatusOK, map[string]any{"sent": true})
		return
	}
	ctx := r.Context()
	row, err := d.store.lookupLogin(ctx, acct.Email)
	if err == nil && !row.EmailVerified {
		if token, ierr := d.store.issueToken(ctx, row.UserID, purposeEmailVerify, emailVerifyTTL); ierr == nil {
			d.sendVerifyEmail(ctx, row.TenantID, acct.Email, token, d.publicBase(r))
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sent": true})
}

// ---------------------------------------------------------------------------
// 密码重置
// ---------------------------------------------------------------------------

func (d *authDeps) handleForgotPassword(w http.ResponseWriter, r *http.Request) {
	if !d.limits.forgot.allow(r.Context(), d.ip(r)) {
		d.tooMany(w)
		return
	}
	var body struct {
		Account string `json:"account"`
		Email   string `json:"email"`
	}
	if err := decodeJSON(r, &body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	raw := body.Account
	if strings.TrimSpace(raw) == "" {
		raw = body.Email
	}
	// 无论账号是否存在都返回相同响应（R-16 防枚举）。
	defer writeJSON(w, http.StatusOK, map[string]any{"sent": true})
	acct, err := classifyAccount(raw)
	if err != nil || acct.Kind != accountKindEmail {
		return // 手机号暂无短信通道，无法自助重置
	}
	ctx := r.Context()
	row, err := d.store.lookupLogin(ctx, acct.Email)
	if err != nil {
		return
	}
	if token, ierr := d.store.issueToken(ctx, row.UserID, purposePasswordReset, passwordResetTTL); ierr == nil {
		d.sendResetEmail(ctx, row.TenantID, acct.Email, token, d.publicBase(r))
	}
}

func (d *authDeps) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	if !d.limits.forgot.allow(r.Context(), d.ip(r)) {
		d.tooMany(w)
		return
	}
	var body struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil || strings.TrimSpace(body.Token) == "" {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	userID, err := d.store.consumeToken(ctx, strings.TrimSpace(body.Token), purposePasswordReset)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_token", "message": "reset link is invalid or expired"})
		return
	}
	u, err := d.store.userByID(ctx, userID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	local := u.Email
	if at := strings.IndexByte(local, '@'); at > 0 {
		local = local[:at]
	}
	if err := validatePassword(body.Password, local); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "weak_password", "message": err.Error()})
		return
	}
	hash, err := hashPassword(body.Password, d.pepper)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if err := d.store.updatePassword(ctx, userID, hash); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// 提升会话代次：重置后所有旧会话失效，需重新登录。
	_ = d.store.bumpTokenVersion(ctx, userID)
	d.clearSessionCookie(w, r)
	observability.AuthEvent("password_reset")
	writeJSON(w, http.StatusOK, map[string]any{"reset": true})
}

// ---------------------------------------------------------------------------
// 能力探测
// ---------------------------------------------------------------------------

func (d *authDeps) handleAuthConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"email_password":         d.jwtSecret != "",
		"mail_configured":        d.mailer != nil,
		"require_email_verified": d.requireEmailVerified,
		"registration_enabled":   d.settings.registrationEnabled,
		"invite_required":        d.settings.inviteCode != "",
	})
}
