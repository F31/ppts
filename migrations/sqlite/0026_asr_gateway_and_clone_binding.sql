-- 模型网关新增独立 ASR 类别：SQLite 无法修改既有 CHECK 约束 → 重建表
-- （新建 → 复制 → 删除 → 改名；model_gateways 无外键与索引依赖）。
CREATE TABLE model_gateways_new (
    tenant_id       TEXT NOT NULL,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('tts','llm','asr')),
    provider        TEXT NOT NULL DEFAULT 'openai_compatible',
    base_url        TEXT NOT NULL,
    encrypted_creds BLOB NOT NULL,
    model           TEXT NOT NULL,
    vision_model    TEXT NOT NULL DEFAULT '',
    voice           TEXT NOT NULL DEFAULT '',
    sample_rate     INTEGER NOT NULL DEFAULT 0,
    is_default      INTEGER NOT NULL DEFAULT 0,
    enabled         INTEGER NOT NULL DEFAULT 1,
    version         INTEGER NOT NULL DEFAULT 1,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    updated_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY (tenant_id, name, kind)
);

INSERT INTO model_gateways_new
    (tenant_id, name, kind, provider, base_url, encrypted_creds, model, vision_model,
     voice, sample_rate, is_default, enabled, version, created_at, updated_at)
SELECT tenant_id, name, kind, provider, base_url, encrypted_creds, model, vision_model,
       voice, sample_rate, is_default, enabled, version, created_at, updated_at
  FROM model_gateways;

DROP TABLE model_gateways;

ALTER TABLE model_gateways_new RENAME TO model_gateways;

-- 声音克隆绑定创建时的网关与协议（空值表示历史数据，按 model / 默认网关解析）。
ALTER TABLE voice_clones ADD COLUMN gateway_name TEXT NOT NULL DEFAULT '';
ALTER TABLE voice_clones ADD COLUMN protocol TEXT NOT NULL DEFAULT '';
