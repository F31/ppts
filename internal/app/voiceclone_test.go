package app

import (
	"context"
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestSQLiteVoiceCloneStoreCRUD(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE voice_clones (
		id TEXT NOT NULL, tenant_id TEXT NOT NULL, owner_user_id TEXT NOT NULL,
		name TEXT NOT NULL, note TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
		ref_text TEXT NOT NULL DEFAULT '', sample_key TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'ready', usage_count INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
		PRIMARY KEY (tenant_id, id)
	)`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	store := NewSQLiteVoiceCloneStore(db)
	const tenant = "tenant-1"
	const owner = "user-1"

	clone := VoiceClone{
		ID: "clone:abc123", TenantID: tenant, OwnerUserID: owner,
		Name: "我的声音", RefText: "这是一段参考文本。", SampleKey: "t/_voices/clones/sample/sample.wav",
		Status: VoiceCloneReady,
	}
	if err := store.Create(ctx, clone); err != nil {
		t.Fatalf("create: %v", err)
	}
	got, err := store.Get(ctx, tenant, clone.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != clone.Name || got.Status != VoiceCloneReady {
		t.Fatalf("roundtrip mismatch: %+v", got)
	}
	list, err := store.List(ctx, tenant, owner)
	if err != nil || len(list) != 1 {
		t.Fatalf("list: %d, %v", len(list), err)
	}
	if err := store.Rename(ctx, tenant, clone.ID, "新名字", "备注"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := store.BumpUsage(ctx, tenant, clone.ID); err != nil {
		t.Fatalf("bump: %v", err)
	}
	got, _ = store.Get(ctx, tenant, clone.ID)
	if got.Name != "新名字" || got.UsageCount != 1 {
		t.Fatalf("after rename/bump: %+v", got)
	}
	if err := store.Delete(ctx, tenant, clone.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := store.Get(ctx, tenant, clone.ID); err == nil {
		t.Fatal("expected not found after delete")
	}
	// 跨租户隔离。
	if _, err := store.Get(ctx, "other-tenant", clone.ID); err == nil {
		t.Fatal("expected not found for other tenant")
	}
}

func TestCloneRefResolverNonClone(t *testing.T) {
	r := &VoiceCloneRefResolver{}
	ref, err := r.Resolve(context.Background(), "t", "alex")
	if err != nil || ref != nil {
		t.Fatalf("non-clone voice should return (nil, nil), got %v, %v", ref, err)
	}
}
