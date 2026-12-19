-- 我的音色：用户克隆的声纹资产（SQLite 单租户）。
-- 样本音频本体存对象存储，库内只记对象键。
CREATE TABLE IF NOT EXISTS voice_clones (
    id              TEXT     NOT NULL,
    tenant_id       TEXT     NOT NULL,
    owner_user_id   TEXT     NOT NULL,
    name            TEXT     NOT NULL,
    note            TEXT     NOT NULL DEFAULT '',
    model           TEXT     NOT NULL DEFAULT '',
    ref_text        TEXT     NOT NULL DEFAULT '',
    sample_key      TEXT     NOT NULL DEFAULT '',
    status          TEXT     NOT NULL DEFAULT 'ready',
    usage_count     INTEGER  NOT NULL DEFAULT 0,
    created_at      TEXT     NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at      TEXT     NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY (tenant_id, id)
);

CREATE INDEX IF NOT EXISTS voice_clones_owner_idx
    ON voice_clones (tenant_id, owner_user_id, created_at DESC);
