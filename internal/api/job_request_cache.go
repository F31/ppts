package api

import (
	"context"
	"sync"

	"github.com/F31/ppts/internal/pipeline"
)

// requestJobCache 是单次请求范围内的 JobStore 只读缓存装饰器：
// 消除批量/聚合接口内跨 goroutine 或跨 helper 的重复 ListSucceededByKind / StepResultRef / LatestSucceededJob 查询。
// 只在 handler 局部包装传入，不改动共享 deps 字段（写入路径仍用原 JobStore）。

type jobMemoCall[T any] struct {
	done chan struct{}
	val  T
	err  error
}

func completedJobMemoCall[T any](val T, err error) *jobMemoCall[T] {
	ch := make(chan struct{})
	close(ch)
	return &jobMemoCall[T]{done: ch, val: val, err: err}
}

func loadJobMemo[T any](m *sync.Map, key string, fn func() (T, error)) (T, error) {
	call := &jobMemoCall[T]{done: make(chan struct{})}
	actual, loaded := m.LoadOrStore(key, call)
	if loaded {
		c := actual.(*jobMemoCall[T])
		<-c.done
		return c.val, c.err
	}
	call.val, call.err = fn()
	close(call.done)
	return call.val, call.err
}

type requestJobCache struct {
	JobStore
	kindCalls   sync.Map // key: tenant\0pid\0kind -> *jobMemoCall[[]*pipeline.Job]
	latestCalls sync.Map // key: tenant\0pid\0kind -> *jobMemoCall[*pipeline.Job]
	refCalls    sync.Map // key: jobID\0stepType -> *jobMemoCall[string]
}

func newRequestJobCache(jobs JobStore) *requestJobCache {
	return &requestJobCache{JobStore: jobs}
}

func jobKindCacheKey(tenantID, projectID string, kind pipeline.JobKind) string {
	return tenantID + "\x00" + projectID + "\x00" + string(kind)
}

func (c *requestJobCache) ListSucceededByKind(ctx context.Context, tenantID, projectID string, kind pipeline.JobKind) ([]*pipeline.Job, error) {
	return loadJobMemo(&c.kindCalls, jobKindCacheKey(tenantID, projectID, kind), func() ([]*pipeline.Job, error) {
		return c.JobStore.ListSucceededByKind(ctx, tenantID, projectID, kind)
	})
}

func (c *requestJobCache) LatestSucceededJob(ctx context.Context, tenantID, projectID, kind string) (*pipeline.Job, error) {
	return loadJobMemo(&c.latestCalls, tenantID+"\x00"+projectID+"\x00"+kind, func() (*pipeline.Job, error) {
		return c.JobStore.LatestSucceededJob(ctx, tenantID, projectID, kind)
	})
}

func (c *requestJobCache) StepResultRef(ctx context.Context, jobID, stepType string) (string, error) {
	return loadJobMemo(&c.refCalls, jobID+"\x00"+stepType, func() (string, error) {
		return c.JobStore.StepResultRef(ctx, jobID, stepType)
	})
}

type succeededKindsBatchStore interface {
	ListSucceededByKinds(ctx context.Context, tenantID string, projectIDs []string, kinds []pipeline.JobKind) ([]*pipeline.Job, error)
}

// listSucceededByKinds 先用底层批量 SQL 一次补齐未缓存的 (project, kind) 对（含空结果）并回填缓存，
// 再统一从缓存读取返回；底层不支持批量接口时自动退化为逐个单 kind 查询并缓存。
func (c *requestJobCache) listSucceededByKinds(ctx context.Context, tenantID string, projectIDs []string, kinds []pipeline.JobKind) ([]*pipeline.Job, error) {
	type pair struct {
		pid  string
		kind pipeline.JobKind
	}
	pairs := make([]pair, 0, len(projectIDs)*len(kinds))
	seen := make(map[pair]bool)
	for _, pid := range projectIDs {
		for _, k := range kinds {
			pr := pair{pid: pid, kind: k}
			if !seen[pr] {
				seen[pr] = true
				pairs = append(pairs, pr)
			}
		}
	}

	missing := make([]pair, 0, len(pairs))
	for _, pr := range pairs {
		if _, ok := c.kindCalls.Load(jobKindCacheKey(tenantID, pr.pid, pr.kind)); !ok {
			missing = append(missing, pr)
		}
	}

	if len(missing) > 0 {
		if batchStore, ok := c.JobStore.(succeededKindsBatchStore); ok {
			missPids := make([]string, 0, len(missing))
			pidInMiss := make(map[string]bool, len(missing))
			missKinds := make([]pipeline.JobKind, 0, len(missing))
			kindInMiss := make(map[pipeline.JobKind]bool, len(missing))
			for _, pr := range missing {
				if !pidInMiss[pr.pid] {
					pidInMiss[pr.pid] = true
					missPids = append(missPids, pr.pid)
				}
				if !kindInMiss[pr.kind] {
					kindInMiss[pr.kind] = true
					missKinds = append(missKinds, pr.kind)
				}
			}
			if rows, err := batchStore.ListSucceededByKinds(ctx, tenantID, missPids, missKinds); err == nil {
				grouped := make(map[pair][]*pipeline.Job, len(missing))
				for _, pr := range missing {
					grouped[pr] = []*pipeline.Job{}
				}
				for _, j := range rows {
					if j == nil {
						continue
					}
					grp := pair{pid: j.ProjectID, kind: j.Kind}
					if list, isMissingPair := grouped[grp]; isMissingPair {
						grouped[grp] = append(list, j)
					}
				}
				for _, pr := range missing {
					key := jobKindCacheKey(tenantID, pr.pid, pr.kind)
					c.kindCalls.LoadOrStore(key, completedJobMemoCall(grouped[pr], nil))
				}
			}
		}
	}

	out := []*pipeline.Job{}
	for _, pr := range pairs {
		rows, err := c.ListSucceededByKind(ctx, tenantID, pr.pid, pr.kind)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
	}
	return out, nil
}
