package artifact

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/F31/ppts/internal/tenant"
)

// ListPage 按 (created_at DESC, id DESC) keyset 分页返回跨项目成品列表；hasMore 指示是否还有下一页。
// 供 GET /artifacts 避免全表无界加载（旧 ListAll 保留给兼容调用方）。
func (s *PGStore) ListPage(ctx context.Context, tenantID string, cursorTime *time.Time, cursorID string, limit int) ([]*Artifact, bool, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	items := make([]*Artifact, 0, limit)
	err := tenant.Run(ctx, s.pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		var rows pgx.Rows
		var qErr error
		if cursorTime != nil && cursorID != "" {
			rows, qErr = tx.Query(ctx, `SELECT `+artifactColumnsA+`, COALESCE(p.title, '') AS project_title
				FROM artifacts a LEFT JOIN projects p ON p.id = a.project_id AND p.tenant_id = a.tenant_id
				WHERE a.tenant_id=$1 AND (a.created_at < $2 OR (a.created_at = $2 AND a.id < $3::uuid))
				ORDER BY a.created_at DESC, a.id DESC LIMIT $4`, tenantID, *cursorTime, cursorID, limit+1)
		} else {
			rows, qErr = tx.Query(ctx, `SELECT `+artifactColumnsA+`, COALESCE(p.title, '') AS project_title
				FROM artifacts a LEFT JOIN projects p ON p.id = a.project_id AND p.tenant_id = a.tenant_id
				WHERE a.tenant_id=$1 ORDER BY a.created_at DESC, a.id DESC LIMIT $2`, tenantID, limit+1)
		}
		if qErr != nil {
			return qErr
		}
		defer rows.Close()
		for rows.Next() {
			a, sErr := scanRowsWithProject(rows)
			if sErr != nil {
				return sErr
			}
			items = append(items, a)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, false, err
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, hasMore, nil
}
