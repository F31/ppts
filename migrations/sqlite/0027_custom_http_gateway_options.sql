-- 模型网关新增协议级选项（custom_http 请求模板/响应字段提取，JSON 文本）。
ALTER TABLE model_gateways ADD COLUMN options TEXT NOT NULL DEFAULT '{}';
