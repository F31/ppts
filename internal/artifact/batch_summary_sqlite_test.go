package artifact

import (
	"context"
	"testing"

	"github.com/F31/ppts/internal/db"
)

func TestSQLiteListByProjectIDsMatchesSingleProjectLists(t *testing.T) {
	ctx := context.Background()
	s := newSQLiteArtifactStore(t)
	const tenant = db.LocalTenantID
	pA, pB := "p-art-a", "p-art-b"

	for i, row := range []NewArtifact{
		{ProjectID: pA, SnapshotHash: "h1", Format: Format("mp4"), ObjectKey: "k1", SizeBytes: 10},
		{ProjectID: pA, SnapshotHash: "h2", Format: Format("srt"), ObjectKey: "k2", SizeBytes: 20},
		{ProjectID: pB, SnapshotHash: "h3", Format: Format("mp4"), ObjectKey: "k3", SizeBytes: 30},
		{ProjectID: "p-art-out", SnapshotHash: "h4", Format: Format("mp4"), ObjectKey: "k4", SizeBytes: 40},
	} {
		if _, err := s.Create(ctx, tenant, row); err != nil {
			t.Fatalf("create artifact %d: %v", i, err)
		}
	}

	batch, err := s.ListByProjectIDs(ctx, tenant, []string{pA, pB, "p-art-none"})
	if err != nil {
		t.Fatalf("ListByProjectIDs: %v", err)
	}
	got := map[string]int{}
	for _, a := range batch {
		got[a.ID]++
		if a.ProjectID == "p-art-out" {
			t.Fatalf("unrequested project artifact leaked: %+v", a)
		}
	}
	wantTotal := 0
	for _, pid := range []string{pA, pB} {
		single, err := s.ListByProject(ctx, tenant, pid)
		if err != nil {
			t.Fatal(err)
		}
		wantTotal += len(single)
		for _, a := range single {
			if got[a.ID] != 1 {
				t.Fatalf("artifact %s count=%d, want once", a.ID, got[a.ID])
			}
		}
	}
	if len(batch) != wantTotal || wantTotal != 3 {
		t.Fatalf("batch len=%d want %d (expected 3)", len(batch), wantTotal)
	}
}
