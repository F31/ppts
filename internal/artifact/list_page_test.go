package artifact

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/F31/ppts/internal/db"
	"github.com/F31/ppts/migrations"
)

func TestSQLiteListPageKeysetPagination(t *testing.T) {
	sqldb, err := db.OpenSQLite(context.Background(), filepath.Join(t.TempDir(), "art.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqldb.Close()
	fsys, err := migrations.SQLite()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.MigrateSQLite(context.Background(), sqldb, fsys); err != nil {
		t.Fatal(err)
	}
	s := NewSQLiteStore(sqldb)
	ctx := context.Background()
	tenantID := uuid.NewString()
	for i := 0; i < 5; i++ {
		_, err := s.Create(ctx, tenantID, NewArtifact{
			ProjectID: uuid.NewString(), SnapshotHash: "snap-" + string(rune('a'+i)),
			Format: FormatMP4, ObjectKey: "t/p/r/artifact/a.mp4", ContentHash: string(rune('a' + i)), SizeBytes: 10,
		})
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Millisecond)
	}
	var cursorTime *time.Time
	var cursorID string
	seen := map[string]bool{}
	pages := 0
	for {
		items, hasMore, err := s.ListPage(ctx, tenantID, cursorTime, cursorID, 2)
		if err != nil {
			t.Fatal(err)
		}
		pages++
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
	if len(seen) != 5 || pages != 3 {
		t.Fatalf("paginated artifacts = %d in %d pages, want 5 in 3", len(seen), pages)
	}
}
