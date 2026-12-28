package api

import (
	"sort"

	"github.com/F31/ppts/internal/membership"
)

// capabilityMinRole 是服务端权威的「能力 → 最低租户角色」映射，通过 /auth/session 下发给前端，
// 使前端菜单/路由门控不必依赖手工维护的本地角色镜像表（服务端 requireRole 仍是最终防线）。
var capabilityMinRole = map[string]membership.Role{
	"project.read":       membership.RoleViewer,
	"project.create":     membership.RoleEditor,
	"project.archive":    membership.RoleAdmin,
	"script.edit":        membership.RoleEditor,
	"script.review":      membership.RoleReviewer,
	"narration.read":     membership.RoleEditor,
	"narration.generate": membership.RoleEditor,
	"artifact.list":      membership.RoleEditor,
	"export.create":      membership.RoleEditor,
	"artifact.download":  membership.RoleViewer,
	"job.control":        membership.RoleEditor,
	"gateway.manage":     membership.RoleAdmin,
	"message.manage":     membership.RoleAdmin,
	"member.manage":      membership.RoleAdmin,
	"audit.read":         membership.RoleAdmin,
	"public.publish":     membership.RoleViewer,
	"public.manage":      membership.RoleAdmin,
	"public.recall":      membership.RoleAdmin,
	"tenant.danger":      membership.RoleOwner,
	"library.view":       membership.RoleOwner,
	"artifact.delete":    membership.RoleOwner,
	"project.organize":   membership.RoleEditor,
	"project.share":      membership.RoleEditor,
	"usage.supplierCost": membership.RoleAdmin,
}

func capabilitiesForRole(role membership.Role) []string {
	r := roleRank(role)
	if r < 0 {
		r = 0
	}
	out := make([]string, 0, len(capabilityMinRole))
	for cap, minRole := range capabilityMinRole {
		if r >= roleRank(minRole) {
			out = append(out, cap)
		}
	}
	sort.Strings(out)
	return out
}

func protoRoleString(role membership.Role) string {
	switch role {
	case membership.RoleOwner:
		return "ROLE_OWNER"
	case membership.RoleAdmin:
		return "ROLE_ADMIN"
	case membership.RoleEditor:
		return "ROLE_EDITOR"
	case membership.RoleReviewer:
		return "ROLE_REVIEWER"
	default:
		return "ROLE_VIEWER"
	}
}
