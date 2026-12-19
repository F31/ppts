-- 模型网关新增协议级非机密选项（当前用于 custom_http 的请求模板与响应字段提取）。
-- JSON 对象；默认 '{}'，旧行无需回填。表级权限沿用建表迁移的 GRANT。
ALTER TABLE model_gateways
    ADD COLUMN IF NOT EXISTS options jsonb NOT NULL DEFAULT '{}'::jsonb;
