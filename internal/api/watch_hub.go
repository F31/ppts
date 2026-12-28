package api

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"

	pptsv1 "github.com/F31/ppts/gen/ppts/v1"
	"github.com/F31/ppts/internal/pipeline"
)

// jobWatchHub 按 (tenant, project) 共享一条 EventsSince 轮询泵：
// 同一项目 N 条 WatchEvents 流只产生 1 次周期性 SQL 查询（而非原每连接 500ms 各查一次 = 2N QPS）。
// 历史环缓冲为晚加入/断线重连订阅者提供即时回放；慢订阅者非阻塞丢弃通道而不拖慢他人，客户端按游标重连补齐。
const watchHistoryLimit = 2048

var errWatchCatchUpTooOld = errors.New("watch cursor older than replay buffer")

type jobWatchBatch struct {
	events []pipeline.JobEvent
	err    error
}

type jobWatchSub struct {
	ch            chan jobWatchBatch
	topic         *jobWatchTopic
	lastDelivered int64 // 仅由 hub.mu 保护读写
	closeOnce     sync.Once
	unsubOnce     sync.Once
}

func (s *jobWatchSub) closeCh() { s.closeOnce.Do(func() { close(s.ch) }) }

func (s *jobWatchSub) unsubscribe() {
	s.unsubOnce.Do(func() {
		if t := s.topic; t != nil {
			t.hub.removeSub(t, s)
		}
	})
}

type jobWatchTopic struct {
	hub       *jobWatchHub
	tenantID  string
	projectID string
	subs      map[*jobWatchSub]struct{}
	lastSeq   int64
	history   []pipeline.JobEvent
	closed    bool
	stopCh    chan struct{}
	doneCh    chan struct{}
}

type jobWatchHub struct {
	mu       sync.Mutex
	watcher  JobWatcher
	interval time.Duration
	topics   map[string]*jobWatchTopic
}

func newJobWatchHub(watcher JobWatcher) *jobWatchHub {
	return &jobWatchHub{
		watcher:  watcher,
		interval: watchEventsPollInterval,
		topics:   make(map[string]*jobWatchTopic),
	}
}

func jobWatchTopicKey(tenantID, projectID string) string { return tenantID + "\x00" + projectID }

func (h *jobWatchHub) subscribe(tenantID, projectID string, afterSeq int64) (*jobWatchSub, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	key := jobWatchTopicKey(tenantID, projectID)
	t := h.topics[key]
	if t == nil {
		t = &jobWatchTopic{
			hub: h, tenantID: tenantID, projectID: projectID,
			subs: make(map[*jobWatchSub]struct{}), lastSeq: afterSeq,
			stopCh: make(chan struct{}), doneCh: make(chan struct{}),
		}
		h.topics[key] = t
	}
	if len(t.history) > 0 {
		if afterSeq < t.history[0].Seq-1 {
			return nil, errWatchCatchUpTooOld
		}
	} else if afterSeq < t.lastSeq {
		return nil, errWatchCatchUpTooOld
	}

	// 先算好回放再按容量建缓冲：回放与随后泵入的事件严格按序进入同一 channel，不会丢首段事件。
	replay := make([]pipeline.JobEvent, 0, 16)
	for _, ev := range t.history {
		if ev.Seq > afterSeq {
			replay = append(replay, ev)
		}
	}
	sub := &jobWatchSub{ch: make(chan jobWatchBatch, len(replay)+256), topic: t, lastDelivered: afterSeq}
	if len(replay) > 0 {
		sub.ch <- jobWatchBatch{events: replay}
		sub.lastDelivered = replay[len(replay)-1].Seq
	}
	t.subs[sub] = struct{}{}
	if len(t.subs) == 1 {
		go t.run()
	}
	return sub, nil
}

func (h *jobWatchHub) removeSub(t *jobWatchTopic, sub *jobWatchSub) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := t.subs[sub]; !ok {
		return
	}
	delete(t.subs, sub)
	sub.closeCh()
	if len(t.subs) == 0 && !t.closed {
		t.closed = true
		delete(h.topics, jobWatchTopicKey(t.tenantID, t.projectID))
		close(t.stopCh)
	}
}

// stopTopicLocked 停止整个 topic（泵错误时）：向所有订阅者投递错误后关闭其通道，移除 topic。
func (h *jobWatchHub) stopTopicLocked(t *jobWatchTopic, err error) {
	if t.closed {
		return
	}
	for sub := range t.subs {
		select {
		case sub.ch <- jobWatchBatch{err: err}:
		default:
		}
		delete(t.subs, sub)
		sub.closeCh()
	}
	t.closed = true
	delete(h.topics, jobWatchTopicKey(t.tenantID, t.projectID))
	close(t.stopCh)
}

func (t *jobWatchTopic) run() {
	defer close(t.doneCh)
	ticker := time.NewTicker(t.hub.interval)
	defer ticker.Stop()
	for {
		if !t.pollOnce() {
			return
		}
		select {
		case <-t.stopCh:
			return
		case <-ticker.C:
		}
	}
}

func (t *jobWatchTopic) pollOnce() bool {
	h := t.hub
	h.mu.Lock()
	if t.closed {
		h.mu.Unlock()
		return false
	}
	last := t.lastSeq
	h.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	events, err := h.watcher.EventsSince(ctx, t.tenantID, t.projectID, last, 200)
	cancel()
	if err != nil {
		h.mu.Lock()
		h.stopTopicLocked(t, err)
		h.mu.Unlock()
		return false
	}
	if len(events) == 0 {
		return true
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if t.closed {
		return false
	}
	t.history = append(t.history, events...)
	if len(t.history) > watchHistoryLimit {
		drop := len(t.history) - watchHistoryLimit
		copy(t.history, t.history[drop:])
		t.history = t.history[:watchHistoryLimit]
	}
	maxSeq := last
	for _, ev := range events {
		if ev.Seq > maxSeq {
			maxSeq = ev.Seq
		}
	}
	t.lastSeq = maxSeq

	for sub := range t.subs {
		fresh := make([]pipeline.JobEvent, 0, len(events))
		subMax := sub.lastDelivered
		for _, ev := range events {
			if ev.Seq > sub.lastDelivered {
				fresh = append(fresh, ev)
				if ev.Seq > subMax {
					subMax = ev.Seq
				}
			}
		}
		if len(fresh) == 0 {
			continue
		}
		select {
		case sub.ch <- jobWatchBatch{events: fresh}:
			sub.lastDelivered = subMax
		default:
			// 慢消费者缓冲满：移除并关闭该订阅者通道，流返回中断错误由客户端按游标重连。
			delete(t.subs, sub)
			sub.closeCh()
		}
	}
	if len(t.subs) == 0 && !t.closed {
		t.closed = true
		delete(h.topics, jobWatchTopicKey(t.tenantID, t.projectID))
		close(t.stopCh)
		return false
	}
	return true
}

// watchEventsStream 先走共享 hub；仅当游标早于回放缓冲（极端长时间断线）时退回旧单流轮询兜底。
func (s *JobService) watchEventsStream(ctx context.Context, tenantID, projectID string, afterSeq int64, watcher JobWatcher, stream *connect.ServerStream[pptsv1.JobEvent]) error {
	if s.watchHub != nil {
		sub, err := s.watchHub.subscribe(tenantID, projectID, afterSeq)
		if err == nil {
			defer sub.unsubscribe()
			for {
				select {
				case <-ctx.Done():
					return nil
				case batch, ok := <-sub.ch:
					if !ok {
						return connect.NewError(connect.CodeUnavailable, errors.New("watch stream interrupted"))
					}
					if batch.err != nil {
						return jobError(batch.err)
					}
					for _, ev := range batch.events {
						if ev.Seq <= afterSeq {
							continue
						}
						if err := stream.Send(&pptsv1.JobEvent{Seq: ev.Seq, Job: toProtoJob(ev.Job)}); err != nil {
							return err
						}
						afterSeq = ev.Seq
					}
				}
			}
		}
		if !errors.Is(err, errWatchCatchUpTooOld) {
			return jobError(err)
		}
	}

	// 兜底：原单连接轮询路径（游标超出 hub 回放窗口或测试直构未装配 hub 时）。
	ticker := time.NewTicker(watchEventsPollInterval)
	defer ticker.Stop()
	for {
		events, err := watcher.EventsSince(ctx, tenantID, projectID, afterSeq, 200)
		if err != nil {
			return jobError(err)
		}
		for _, ev := range events {
			if ev.Seq <= afterSeq {
				continue
			}
			if err := stream.Send(&pptsv1.JobEvent{Seq: ev.Seq, Job: toProtoJob(ev.Job)}); err != nil {
				return err
			}
			afterSeq = ev.Seq
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
