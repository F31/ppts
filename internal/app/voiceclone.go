package app

// 我的音色（声音克隆资产）存储。
//
// 音色是"用户级个人资产"：tenant 由 RLS/查询条件隔离，owner 由应用层校验。
// 样本音频本体不入库，只保存对象存储键（sample_key）；读取时经对象存储签名 URL
// 或后端代理访问，避免大字段进 DB 与跨租户泄漏。

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/F31/ppts/internal/tenant"
)

// VoiceCloneStatus 是克隆音色的生命周期状态。
type VoiceCloneStatus string

const (
	VoiceCloneReady      VoiceCloneStatus = "ready"
	VoiceCloneGenerating VoiceCloneStatus = "generating"
	VoiceCloneFailed     VoiceCloneStatus = "failed"
)

// VoiceClone 是一条用户克隆音色资产。
type VoiceClone struct {
	ID          string `json:"id"`
	TenantID    string `json:"tenantId"`
	OwnerUserID string `json:"ownerUserId"`
	Name        string `json:"name"`
	Note        string `json:"note"`
	Model       string `json:"model"`
	RefText     string `json:"refText"`
	SampleKey   string `json:"sampleKey"`
	// RemoteVoiceID 是供应商侧已注册的克隆音色 ID（如 SiliconFlow 的 speech:... uri）；
	// 为空表示本地 CosyVoice 零样本模式（每次合成注入参考音频）。
	RemoteVoiceID string `json:"remoteVoiceId,omitempty"`
	// GatewayName 是创建/试听该克隆音色绑定的 TTS 网关名（为空表示历史数据或测试替身，
	// 按 Model / 默认 TTS 网关解析）；切换默认网关不影响已绑定音色。
	GatewayName string `json:"gatewayName,omitempty"`
	// Protocol 是创建时的协议快照（如 siliconflow / cosyvoice），用于校验绑定网关仍兼容该克隆方式。
	Protocol   string           `json:"protocol,omitempty"`
	Status     VoiceCloneStatus `json:"status"`
	UsageCount int              `json:"usageCount"`
	CreatedAt  time.Time        `json:"createdAt"`
	UpdatedAt  time.Time        `json:"updatedAt"`
}

// VoiceCloneStore 持久化用户克隆音色资产。
type VoiceCloneStore interface {
	List(ctx context.Context, tenantID, ownerUserID string) ([]VoiceClone, error)
	Get(ctx context.Context, tenantID, id string) (VoiceClone, error)
	Create(ctx context.Context, clone VoiceClone) error
	Rename(ctx context.Context, tenantID, id, name, note string) error
	SetStatus(ctx context.Context, tenantID, id string, status VoiceCloneStatus) error
	Delete(ctx context.Context, tenantID, id string) error
	BumpUsage(ctx context.Context, tenantID, id string) error
}

var (
	// ErrVoiceCloneNotFound 表示音色不存在或不属于当前租户。
	ErrVoiceCloneNotFound = errors.New("voiceclone: not found")
	// ErrVoiceCloneForbidden 表示音色不属于当前用户。
	ErrVoiceCloneForbidden = errors.New("voiceclone: not owned by current user")
)

type voiceClonePGStore struct{ pool *pgxpool.Pool }
type voiceCloneSQLiteStore struct{ db *sql.DB }

func NewVoiceCloneStore(pool *pgxpool.Pool) VoiceCloneStore {
	return &voiceClonePGStore{pool: pool}
}
func NewSQLiteVoiceCloneStore(db *sql.DB) VoiceCloneStore {
	return &voiceCloneSQLiteStore{db: db}
}

// normalize 保证状态取值合法、文本不超长、ID 前缀正确。
func normalizeVoiceClone(c VoiceClone) VoiceClone {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		c.Name = "我的声音"
	}
	if len([]rune(c.Name)) > 20 {
		c.Name = string([]rune(c.Name)[:20])
	}
	if c.Note = strings.TrimSpace(c.Note); len([]rune(c.Note)) > 80 {
		c.Note = string([]rune(c.Note)[:80])
	}
	if c.RefText = strings.TrimSpace(c.RefText); len([]rune(c.RefText)) > 200 {
		c.RefText = string([]rune(c.RefText)[:200])
	}
	c.RemoteVoiceID = strings.TrimSpace(c.RemoteVoiceID)
	c.GatewayName = strings.TrimSpace(c.GatewayName)
	c.Protocol = strings.ToLower(strings.TrimSpace(c.Protocol))
	if !strings.HasPrefix(c.ID, "clone:") {
		c.ID = "clone:" + c.ID
	}
	switch c.Status {
	case VoiceCloneReady, VoiceCloneGenerating, VoiceCloneFailed:
	default:
		c.Status = VoiceCloneReady
	}
	return c
}

const voiceCloneCols = `id, owner_user_id, name, note, model, ref_text, sample_key, remote_voice_id, gateway_name, protocol, status, usage_count, created_at, updated_at`

func scanVoiceClonePG(row pgx.Row) (VoiceClone, error) {
	var c VoiceClone
	var status string
	err := row.Scan(&c.ID, &c.OwnerUserID, &c.Name, &c.Note, &c.Model, &c.RefText,
		&c.SampleKey, &c.RemoteVoiceID, &c.GatewayName, &c.Protocol, &status, &c.UsageCount, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return VoiceClone{}, err
	}
	c.Status = VoiceCloneStatus(status)
	return c, nil
}

func (s *voiceClonePGStore) List(ctx context.Context, tenantID, ownerUserID string) ([]VoiceClone, error) {
	out := []VoiceClone{}
	err := tenant.Run(ctx, s.pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+voiceCloneCols+` FROM voice_clones
			WHERE tenant_id = $1 AND owner_user_id = $2 ORDER BY created_at DESC`, tenantID, ownerUserID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			c, err := scanVoiceClonePG(rows)
			if err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	return out, err
}

func (s *voiceClonePGStore) Get(ctx context.Context, tenantID, id string) (VoiceClone, error) {
	var out VoiceClone
	err := tenant.Run(ctx, s.pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		c, err := scanVoiceClonePG(tx.QueryRow(ctx, `SELECT `+voiceCloneCols+` FROM voice_clones
			WHERE tenant_id = $1 AND id = $2`, tenantID, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrVoiceCloneNotFound
		}
		if err != nil {
			return err
		}
		out = c
		return nil
	})
	return out, err
}

func (s *voiceClonePGStore) Create(ctx context.Context, c VoiceClone) error {
	c = normalizeVoiceClone(c)
	return tenant.Run(ctx, s.pool, c.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO voice_clones
			(tenant_id, `+voiceCloneCols+`)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, now(), now())
			ON CONFLICT (tenant_id, id) DO UPDATE SET
				name = EXCLUDED.name, note = EXCLUDED.note, model = EXCLUDED.model,
				ref_text = EXCLUDED.ref_text, sample_key = EXCLUDED.sample_key,
				remote_voice_id = EXCLUDED.remote_voice_id,
				gateway_name = EXCLUDED.gateway_name, protocol = EXCLUDED.protocol,
				status = EXCLUDED.status, updated_at = now()`,
			c.TenantID, c.ID, c.OwnerUserID, c.Name, c.Note, c.Model, c.RefText,
			c.SampleKey, c.RemoteVoiceID, c.GatewayName, c.Protocol, string(c.Status), c.UsageCount)
		return err
	})
}

func (s *voiceClonePGStore) Rename(ctx context.Context, tenantID, id, name, note string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("voiceclone: name required")
	}
	if len([]rune(name)) > 20 {
		name = string([]rune(name)[:20])
	}
	return tenant.Run(ctx, s.pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE voice_clones SET name = $1, note = $2, updated_at = now()
			WHERE tenant_id = $3 AND id = $4`, name, strings.TrimSpace(note), tenantID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrVoiceCloneNotFound
		}
		return nil
	})
}

func (s *voiceClonePGStore) SetStatus(ctx context.Context, tenantID, id string, status VoiceCloneStatus) error {
	return tenant.Run(ctx, s.pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE voice_clones SET status = $1, updated_at = now()
			WHERE tenant_id = $2 AND id = $3`, string(status), tenantID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrVoiceCloneNotFound
		}
		return nil
	})
}

func (s *voiceClonePGStore) Delete(ctx context.Context, tenantID, id string) error {
	return tenant.Run(ctx, s.pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM voice_clones WHERE tenant_id = $1 AND id = $2`, tenantID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrVoiceCloneNotFound
		}
		return nil
	})
}

func (s *voiceClonePGStore) BumpUsage(ctx context.Context, tenantID, id string) error {
	return tenant.Run(ctx, s.pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE voice_clones SET usage_count = usage_count + 1, updated_at = now()
			WHERE tenant_id = $1 AND id = $2`, tenantID, id)
		return err
	})
}

func scanVoiceCloneSQLite(row *sql.Row) (VoiceClone, error) {
	var c VoiceClone
	var status, created, updated string
	err := row.Scan(&c.ID, &c.OwnerUserID, &c.Name, &c.Note, &c.Model, &c.RefText,
		&c.SampleKey, &c.RemoteVoiceID, &c.GatewayName, &c.Protocol, &status, &c.UsageCount, &created, &updated)
	if err != nil {
		return VoiceClone{}, err
	}
	c.Status = VoiceCloneStatus(status)
	c.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	c.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return c, nil
}

func (s *voiceCloneSQLiteStore) List(ctx context.Context, tenantID, ownerUserID string) ([]VoiceClone, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+voiceCloneCols+` FROM voice_clones
		WHERE tenant_id = ? AND owner_user_id = ? ORDER BY created_at DESC`, tenantID, ownerUserID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VoiceClone{}
	for rows.Next() {
		var c VoiceClone
		var status, created, updated string
		if err := rows.Scan(&c.ID, &c.OwnerUserID, &c.Name, &c.Note, &c.Model, &c.RefText,
			&c.SampleKey, &c.RemoteVoiceID, &c.GatewayName, &c.Protocol, &status, &c.UsageCount, &created, &updated); err != nil {
			return nil, err
		}
		c.Status = VoiceCloneStatus(status)
		c.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		c.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *voiceCloneSQLiteStore) Get(ctx context.Context, tenantID, id string) (VoiceClone, error) {
	c, err := scanVoiceCloneSQLite(s.db.QueryRowContext(ctx, `SELECT `+voiceCloneCols+` FROM voice_clones
		WHERE tenant_id = ? AND id = ?`, tenantID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return VoiceClone{}, ErrVoiceCloneNotFound
	}
	return c, err
}

func (s *voiceCloneSQLiteStore) Create(ctx context.Context, c VoiceClone) error {
	c = normalizeVoiceClone(c)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `INSERT INTO voice_clones
		(tenant_id, `+voiceCloneCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (tenant_id, id) DO UPDATE SET
			name = excluded.name, note = excluded.note, model = excluded.model,
			ref_text = excluded.ref_text, sample_key = excluded.sample_key,
			remote_voice_id = excluded.remote_voice_id,
			gateway_name = excluded.gateway_name, protocol = excluded.protocol,
			status = excluded.status, updated_at = excluded.updated_at`,
		c.TenantID, c.ID, c.OwnerUserID, c.Name, c.Note, c.Model, c.RefText,
		c.SampleKey, c.RemoteVoiceID, c.GatewayName, c.Protocol, string(c.Status), c.UsageCount, now, now)
	return err
}

func (s *voiceCloneSQLiteStore) Rename(ctx context.Context, tenantID, id, name, note string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("voiceclone: name required")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE voice_clones SET name = ?, note = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE tenant_id = ? AND id = ?`,
		name, strings.TrimSpace(note), tenantID, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrVoiceCloneNotFound
	}
	return nil
}

func (s *voiceCloneSQLiteStore) SetStatus(ctx context.Context, tenantID, id string, status VoiceCloneStatus) error {
	res, err := s.db.ExecContext(ctx, `UPDATE voice_clones SET status = ?,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE tenant_id = ? AND id = ?`,
		string(status), tenantID, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrVoiceCloneNotFound
	}
	return nil
}

func (s *voiceCloneSQLiteStore) Delete(ctx context.Context, tenantID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM voice_clones WHERE tenant_id = ? AND id = ?`, tenantID, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrVoiceCloneNotFound
	}
	return nil
}

func (s *voiceCloneSQLiteStore) BumpUsage(ctx context.Context, tenantID, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE voice_clones SET usage_count = usage_count + 1,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ','now') WHERE tenant_id = ? AND id = ?`, tenantID, id)
	return err
}

// CloneVoiceID 生成稳定的克隆音色 ID：clone:<shortHash>。
// 只用租户内唯一片段，不把 userID 明文塞进 ID（避免 ID 在 URL/日志里泄漏身份）。
func CloneVoiceID(tenantID, ownerUserID string) string {
	base := tenantID + ":" + ownerUserID + ":" + fmt.Sprintf("%d", time.Now().UnixNano())
	sum := sha256.Sum256([]byte(base))
	return "clone:" + hex.EncodeToString(sum[:6])
}
