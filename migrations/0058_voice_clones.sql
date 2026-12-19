-- 我的音色：用户克隆的声纹资产（样本音频 + 参考文本 + 绑定模型）。
--
-- 隔离：tenant 由 RLS 强制；owner_user_id 在应用层校验——音色是"个人资产"，
-- 同一租户内也只能由创建者管理与选用（管理层可按需要放宽）。
-- 样本音频本体存对象存储，库内只记对象键，避免大字段进 DB。

CREATE TABLE IF NOT EXISTS voice_clones (
    id              text        NOT NULL,
    tenant_id       uuid        NOT NULL,
    owner_user_id   text        NOT NULL,
    name            text        NOT NULL,
    note            text        NOT NULL DEFAULT '',
    model           text        NOT NULL DEFAULT '',
    ref_text        text        NOT NULL DEFAULT '',
    sample_key      text        NOT NULL DEFAULT '',
    status          text        NOT NULL DEFAULT 'ready',
    usage_count     integer     NOT NULL DEFAULT 0,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, id)
);

CREATE INDEX IF NOT EXISTS voice_clones_owner_idx
    ON voice_clones (tenant_id, owner_user_id, created_at DESC);

ALTER TABLE voice_clones ENABLE ROW LEVEL SECURITY;
ALTER TABLE voice_clones FORCE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS tenant_isolation ON voice_clones;
CREATE POLICY tenant_isolation ON voice_clones
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

GRANT SELECT, INSERT, UPDATE, DELETE ON voice_clones TO ppts_app;
