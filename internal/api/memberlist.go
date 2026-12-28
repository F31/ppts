package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"connectrpc.com/connect"

	"github.com/F31/ppts/internal/membership"
)

// registerMemberRoutes 挂载成员档案原生 HTTP 端点（历史原生 HTTP 契约保留；proto 生成链已由 scripts/proto-codegen-check.sh 验证）：
//   - GET /members：返回租户成员富字段列表（任意成员可见，租户隔离），供成员与权限页展示；
//   - PUT /members/{userId}：写入成员档案（admin 级，对应 member.manage 能力）。
//   - GET/PUT /me/profile：当前用户维护自己的档案（不需要管理员权限）。
//
// 注意：新增任何 REST handler 必须同步在此挂载（见项目风险 R-10）。
func registerMemberRoutes(mux *http.ServeMux, members membership.Store, auth func(http.Handler) http.Handler) {
	mux.Handle("GET /members", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		listEnrichedMembers(w, r, members)
	})))
	mux.Handle("PUT /members/{userId}", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		updateMemberProfile(w, r, members)
	})))
	mux.Handle("GET /me/profile", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		getMyProfile(w, r, members)
	})))
	mux.Handle("PUT /me/profile", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		updateMyProfile(w, r, members)
	})))
}

// listEnrichedMembers 返回当前租户全部成员（含 email/username/姓名/性别/出生年月/电话/创建时间）。
// 权限：任意已认证成员（与 proto Members 同级，viewer 可见）。
func listEnrichedMembers(w http.ResponseWriter, r *http.Request, members membership.Store) {
	principal, err := requirePrincipal(r.Context())
	if err != nil {
		writeConnectError(w, err)
		return
	}
	list, err := members.List(r.Context(), principal.TenantID)
	if err != nil {
		writeConnectError(w, connect.NewError(connect.CodeInternal, err))
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, m := range list {
		out = append(out, map[string]any{
			"user_id":    m.UserID,
			"role":       roleProto(m.Role).String(),
			"created_at": m.CreatedAt.Format(time.RFC3339),
			"email":      m.Email,
			"username":   m.Username,
			"full_name":  m.FullName,
			"gender":     m.Gender,
			"birth_date": m.BirthDate,
			"phone":      m.Phone,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": out})
}

// updateMemberProfile 写入成员档案（admin 级）。
//
// 目标 userId 取自路径，必须与调用方同租户： user_profiles 无租户列且不启用 RLS，
// 归属校验由 membership.Store.SaveProfile 负责（同租户校验 + 写入在同一事务），
// 这里把 ErrNotFound 翻译成 PermissionDenied —— 对调用方而言"改不了别租户的人"是授权语义，
// 不能报成 500/404 让人误以为系统出错（A26：失败态必须携带真实原因）。
func updateMemberProfile(w http.ResponseWriter, r *http.Request, members membership.Store) {
	principal, err := requirePrincipal(r.Context())
	if err != nil {
		writeConnectError(w, err)
		return
	}
	if err := requireRole(r.Context(), members, membership.RoleAdmin); err != nil {
		writeConnectError(w, err)
		return
	}
	userID := r.PathValue("userId")
	if userID == "" {
		writeConnectError(w, connect.NewError(connect.CodeInvalidArgument, errors.New("user_id required")))
		return
	}
	var body struct {
		Username  string `json:"username"`
		FullName  string `json:"full_name"`
		Gender    string `json:"gender"`
		BirthDate string `json:"birth_date"`
		Phone     string `json:"phone"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&body); err != nil {
		writeConnectError(w, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	if err := members.SaveProfile(r.Context(), principal.TenantID, userID, membership.Profile{
		Username:  body.Username,
		FullName:  body.FullName,
		Gender:    body.Gender,
		BirthDate: body.BirthDate,
		Phone:     body.Phone,
	}); err != nil {
		if errors.Is(err, membership.ErrNotFound) {
			writeConnectError(w, connect.NewError(connect.CodePermissionDenied,
				errors.New("target user is not a member of the current tenant")))
			return
		}
		writeConnectError(w, connect.NewError(connect.CodeInternal, err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func getMyProfile(w http.ResponseWriter, r *http.Request, members membership.Store) {
	principal, err := requirePrincipal(r.Context())
	if err != nil {
		writeConnectError(w, err)
		return
	}
	list, err := members.List(r.Context(), principal.TenantID)
	if err != nil {
		writeConnectError(w, connect.NewError(connect.CodeInternal, err))
		return
	}
	for _, m := range list {
		if m.UserID == principal.UserID {
			writeJSON(w, http.StatusOK, map[string]any{
				"username":   m.Username,
				"full_name":  m.FullName,
				"gender":     m.Gender,
				"birth_date": m.BirthDate,
				"phone":      m.Phone,
			})
			return
		}
	}
	writeConnectError(w, connect.NewError(connect.CodeNotFound, errors.New("current user is not a member of the current tenant")))
}

func updateMyProfile(w http.ResponseWriter, r *http.Request, members membership.Store) {
	principal, err := requirePrincipal(r.Context())
	if err != nil {
		writeConnectError(w, err)
		return
	}
	var body struct {
		Username  string `json:"username"`
		FullName  string `json:"full_name"`
		Gender    string `json:"gender"`
		BirthDate string `json:"birth_date"`
		Phone     string `json:"phone"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&body); err != nil {
		writeConnectError(w, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	profile := membership.Profile{Username: body.Username, FullName: body.FullName, Gender: body.Gender, BirthDate: body.BirthDate, Phone: body.Phone}
	if err := members.SaveProfile(r.Context(), principal.TenantID, principal.UserID, profile); err != nil {
		if errors.Is(err, membership.ErrNotFound) {
			writeConnectError(w, connect.NewError(connect.CodeNotFound, errors.New("current user is not a member of the current tenant")))
			return
		}
		writeConnectError(w, connect.NewError(connect.CodeInternal, err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"username":   profile.Username,
		"full_name":  profile.FullName,
		"gender":     profile.Gender,
		"birth_date": profile.BirthDate,
		"phone":      profile.Phone,
	})
}
