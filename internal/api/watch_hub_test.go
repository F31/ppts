package api

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/F31/ppts/internal/pipeline"
)

type fakeJobWatcher struct {
	mu        sync.Mutex
	events    []pipeline.JobEvent
	nonEmptyQ int
}

func (f *fakeJobWatcher) EventsSince(_ context.Context, _, _ string, afterSeq int64, limit int) ([]pipeline.JobEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []pipeline.JobEvent{}
	for _, e := range f.events {
		if e.Seq > afterSeq {
			out = append(out, e)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	if len(out) > 0 {
		f.nonEmptyQ++
	}
	return out, nil
}

func (f *fakeJobWatcher) add(seq int64, jobID string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, pipeline.JobEvent{Seq: seq, Job: &pipeline.Job{ID: jobID}})
}

func recvWatchBatch(t *testing.T, ch <-chan jobWatchBatch) jobWatchBatch {
	t.Helper()
	select {
	case b, ok := <-ch:
		if !ok {
			t.Fatal("unexpected closed subscription channel")
		}
		return b
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for watch batch")
		return jobWatchBatch{}
	}
}

func TestJobWatchHubSharesSinglePollAndReplaysFromBuffer(t *testing.T) {
	w := &fakeJobWatcher{}
	h := newJobWatchHub(w)
	h.interval = 10 * time.Millisecond

	s1, err := h.subscribe("t1", "p1", 0)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := h.subscribe("t1", "p1", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s1.unsubscribe()
	defer s2.unsubscribe()

	h.mu.Lock()
	topicCount := len(h.topics)
	h.mu.Unlock()
	if topicCount != 1 {
		t.Fatalf("two subscribers on same project created %d topics, want 1 shared topic", topicCount)
	}

	w.add(1, "job-1")
	b1 := recvWatchBatch(t, s1.ch)
	b2 := recvWatchBatch(t, s2.ch)
	if len(b1.events) != 1 || b1.events[0].Seq != 1 || len(b2.events) != 1 || b2.events[0].Seq != 1 {
		t.Fatalf("unexpected fanout batches: %+v %+v", b1, b2)
	}
	w.mu.Lock()
	nonEmpty := w.nonEmptyQ
	w.mu.Unlock()
	if nonEmpty != 1 {
		t.Fatalf("one event required %d DB result queries for 2 subscribers, want shared 1", nonEmpty)
	}

	// 晚加入的订阅者直接从环缓冲回放 seq=1，不再打 DB。
	s3, err := h.subscribe("t1", "p1", 0)
	if err != nil {
		t.Fatal(err)
	}
	b3 := recvWatchBatch(t, s3.ch)
	if len(b3.events) != 1 || b3.events[0].Seq != 1 {
		t.Fatalf("late subscriber replay mismatch: %+v", b3)
	}
	w.mu.Lock()
	nonEmptyAfterReplay := w.nonEmptyQ
	w.mu.Unlock()
	if nonEmptyAfterReplay != 1 {
		t.Fatalf("buffer replay triggered extra DB result query: %d", nonEmptyAfterReplay)
	}

	// 游标去重/分游标隔离：sub3 已消费到 seq=1，sub1/sub2 新收到 seq=2 时 sub3 只收到更新的部分。
	w.add(2, "job-2")
	if b := recvWatchBatch(t, s3.ch); len(b.events) != 1 || b.events[0].Seq != 2 {
		t.Fatalf("sub3 delta mismatch: %+v", b.events)
	}
	if b := recvWatchBatch(t, s1.ch); len(b.events) != 1 || b.events[0].Seq != 2 {
		t.Fatalf("s1 delta mismatch: %+v", b.events)
	}
	if b := recvWatchBatch(t, s2.ch); len(b.events) != 1 || b.events[0].Seq != 2 {
		t.Fatalf("s2 delta mismatch: %+v", b.events)
	}

	topic := s1.topic
	s1.unsubscribe()
	s2.unsubscribe()
	s3.unsubscribe()
	h.mu.Lock()
	leftTopics := len(h.topics)
	h.mu.Unlock()
	if leftTopics != 0 {
		t.Fatalf("all subscribers left, expected 0 topics, got %d", leftTopics)
	}
	select {
	case <-topic.doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("shared pump goroutine did not exit after last subscriber left")
	}
}

func TestJobWatchHubUnsubscribeIsIdempotent(t *testing.T) {
	h := newJobWatchHub(&fakeJobWatcher{})
	s, err := h.subscribe("t", "p", 5)
	if err != nil {
		t.Fatal(err)
	}
	s.unsubscribe()
	s.unsubscribe()
	// 退订后通道已关闭，不会阻塞或 panic。
	select {
	case _, ok := <-s.ch:
		if ok {
			t.Fatal("expected closed channel after unsubscribe")
		}
	default:
		t.Fatal("channel should be closed immediately on unsubscribe")
	}
}
