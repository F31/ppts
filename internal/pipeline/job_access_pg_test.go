//go:build pg

package pipeline

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/F31/ppts/internal/tenant"
)

func TestPGJobListAndCountsApplyProjectACL(t *testing.T) {
	dsn := os.Getenv("PPTS_TEST_DATABASE")
	if dsn == "" {
		t.Skip("PPTS_TEST_DATABASE not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := NewPGStoreWithPool(pool)

	tenantID := uuid.NewString()
	projA, projB := uuid.NewString(), uuid.NewString()
	userA, userB, userC := uuid.NewString(), uuid.NewString(), uuid.NewString()
	if _, err := pool.Exec(ctx, `INSERT INTO tenants(id,name) VALUES($1,'acl-pg-test')`, tenantID); err != nil {
		t.Fatal(err)
	}
	if err := tenant.Run(ctx, pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		for _, u := range []struct{ id, email string }{{userA, "a@t.local"}, {userB, "b@t.local"}, {userC, "c@t.local"}} {
			if _, err := tx.Exec(ctx, `INSERT INTO users(id,email) VALUES($1,$2) ON CONFLICT(id) DO NOTHING`, u.id, u.email); err != nil {
				return err
			}
		}
		for _, p := range []struct{ id, owner string }{{projA, userA}, {projB, userB}} {
			if _, err := tx.Exec(ctx, `INSERT INTO projects(id,tenant_id,owner_user,title) VALUES($1,$2,$3,'p')`, p.id, tenantID, p.owner); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO project_collaborators(tenant_id,project_id,user_id,role) VALUES($1,$2,$3,'viewer')`, tenantID, projB, userC)
		return err
	}); err != nil {
		t.Fatalf("seed acl projects: %v", err)
	}
	t.Cleanup(func() {
		_ = tenant.Run(context.Background(), pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
			for _, q := range []string{
				`DELETE FROM project_collaborators WHERE tenant_id=$1`,
				`DELETE FROM job_events WHERE tenant_id=$1`,
				`DELETE FROM job_steps WHERE tenant_id=$1`,
				`DELETE FROM jobs WHERE tenant_id=$1`,
				`DELETE FROM projects WHERE tenant_id=$1`,
			} {
				if _, err := tx.Exec(ctx, q, tenantID); err != nil {
					return err
				}
			}
			return nil
		})
		_, _ = pool.Exec(context.Background(), `DELETE FROM tenants WHERE id=$1`, tenantID)
	})

	for i := 0; i < 3; i++ {
		if _, err := s.Create(ctx, tenantID, projA, "narration", "pa-"+uuid.NewString(), `{}`, time.Time{}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Create(ctx, tenantID, projB, "parse", "pb-"+uuid.NewString(), `{}`, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}

	listA, _, err := s.ListAccessible(ctx, tenantID, "", "", "", 50, userA)
	if err != nil || len(listA) != 3 {
		t.Fatalf("userA ListAccessible = %d (err=%v), want 3", len(listA), err)
	}
	for _, j := range listA {
		if j.ProjectID != projA {
			t.Fatalf("userA saw project B job under RLS: %s", j.ProjectID)
		}
	}
	rowsC, _, err := s.ListPage(ctx, tenantID, JobFilter{AccessUser: userC}, "", 50)
	if err != nil || len(rowsC) != 3 {
		t.Fatalf("collaborator userC ListPage = %d (err=%v), want 3", len(rowsC), err)
	}
	for _, r := range rowsC {
		if r.Job.ProjectID != projB {
			t.Fatalf("collaborator userC saw non-shared project job: %s", r.Job.ProjectID)
		}
	}
	countsA, err := s.PhaseCountsAccessible(ctx, tenantID, "", userA)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, n := range countsA {
		total += n
	}
	if total != 3 {
		t.Fatalf("userA PhaseCountsAccessible total = %d, want 3", total)
	}
}
