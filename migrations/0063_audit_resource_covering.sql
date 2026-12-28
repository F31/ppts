-- 覆盖 /artifacts 等按 resource_id 聚合计数的查询（tenant_id, action, resource_type, resource_id），
-- 使 COUNT(*) GROUP BY resource_id 走索引覆盖扫描而非回表/过滤非索引列。
CREATE INDEX IF NOT EXISTS idx_audit_tenant_action_type_resource
    ON audit_events(tenant_id, action, resource_type, resource_id);
