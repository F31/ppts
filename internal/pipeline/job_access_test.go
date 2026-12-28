package pipeline

import (
	"context"
	"testing"
	"time"

	"github.com/F31/ppts/internal/db"
)

func TestSQLiteListAndPageRespectProjectACL(t *testing.T) {
	s := newPipelineStore(t)
	ctx := context.Background()
	tenant := db.LocalTenantID
	const projA, projB = "pa-1", "pb-1"
	for _, p := range []struct{ id, owner string }{{projA, "owner-a"}, {projB, "owner-b"}} {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO projects (id, tenant_id, owner_user, title) VALUES (?, ?, ?, ?)`, p.id, tenant, p.owner, p.id); err != nil {
			t.Fatalf("insert project: %v", err)
		}
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO project_collaborators (tenant_id, project_id, user_id, role) VALUES (?, ?, ?, 'viewer')`, tenant, projB, "viewer-c"); err != nil {
		t.Fatalf("insert collaborator: %v", err)
	}
	for i := 0; i < 3; i++ {
		suffix := string(rune('a' + i))
		if _, err := s.Create(ctx, tenant, projA, "narration", "idem-a-"+suffix, `{}`, time.Time{}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Create(ctx, tenant, projB, "narration", "idem-b-"+suffix, `{}`, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}

	list, _, err := s.ListAccessible(ctx, tenant, "", "", "", 50, "owner-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("owner-a ListAccessible got %d jobs, want 3", len(list))
	}
	for _, j := range list {
		if j.ProjectID != projA {
			t.Fatalf("owner-a saw project %s", j.ProjectID)
		}
	}
	rows, _, err := s.ListPage(ctx, tenant, JobFilter{AccessUser: "viewer-c"}, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("viewer-c ListPage got %d rows, want 3", len(rows))
	}
	for _, r := range rows {
		if r.Job.ProjectID != projB {
			t.Fatalf("viewer-c saw project %s", r.Job.ProjectID)
		}
	}
	counts, err := s.PhaseCountsAccessible(ctx, tenant, "", "owner-b")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	if total != 3 {
		t.Fatalf("owner-b PhaseCountsAccessible total = %d, want 3", total)
	}
}
