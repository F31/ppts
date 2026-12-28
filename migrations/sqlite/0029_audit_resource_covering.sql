CREATE INDEX IF NOT EXISTS idx_audit_tenant_action_type_resource
    ON audit_events(tenant_id, action, resource_type, resource_id);
