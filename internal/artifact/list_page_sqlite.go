package artifact

import (
	"context"
	"database/sql"
	"time"

	"github.com/F31/ppts/internal/db"
)

// ListPage 按 (created_at DESC, id DESC) keyset 分页返回跨项目成品列表。
func (s *SQLiteStore) ListPage(ctx context.Context, tenantID string, cursorTime *time.Time, cursorID string, limit int) ([]*Artifact, bool, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	var rows *sql.Rows
	var err error
	if cursorTime != nil && cursorID != "" {
		ts := db.FormatTime(*cursorTime)
		rows, err = s.db.QueryContext(ctx,
			`SELECT `+artifactColumnsA+`, COALESCE(p.title, '')
			 FROM artifacts a LEFT JOIN projects p ON p.id = a.project_id AND p.tenant_id = a.tenant_id
			 WHERE a.tenant_id = ? AND (a.created_at < ? OR (a.created_at = ? AND a.id < ?))
			 ORDER BY a.created_at DESC, a.id DESC LIMIT ?`, tenantID, ts, ts, cursorID, limit+1)
	} else {
		rows, err = s.db.QueryContext(ctx,
			`SELECT `+artifactColumnsA+`, COALESCE(p.title, '')
			 FROM artifacts a LEFT JOIN projects p ON p.id = a.project_id AND p.tenant_id = a.tenant_id
			 WHERE a.tenant_id = ? ORDER BY a.created_at DESC, a.id DESC LIMIT ?`, tenantID, limit+1)
	}
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	items := make([]*Artifact, 0, limit)
	for rows.Next() {
		var a Artifact
		var format, created string
		if err := rows.Scan(&a.ID, &a.TenantID, &a.ProjectID, &a.SnapshotHash, &format,
			&a.ObjectKey, &a.ContentHash, &a.SizeBytes, &a.DurationMS, &a.TimelineKey, &created, &a.SourceRevisionNo, &a.SourceDisplayName, &a.DisplayOffsetMs, &a.ProjectName); err != nil {
			return nil, false, err
		}
		a.Format = Format(format)
		a.CreatedAt = db.ParseTime(created)
		items = append(items, &a)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	return items, hasMore, nil
}
