package pipeline

import (
	"context"
	"testing"
	"time"

	"github.com/F31/ppts/internal/db"
)

func TestSQLiteListSucceededByKindsMatchesPerKindQueries(t *testing.T) {
	ctx := context.Background()
	s := newPipelineStore(t)
	const tenant = db.LocalTenantID

	seed := []struct {
		pid, kind, idem string
		succeed         bool
	}{
		{"p-j-a", "narration", "b1", true},
		{"p-j-a", "narration", "b2", false}, // queued 不应被取回
		{"p-j-a", "parse", "b3", true},
		{"p-j-b", "narration", "b4", true},
		{"p-j-out", "narration", "b5", true}, // 未请求项目不应泄漏
	}
	var outOfScopeID string
	for _, row := range seed {
		j, err := s.Create(ctx, tenant, row.pid, row.kind, row.idem, `{}`, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		if row.succeed {
			if _, err := s.db.ExecContext(ctx, `UPDATE jobs SET state='succeeded' WHERE id=?`, j.ID); err != nil {
				t.Fatal(err)
			}
		}
		if row.pid == "p-j-out" {
			outOfScopeID = j.ID
		}
	}

	batch, err := s.ListSucceededByKinds(ctx, tenant, []string{"p-j-a", "p-j-b"}, []JobKind{KindNarration, KindParse})
	if err != nil {
		t.Fatalf("ListSucceededByKinds: %v", err)
	}
	gotIDs := map[string]bool{}
	for _, j := range batch {
		if j.ID == outOfScopeID {
			t.Fatalf("unrequested project job leaked: %+v", j)
		}
		gotIDs[j.ID] = true
	}
	wantIDs := map[string]bool{}
	for _, pid := range []string{"p-j-a", "p-j-b"} {
		for _, kind := range []JobKind{KindNarration, KindParse} {
			single, err := s.ListSucceededByKind(ctx, tenant, pid, kind)
			if err != nil {
				t.Fatal(err)
			}
			for _, j := range single {
				wantIDs[j.ID] = true
			}
		}
	}
	if len(batch) != len(wantIDs) || len(gotIDs) != len(wantIDs) {
		t.Fatalf("batch count %d vs want %d", len(batch), len(wantIDs))
	}
	for id := range wantIDs {
		if !gotIDs[id] {
			t.Fatalf("missing succeeded job %s", id)
		}
	}
}
