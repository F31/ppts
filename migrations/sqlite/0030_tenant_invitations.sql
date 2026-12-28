-- 组织成员邮箱邀请（SQLite 同构表结构；本地单租户模式不挂载邀请路由，表保持与 PG 一致）。
CREATE TABLE IF NOT EXISTS tenant_invitations (
    id          TEXT PRIMARY KEY,
    tenant_id   TEXT NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    email       TEXT NOT NULL,
    role        TEXT NOT NULL CHECK (role IN ('admin', 'editor', 'reviewer', 'viewer')),
    token       TEXT NOT NULL UNIQUE,
    invited_by  TEXT NOT NULL,
    status      TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'revoked')),
    expires_at  TEXT NOT NULL,
    accepted_by TEXT,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_tenant_invitations_tenant ON tenant_invitations (tenant_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_tenant_invitations_pending_email
    ON tenant_invitations (tenant_id, lower(email)) WHERE status = 'pending';
