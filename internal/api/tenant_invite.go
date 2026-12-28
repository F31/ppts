package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/F31/ppts/internal/mail"
	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/observability"
	"github.com/F31/ppts/internal/tenant"
)

const invitationTTL = 7 * 24 * time.Hour

var (
	errInvitationInvalid     = errors.New("invitation not found, consumed or expired")
	errInvitationEmailTaken  = errors.New("invitation email already registered")
	errInvitationInvalidRole = errors.New("invalid invitation role")
)

type tenantInviteDeps struct {
	auth    *authDeps
	members membership.Reader
}

func registerTenantInviteRoutes(mux *http.ServeMux, d *authDeps, members membership.Reader, auth func(http.Handler) http.Handler) {
	deps := &tenantInviteDeps{auth: d, members: members}
	mux.Handle("POST /tenant-invitations", auth(http.HandlerFunc(deps.createInvitation)))
	mux.Handle("GET /tenant-invitations", auth(http.HandlerFunc(deps.listInvitations)))
	mux.Handle("POST /tenant-invitations/{id}/revoke", auth(http.HandlerFunc(deps.revokeInvitation)))
	mux.HandleFunc("GET /public-invitations/{token}", deps.getPublicInvitation)
	mux.HandleFunc("POST /public-invitations/{token}/register", deps.registerByInvitation)
}

func normalizeInviteRole(raw string) (membership.Role, bool) {
	r := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), "role_")
	switch membership.Role(r) {
	case membership.RoleAdmin, membership.RoleEditor, membership.RoleReviewer, membership.RoleViewer:
		return membership.Role(r), true
	default:
		return "", false
	}
}

func newInviteToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (d *tenantInviteDeps) requireAdmin(w http.ResponseWriter, r *http.Request) (Principal, bool) {
	p, err := requirePrincipal(r.Context())
	if err != nil {
		writeConnectError(w, err)
		return Principal{}, false
	}
	if err := requireRole(r.Context(), d.members, membership.RoleAdmin); err != nil {
		writeConnectError(w, err)
		return Principal{}, false
	}
	return p, true
}

func (d *tenantInviteDeps) createInvitation(w http.ResponseWriter, r *http.Request) {
	principal, ok := d.requireAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_body", "message": "invalid JSON body"})
		return
	}
	acct, err := classifyAccount(body.Email)
	if err != nil || acct.Kind != accountKindEmail {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_account", "message": "valid email is required"})
		return
	}
	role, okRole := normalizeInviteRole(body.Role)
	if !okRole {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_role", "message": "role must be admin, editor, reviewer or viewer"})
		return
	}
	var tenantType string
	if err := d.auth.pool.QueryRow(r.Context(), `SELECT COALESCE(type, 'organization') FROM tenants WHERE id=$1`, principal.TenantID).Scan(&tenantType); err == nil && tenantType == accountTypePersonal {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "personal_tenant_no_members", "message": "personal space cannot invite members"})
		return
	}
	ctx := r.Context()
	email := acct.Email

	if d.members != nil {
		list, err := d.members.List(ctx, principal.TenantID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "failed to load members"})
			return
		}
		for _, m := range list {
			if strings.EqualFold(strings.TrimSpace(m.Email), email) {
				writeJSON(w, http.StatusOK, map[string]any{"status": "already_member", "email": email, "role": string(m.Role)})
				return
			}
		}
	}

	exists, err := d.auth.store.accountExists(ctx, acct)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "failed to check account"})
		return
	}
	if exists {
		// 已在本租户持凭证但缺成员行（历史数据修复场景）：直接补成员行，对方用原密码即可进入。
		row, lerr := d.auth.store.lookupLogin(ctx, email)
		if lerr == nil && row.TenantID == principal.TenantID {
			err = tenant.Run(ctx, d.auth.pool, principal.TenantID, func(ctx context.Context, tx pgx.Tx) error {
				_, err := tx.Exec(ctx,
					`INSERT INTO tenant_members(tenant_id, user_id, role) VALUES($1,$2,$3)
					 ON CONFLICT (tenant_id, user_id) DO UPDATE SET role = EXCLUDED.role`,
					principal.TenantID, row.UserID, string(role))
				return err
			})
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "failed to add member"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"status": "added", "email": email, "role": string(role)})
			return
		}
		writeJSON(w, http.StatusConflict, map[string]any{
			"code":    "email_bound_to_other_space",
			"message": "该邮箱已注册并绑定其他账号空间，不能直接加入本组织；请改用未注册邮箱邀请新成员",
		})
		return
	}

	token, err := newInviteToken()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "failed to generate token"})
		return
	}
	expiresAt := time.Now().Add(invitationTTL)
	var inviteID string
	err = tenant.Run(ctx, d.auth.pool, principal.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`UPDATE tenant_invitations SET status='revoked' WHERE tenant_id=$1 AND lower(email)=lower($2) AND status='pending'`,
			principal.TenantID, email); err != nil {
			return err
		}
		return tx.QueryRow(ctx,
			`INSERT INTO tenant_invitations(tenant_id, email, role, token, invited_by, expires_at)
			 VALUES($1,$2,$3,$4,$5,$6) RETURNING id::text`,
			principal.TenantID, email, string(role), token, principal.UserID, expiresAt).Scan(&inviteID)
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "failed to create invitation"})
		return
	}

	emailSent := d.sendInvitationEmail(ctx, principal.TenantID, email, token, d.auth.publicBase(r))
	d.auth.recordAuth(r, principal.TenantID, principal.UserID, "tenant_invitation.create", map[string]any{"invitation_id": inviteID, "email": email, "role": string(role)})
	observability.AuthEvent("tenant_invite_create")
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": inviteID, "status": "invited", "email": email, "role": string(role),
		"url": "/invite/" + token, "expiresAt": expiresAt.Format(time.RFC3339), "emailSent": emailSent,
	})
}

func (d *tenantInviteDeps) sendInvitationEmail(ctx context.Context, tenantID, to, token, base string) bool {
	base = NormalizePublicBaseURL(base)
	if base == "" {
		return false
	}
	sender := d.auth.mailerFor(ctx, tenantID)
	if sender == nil || sender == mail.Sender(nil) {
		return false
	}
	var tenantName string
	_ = d.auth.pool.QueryRow(ctx, `SELECT name FROM tenants WHERE id=$1`, tenantID).Scan(&tenantName)
	link := strings.TrimRight(base, "/") + "/invite/" + token
	msg := mail.Message{
		To:      to,
		Subject: "邀请你加入 " + tenantName + "（ppts 协作邀请）",
		Text:    "你已被邀请加入组织「" + tenantName + "」。请在 7 天内打开以下链接设置登录密码并加入：\n\n" + link + "\n\n若非本人操作，请忽略此邮件。",
	}
	if err := sender.Send(ctx, msg); err != nil {
		if d.auth.logger != nil {
			d.auth.logger.Printf("invite: send mail to %s failed: %v", to, err)
		}
		return false
	}
	return true
}

type invitationRow struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	Status    string    `json:"status"`
	URL       string    `json:"url,omitempty"`
	ExpiresAt string    `json:"expiresAt"`
	CreatedAt time.Time `json:"-"`
}

func (d *tenantInviteDeps) listInvitations(w http.ResponseWriter, r *http.Request) {
	principal, ok := d.requireAdmin(w, r)
	if !ok {
		return
	}
	out := make([]invitationRow, 0)
	err := tenant.Run(r.Context(), d.auth.pool, principal.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx,
			`SELECT id::text, email, role, status, token, expires_at, created_at
			 FROM tenant_invitations WHERE tenant_id=$1 ORDER BY created_at DESC LIMIT 50`, principal.TenantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		now := time.Now()
		for rows.Next() {
			var item invitationRow
			var tok string
			var exp time.Time
			if err := rows.Scan(&item.ID, &item.Email, &item.Role, &item.Status, &tok, &exp, &item.CreatedAt); err != nil {
				return err
			}
			item.ExpiresAt = exp.UTC().Format(time.RFC3339)
			if item.Status == "pending" {
				if exp.After(now) {
					item.URL = "/invite/" + tok
				} else {
					item.Status = "expired"
				}
			}
			out = append(out, item)
		}
		return rows.Err()
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "failed to list invitations"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invitations": out})
}

func (d *tenantInviteDeps) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	principal, ok := d.requireAdmin(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if _, err := uuid.Parse(id); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "invalid_id", "message": "invalid invitation id"})
		return
	}
	var revoked bool
	err := tenant.Run(r.Context(), d.auth.pool, principal.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE tenant_invitations SET status='revoked' WHERE tenant_id=$1 AND id=$2 AND status='pending'`, principal.TenantID, id)
		revoked = tag.RowsAffected() > 0
		return err
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"code": "internal", "message": "failed to revoke invitation"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "revoked": revoked})
}

type publicInviteInfo struct {
	TenantID   string
	Email      string
	Role       string
	TenantName string
	TenantType string
	ExpiresAt  time.Time
}

func (d *tenantInviteDeps) loadPublicInvitation(ctx context.Context, token string) (*publicInviteInfo, error) {
	if len(token) < 32 || len(token) > 128 {
		return nil, errInvitationInvalid
	}
	var info publicInviteInfo
	err := d.auth.pool.QueryRow(ctx,
		`SELECT i.tenant_id::text, i.email, i.role, t.name, COALESCE(t.type, 'organization'), i.expires_at
		 FROM tenant_invitations i JOIN tenants t ON t.id = i.tenant_id
		 WHERE i.token=$1 AND i.status='pending' AND i.expires_at > now()`, token).
		Scan(&info.TenantID, &info.Email, &info.Role, &info.TenantName, &info.TenantType, &info.ExpiresAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errInvitationInvalid
		}
		return nil, err
	}
	return &info, nil
}

func writeInviteLookupError(w http.ResponseWriter, err error) {
	if errors.Is(err, errInvitationInvalid) {
		writeJSON(w, http.StatusNotFound, map[string]any{"code": "invitation_not_found", "message": "invitation is invalid, used or expired"})
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"code": "unavailable", "message": "invitation service unavailable"})
}

func (d *tenantInviteDeps) getPublicInvitation(w http.ResponseWriter, r *http.Request) {
	info, err := d.loadPublicInvitation(r.Context(), r.PathValue("token"))
	if err != nil {
		writeInviteLookupError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"email": info.Email, "role": info.Role, "tenantName": info.TenantName,
		"tenantType": info.TenantType, "expiresAt": info.ExpiresAt.UTC().Format(time.RFC3339),
	})
}

func (d *tenantInviteDeps) registerByInvitation(w http.ResponseWriter, r *http.Request) {
	inviteToken := r.PathValue("token")
	if !d.auth.limits.register.allow(r.Context(), d.auth.ip(r)) {
		d.auth.tooMany(w)
		return
	}
	var body struct {
		Password string `json:"password"`
		Username string `json:"username"`
		FullName string `json:"full_name"`
	}
	if err := decodeJSON(r, &body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	info, err := d.loadPublicInvitation(r.Context(), inviteToken)
	if err != nil {
		writeInviteLookupError(w, err)
		return
	}
	if err := validatePassword(body.Password, strings.SplitN(info.Email, "@", 2)[0]); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "weak_password", "message": err.Error()})
		return
	}
	hash, err := hashPassword(body.Password, d.auth.pepper)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	userID := uuid.New().String()
	ctx := r.Context()
	err = tenant.Run(ctx, d.auth.pool, info.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var status string
		var email, role string
		var exp time.Time
		if err := tx.QueryRow(ctx,
			`SELECT email, role, status, expires_at FROM tenant_invitations WHERE token=$1 FOR UPDATE`, inviteToken).
			Scan(&email, &role, &status, &exp); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errInvitationInvalid
			}
			return err
		}
		if status != "pending" || !exp.After(time.Now()) || !strings.EqualFold(email, info.Email) {
			return errInvitationInvalid
		}
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE lower(email)=lower($1))`, info.Email).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return errInvitationEmailTaken
		}
		if _, err := tx.Exec(ctx, `INSERT INTO users(id, email) VALUES($1,$2)`, userID, info.Email); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO user_profiles (user_id, username, full_name) VALUES ($1, NULLIF($2, ''), NULLIF($3, '')) ON CONFLICT (user_id) DO NOTHING`,
			userID, strings.TrimSpace(body.Username), strings.TrimSpace(body.FullName)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_members(tenant_id, user_id, role) VALUES($1,$2,$3)`, info.TenantID, userID, role); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO credentials(tenant_id, user_id, email, password_hash, algo) VALUES($1,$2,$3,$4,'bcrypt')`,
			info.TenantID, userID, info.Email, hash); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE tenant_invitations SET status='accepted', accepted_by=$2 WHERE token=$1`, inviteToken, userID)
		return err
	})
	if err != nil {
		if errors.Is(err, errInvitationInvalid) {
			writeInviteLookupError(w, errInvitationInvalid)
			return
		}
		if errors.Is(err, errInvitationEmailTaken) || isUniqueViolation(err) {
			writeJSON(w, http.StatusConflict, map[string]any{"code": "registration_failed", "message": "registration failed"})
			return
		}
		if d.auth.logger != nil {
			d.auth.logger.Printf("invite: register by invitation failed: %v", err)
		}
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// 受邀人凭邮箱链接自设密码，邮箱归属已获证明；仍发一封验证邮件以保持与常规注册一致的邮箱验证链路。
	if vtok, verr := d.auth.store.issueToken(ctx, userID, purposeEmailVerify, emailVerifyTTL); verr == nil {
		d.auth.sendVerifyEmail(ctx, info.TenantID, info.Email, vtok, d.auth.publicBase(r))
	}

	token, err := issueToken(info.TenantID, userID, 0, d.auth.jwtSecret)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	d.auth.setSessionCookie(w, r, token)
	d.auth.recordAuth(r, info.TenantID, userID, "tenant_invitation.accept", map[string]any{"role": info.Role, "invited_email": info.Email})
	observability.AuthEvent("tenant_invite_register_success")
	writeJSON(w, http.StatusCreated, map[string]any{
		"access_token": token, "tenant_id": info.TenantID, "tenant_name": info.TenantName,
		"tenant_type": info.TenantType, "user_id": userID, "account": info.Email,
		"account_kind": accountKindName(accountKindEmail), "email_verified": false,
		"operator": d.auth.settings.isOperator(userID),
	})
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
