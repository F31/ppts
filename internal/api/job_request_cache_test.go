package api

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/F31/ppts/internal/pipeline"
)

type countingJobStoreStub struct {
	JobStore
	perKindCalls atomic.Int32
	batchCalls   atomic.Int32
	refCalls     atomic.Int32
	batchOK      bool
}

func (s *countingJobStoreStub) ListSucceededByKind(_ context.Context, _, pid string, kind pipeline.JobKind) ([]*pipeline.Job, error) {
	s.perKindCalls.Add(1)
	time.Sleep(3 * time.Millisecond)
	if pid == "empty" {
		return []*pipeline.Job{}, nil
	}
	return []*pipeline.Job{{ID: pid + "-job", ProjectID: pid, Kind: kind}}, nil
}

func (s *countingJobStoreStub) ListSucceededByKinds(_ context.Context, _ string, pids []string, kinds []pipeline.JobKind) ([]*pipeline.Job, error) {
	if !s.batchOK {
		return nil, context.Canceled
	}
	s.batchCalls.Add(1)
	out := []*pipeline.Job{}
	for _, pid := range pids {
		if pid == "empty" {
			continue
		}
		for _, k := range kinds {
			out = append(out, &pipeline.Job{ID: pid + "-job", ProjectID: pid, Kind: k})
		}
	}
	return out, nil
}

func (s *countingJobStoreStub) StepResultRef(_ context.Context, _, _ string) (string, error) {
	s.refCalls.Add(1)
	return "ref-key", nil
}

func TestRequestJobCacheBatchWarmsAllPairsAndAvoidsPerKindQueries(t *testing.T) {
	stub := &countingJobStoreStub{batchOK: true}
	c := newRequestJobCache(stub)
	ctx := context.Background()

	rows, err := c.listSucceededByKinds(ctx, "t1", []string{"p1", "p2", "empty"}, []pipeline.JobKind{pipeline.KindParse, pipeline.KindNarration})
	if err != nil {
		t.Fatal(err)
	}
	if stub.batchCalls.Load() != 1 || stub.perKindCalls.Load() != 0 {
		t.Fatalf("expected 1 batch query and 0 per-kind queries, got batch=%d perKind=%d", stub.batchCalls.Load(), stub.perKindCalls.Load())
	}
	if len(rows) != 4 { // 2 非空项目 × 2 kind，empty 项目 0 行
		t.Fatalf("expected 4 grouped rows, got %d", len(rows))
	}
	// 缓存已按每个 (pid, kind) 预热：后续单 kind 查询全部命中缓存，包括空结果的 empty 对。
	for _, pid := range []string{"p1", "p2", "empty"} {
		for _, k := range []pipeline.JobKind{pipeline.KindParse, pipeline.KindNarration} {
			if _, err := c.ListSucceededByKind(ctx, "t1", pid, k); err != nil {
				t.Fatal(err)
			}
		}
	}
	if stub.perKindCalls.Load() != 0 {
		t.Fatalf("warmed per-kind cache missed: %d underlying calls", stub.perKindCalls.Load())
	}

	for i := 0; i < 4; i++ {
		if _, err := c.StepResultRef(ctx, "job-1", "pages"); err != nil {
			t.Fatal(err)
		}
	}
	if stub.refCalls.Load() != 1 {
		t.Fatalf("StepResultRef called %d times, want 1", stub.refCalls.Load())
	}
}

func TestRequestJobCacheConcurrentSingleFlightAndFallback(t *testing.T) {
	stub := &countingJobStoreStub{batchOK: false}
	c := newRequestJobCache(stub)
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows, err := c.ListSucceededByKind(ctx, "t1", "p1", pipeline.KindNarration)
			if err != nil || len(rows) != 1 {
				t.Errorf("concurrent read failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if stub.perKindCalls.Load() != 1 {
		t.Fatalf("12 concurrent readers caused %d DB calls, want 1", stub.perKindCalls.Load())
	}
	// 不支持批量接口时退化为逐 key 查询；已缓存的 p1+narration 不重复查。
	rows, err := c.listSucceededByKinds(ctx, "t1", []string{"p1"}, []pipeline.JobKind{pipeline.KindNarration, pipeline.KindParse})
	if err != nil || len(rows) != 2 {
		t.Fatalf("fallback list rows=%d err=%v", len(rows), err)
	}
	if stub.perKindCalls.Load() != 2 {
		t.Fatalf("fallback expected 2 underlying calls total, got %d", stub.perKindCalls.Load())
	}
}
