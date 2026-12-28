//go:build pg

package artifact

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPGListPageKeysetPagination(t *testing.T) {
	s := setupArtifactStore(t)
	ctx := context.Background()
	tenantID := uuid.NewString()
	for i := 0; i < 5; i++ {
		_, err := s.Create(ctx, tenantID, NewArtifact{
			ProjectID: uuid.NewString(), SnapshotHash: "pg-snap-" + uuid.NewString()[:8],
			Format: FormatMP4, ObjectKey: "t/p/r/artifact/a.mp4", ContentHash: uuid.NewString()[:12], SizeBytes: 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Millisecond)
	}
	var cursorTime *time.Time
	var cursorID string
	seen := map[string]bool{}
	for page := 0; ; page++ {
		if page > 5 {
			t.Fatal("pagination did not terminate")
		}
		items, hasMore, err := s.ListPage(ctx, tenantID, cursorTime, cursorID, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range items {
			if seen[a.ID] {
				t.Fatalf("duplicate artifact across pages: %s", a.ID)
			}
			seen[a.ID] = true
		}
		if !hasMore {
			break
		}
		last := items[len(items)-1]
		cursorTime, cursorID = &last.CreatedAt, last.ID
	}
	if len(seen) != 5 {
		t.Fatalf("got %d unique artifacts, want 5", len(seen))
	}
}
