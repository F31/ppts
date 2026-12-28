-- 组织成员邮箱邀请（0064）
--
-- 模型约束：credentials.email 全局唯一，一个邮箱只绑定一个 home tenant；JWT 的 tid
-- 在签发时固定为该租户。因此不能把异租户已注册邮箱直接塞进 tenant_members（对方 JWT
-- 仍指向旧租户，永远进不来）。本表只服务「未注册邮箱受邀加入组织」：
--   - 管理端创建邀请，返回带随机 token 的 /invite/{token} 链接（可选邮件发送）；
--   - 受邀人匿名凭 token 读取最小信息（anon_read 策略只放行 pending 且未过期行），
--     设置密码后在同一事务内落入受邀 tenant_id、写 users/credentials/tenant_members
--     并消费邀请；之后签发的 JWT 天然属于该组织租户。
--   - 已注册且属于其他 home tenant 的邮箱由应用层明确 409 拒绝，不静默造假成员行。

CREATE TABLE IF NOT EXISTS tenant_invitations (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   uuid NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    email       text NOT NULL,
    role        text NOT NULL CHECK (role IN ('admin', 'editor', 'reviewer', 'viewer')),
    token       text NOT NULL UNIQUE,
    invited_by  text NOT NULL,
    status      text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'accepted', 'revoked')),
    expires_at  timestamptz NOT NULL,
    accepted_by text,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_tenant_invitations_tenant ON tenant_invitations (tenant_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_tenant_invitations_pending_email
    ON tenant_invitations (tenant_id, lower(email)) WHERE status = 'pending';

ALTER TABLE tenant_invitations ENABLE ROW LEVEL SECURITY;
ALTER TABLE tenant_invitations FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS tenant_isolation ON tenant_invitations;
CREATE POLICY tenant_isolation ON tenant_invitations
    USING (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid)
    WITH CHECK (tenant_id = NULLIF(current_setting('app.tenant_id', true), '')::uuid);

-- 匿名只读：与 project_share_links 的 anon_read 同范式（permissive 策略 OR 关系）。
-- 只有持 192-bit 随机 token 的链接访问者能命中对应行；token 列本身由不可猜随机串保证。
DROP POLICY IF EXISTS anon_read ON tenant_invitations;
CREATE POLICY anon_read ON tenant_invitations
    FOR SELECT
    USING (status = 'pending' AND expires_at > now());

GRANT SELECT, INSERT, UPDATE, DELETE ON tenant_invitations TO ppts_app;

DO $$
BEGIN
    IF current_database() = 'ppts_test' THEN
        GRANT TRUNCATE ON tenant_invitations TO ppts_app;
    END IF;
END $$;
