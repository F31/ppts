package api

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/config"
	"github.com/F31/ppts/internal/membership"
)

// registerSessionRoutes 挂载 GET /auth/session：一次返回当前会话权威身份、角色、能力清单、
// 功能开关与上传/解析限制，供前端刷新恢复会话与配置驱动校验（替代 localStorage 自报角色）。
func registerSessionRoutes(mux *http.ServeMux, auth func(http.Handler) http.Handler, opt Options, pool *pgxpool.Pool) {
	mux.Handle("GET /auth/session", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, err := requirePrincipal(r.Context())
		if err != nil {
			writeConnectError(w, err)
			return
		}
		role := membership.RoleViewer
		if opt.Members != nil {
			if r, rerr := getRoleCached(r.Context(), opt.Members, principal.TenantID, principal.UserID); rerr == nil && roleRank(r) >= 0 {
				role = r
			}
		}
		tenantName := "Local"
		tenantType := "personal"
		if opt.LocalPrincipal != nil {
			if opt.LocalPrincipal.TenantName != "" {
				tenantName = opt.LocalPrincipal.TenantName
			}
		} else {
			tenantName = ""
			tenantType = "organization"
		}
		account, accountKind := "", ""
		emailVerified := true
		if pool != nil {
			if _, uerr := uuid.Parse(principal.TenantID); uerr == nil {
				_ = pool.QueryRow(r.Context(), `SELECT COALESCE(name,''), COALESCE(type,'organization') FROM tenants WHERE id=$1`, principal.TenantID).Scan(&tenantName, &tenantType)
			}
			if _, uerr := uuid.Parse(principal.UserID); uerr == nil {
				if u, uerr := newAuthStore(pool).userByID(r.Context(), principal.UserID); uerr == nil && u != nil {
					if u.Email != "" {
						account, accountKind = u.Email, "email"
					} else if u.Phone != "" {
						account, accountKind = u.Phone, "phone"
					}
					emailVerified = u.EmailVerified || u.Phone != ""
				}
			}
		}
		if opt.LocalPrincipal != nil {
			tenantName = opt.LocalPrincipal.TenantName
			if tenantName == "" {
				tenantName = "Local"
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"tenant_id":      principal.TenantID,
			"user_id":        principal.UserID,
			"tenant_name":    tenantName,
			"tenant_type":    tenantType,
			"role":           protoRoleString(role),
			"account":        account,
			"account_kind":   accountKind,
			"email_verified": emailVerified,
			"operator":       authSettingsFromEnv(opt.PriceVersion).isOperator(principal.UserID),
			"capabilities":   capabilitiesForRole(role),
			"limits": map[string]any{
				"max_upload_bytes":  app.UploadLimit(),
				"max_parse_pages":   config.Int("PPTS_MAX_PARSE_PAGES", 100),
				"supported_formats": []string{".pptx", ".pptm", ".ppsx", ".potx"},
			},
			"features": map[string]bool{
				"gateway":     opt.Gateway != nil,
				"public_area": pool != nil,
				"messages":    opt.Messages != nil,
				"animation":   opt.AnimationEnabled,
				"voice_clone": opt.VoiceClones != nil,
			},
		})
	})))
}
