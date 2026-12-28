package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"

	"github.com/F31/ppts/migrations"
)

func TestMigrateSQLiteConcurrentCallersDoNotDoubleApply(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "shared.db")
	db1, err := OpenSQLite(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db1.Close()
	db2, err := OpenSQLite(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db2.Close()

	fsys, err := migrations.SQLite()
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, d := range []*sql.DB{db1, db2} {
		wg.Add(1)
		go func(d *sql.DB) {
			defer wg.Done()
			_, err := MigrateSQLite(context.Background(), d, fsys)
			errs <- err
		}(d)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent MigrateSQLite failed: %v", err)
		}
	}
	applied, err := MigrateSQLite(context.Background(), db1, fsys)
	if err != nil || len(applied) != 0 {
		t.Fatalf("idempotent rerun: applied=%v err=%v", applied, err)
	}
}
