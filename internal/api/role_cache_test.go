package api

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/F31/ppts/internal/membership"
)

type countingMemberStore struct {
	membership.Store
	mu    sync.Mutex
	role  membership.Role
	calls int
}

func (m *countingMemberStore) GetRole(context.Context, string, string) (membership.Role, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	return m.role, nil
}
func (m *countingMemberStore) SetRole(_ context.Context, _, _ string, r membership.Role) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.role = r
	return nil
}

func TestGetRoleCachedDedupesWithinRequest(t *testing.T) {
	store := &countingMemberStore{role: membership.RoleEditor}
	ctx := withRoleCache(context.Background())
	for i := 0; i < 5; i++ {
		role, err := getRoleCached(ctx, store, "t1", "u1")
		if err != nil || role != membership.RoleEditor {
			t.Fatalf("unexpected role result: %v %v", role, err)
		}
	}
	if store.calls != 1 {
		t.Fatalf("GetRole called %d times within one request, want 1", store.calls)
	}
	role, err := getRoleCached(withRoleCache(context.Background()), store, "t1", "u1")
	if err != nil || role != membership.RoleEditor || store.calls != 2 {
		t.Fatalf("second request did not refresh role: calls=%d", store.calls)
	}
}

func TestCachedMemberStoreInvalidatesOnSetRole(t *testing.T) {
	base := &countingMemberStore{role: membership.RoleViewer}
	wrapped := NewCachedMemberStore(base, time.Minute)
	ctx := context.Background()
	if r, _ := wrapped.GetRole(ctx, "t", "u"); r != membership.RoleViewer {
		t.Fatalf("initial role = %v", r)
	}
	if r, _ := wrapped.GetRole(ctx, "t", "u"); r != membership.RoleViewer {
		t.Fatalf("cached role = %v", r)
	}
	if base.calls != 1 {
		t.Fatalf("expected cached second read, calls=%d", base.calls)
	}
	if err := wrapped.SetRole(ctx, "t", "u", membership.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if r, _ := wrapped.GetRole(ctx, "t", "u"); r != membership.RoleAdmin {
		t.Fatalf("role after SetRole = %v, want admin", r)
	}
}
