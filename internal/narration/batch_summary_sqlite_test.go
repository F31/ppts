package narration

import (
	"context"
	"testing"

	"github.com/F31/ppts/internal/db"
)

func TestSQLiteBatchSummaryQueriesMatchSingleProjectReads(t *testing.T) {
	ctx := context.Background()
	s := newNarrationStore(t)
	const tenant = db.LocalTenantID
	const lang = "zh-CN"
	pA, pB, pEmpty := "p-sum-a", "p-sum-b", "p-sum-empty"

	// pA 目标版本 2：s1@rev2（draft），另有旧版本 decoy@rev1（不应出现）与 legacy@0 回退页。
	for _, item := range []struct {
		pid  string
		rev  int
		slid string
		nseg int
	}{
		{pA, 2, "s1", 2}, {pA, 1, "decoy", 1}, {pA, 0, "s-leg", 1},
		{pB, 1, "b1", 1}, {pB, 1, "b2", 2},
	} {
		pid, rev := item.pid, item.rev
		if _, err := s.EnsureExists(ctx, tenant, pid, rev, item.slid, lang, ModeOriginal); err != nil {
			t.Fatal(err)
		}
		segs := make([]*Segment, 0, item.nseg)
		for i := 0; i < item.nseg; i++ {
			segs = append(segs, &Segment{SegmentID: "seg-" + item.slid + string(rune('a'+i)), DisplayText: "t", SpokenText: "t", Status: StatusDraft})
		}
		if _, err := s.Update(ctx, tenant, pid, rev, item.slid, lang, 0, segs); err != nil {
			t.Fatal(err)
		}
	}

	revisions := map[string]int{pA: 2, pB: 1, pEmpty: 0}
	batch, err := s.ListSummaryByProjects(ctx, tenant, revisions, lang)
	if err != nil {
		t.Fatalf("ListSummaryByProjects: %v", err)
	}
	if len(batch) != 3 || len(batch[pEmpty]) != 0 {
		t.Fatalf("unexpected map keys/empty project shape: %+v", batch)
	}
	for pid, rev := range revisions {
		single, err := s.ListByProject(ctx, tenant, pid, rev, lang)
		if err != nil {
			t.Fatal(err)
		}
		gotBySlide := map[string]int{}
		for _, r := range batch[pid] {
			gotBySlide[r.SlideID] = r.SourceRevisionNo
			if len(r.Segments) == 0 {
				t.Fatalf("batch script %s missing segments", r.SlideID)
			}
		}
		wantBySlide := map[string]int{}
		for _, r := range single {
			wantBySlide[r.SlideID] = r.SourceRevisionNo
		}
		if len(gotBySlide) != len(wantBySlide) {
			t.Fatalf("project %s slide count mismatch: got %v want %v", pid, gotBySlide, wantBySlide)
		}
		for slid, revNo := range wantBySlide {
			if gotBySlide[slid] != revNo {
				t.Fatalf("project %s slide %s revision mismatch: got %d want %d", pid, slid, gotBySlide[slid], revNo)
			}
		}
	}
	// 显式确认 decoy 被排除、legacy 回退保留。
	for _, r := range batch[pA] {
		if r.SlideID == "decoy" {
			t.Fatalf("old revision decoy leaked into target revision 2 batch: %+v", r)
		}
	}

	drafts, err := s.CountDraftSegmentsByProjectIDs(ctx, tenant, []string{pA, pB, pEmpty})
	if err != nil {
		t.Fatalf("CountDraftSegmentsByProjectIDs: %v", err)
	}
	for pid := range revisions {
		singleN, err := s.CountDraftSegments(ctx, tenant, pid)
		if err != nil {
			t.Fatal(err)
		}
		if drafts[pid] != singleN {
			t.Fatalf("draft count mismatch for %s: batch=%d single=%d", pid, drafts[pid], singleN)
		}
	}
	if drafts[pA] == 0 || drafts[pEmpty] != 0 {
		t.Fatalf("expected non-zero draft count for pA and 0 for empty project: %+v", drafts)
	}
}
