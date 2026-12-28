package api

import (
	"testing"

	"github.com/F31/ppts/internal/membership"
)

func TestNormalizeInviteRole(t *testing.T) {
	cases := []struct {
		in   string
		want membership.Role
		ok   bool
	}{
		{"admin", membership.RoleAdmin, true},
		{"ROLE_ADMIN", membership.RoleAdmin, true},
		{" Editor ", membership.RoleEditor, true},
		{"reviewer", membership.RoleReviewer, true},
		{"viewer", membership.RoleViewer, true},
		{"owner", "", false},
		{"ROLE_OWNER", "", false},
		{"superadmin", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := normalizeInviteRole(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("normalizeInviteRole(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
