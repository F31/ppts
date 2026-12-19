-- 0062_unify_custom_http_gateways.sql
-- 把历史 TTS / ASR 网关配置统一迁移到 custom_http 协议（内置适配器已移除）：
--   - TTS：siliconflow / openai_compatible -> custom_http（/v1/audio/speech，WAV 二进制响应）；
--     siliconflow 行附带远端克隆上传映射（/v1/uploads/audio/voice），空音色补默认模型前缀音色；
--   - ASR：siliconflow / openai_compatible -> custom_http（multipart /v1/audio/transcriptions，取 text）；
--   - voice_clones 空绑定/旧协议：回填当时生效的默认 TTS 网关名与协议，删除历史兼容分支后仍可解析。
--
-- 仅迁移 options 仍为空对象的旧协议行；已有自定义 options 的行保持原样。

UPDATE model_gateways
SET provider = 'custom_http',
    voice = CASE
        WHEN kind = 'tts' AND provider = 'siliconflow' AND btrim(voice) = '' THEN model || ':alex'
        ELSE voice
    END,
    options = CASE
        WHEN kind = 'tts' AND provider = 'siliconflow' THEN $json$
        {
          "path": "/v1/audio/speech",
          "method": "POST",
          "requestFormat": "json",
          "requestTemplate": "{\"model\":\"{{model}}\",\"input\":\"{{text}}\",\"voice\":\"{{voice}}\",\"response_format\":\"wav\",\"speed\":\"{{speed}}\"}",
          "responseType": "binary",
          "authHeader": "Authorization",
          "authPrefix": "Bearer ",
          "clonePath": "/v1/uploads/audio/voice",
          "cloneMethod": "POST",
          "cloneRequestTemplate": "{\"model\":\"{{model}}\",\"customName\":\"{{name}}\",\"text\":\"{{text}}\"}",
          "cloneFileField": "file",
          "cloneResponsePath": "uri"
        }
        $json$::jsonb
        WHEN kind = 'tts' THEN $json$
        {
          "path": "/v1/audio/speech",
          "method": "POST",
          "requestFormat": "json",
          "requestTemplate": "{\"model\":\"{{model}}\",\"input\":\"{{text}}\",\"voice\":\"{{voice}}\",\"response_format\":\"wav\",\"speed\":\"{{speed}}\"}",
          "responseType": "binary",
          "authHeader": "Authorization",
          "authPrefix": "Bearer "
        }
        $json$::jsonb
        WHEN kind = 'asr' THEN $json$
        {
          "path": "/v1/audio/transcriptions",
          "method": "POST",
          "requestFormat": "multipart",
          "requestTemplate": "{\"model\":\"{{model}}\"}",
          "fileField": "file",
          "responseType": "json_text",
          "responsePath": "text",
          "authHeader": "Authorization",
          "authPrefix": "Bearer "
        }
        $json$::jsonb
        ELSE options
    END,
    updated_at = now()
WHERE kind IN ('tts', 'asr')
  AND provider IN ('siliconflow', 'openai_compatible')
  AND (options IS NULL OR options = '{}'::jsonb);

-- 回填 voice_clones 的空网关绑定：优先同租户默认 TTS 网关，其次平台默认网关。
UPDATE voice_clones
SET gateway_name = COALESCE((
        SELECT g.name FROM model_gateways g
        WHERE g.kind = 'tts' AND g.enabled AND g.is_default
          AND g.tenant_id IN (voice_clones.tenant_id, '00000000-0000-0000-0000-000000000000')
        ORDER BY (g.tenant_id = voice_clones.tenant_id) DESC, g.name
        LIMIT 1
    ), ''),
    protocol = COALESCE((
        SELECT g.provider FROM model_gateways g
        WHERE g.kind = 'tts' AND g.enabled AND g.is_default
          AND g.tenant_id IN (voice_clones.tenant_id, '00000000-0000-0000-0000-000000000000')
        ORDER BY (g.tenant_id = voice_clones.tenant_id) DESC, g.name
        LIMIT 1
    ), '')
WHERE btrim(COALESCE(gateway_name, '')) = '';

-- 已有网关名但协议为空的行，按对应网关补齐协议。
UPDATE voice_clones
SET protocol = COALESCE((
        SELECT g.provider FROM model_gateways g
        WHERE g.kind = 'tts' AND g.name = voice_clones.gateway_name
          AND g.tenant_id IN (voice_clones.tenant_id, '00000000-0000-0000-0000-000000000000')
        ORDER BY (g.tenant_id = voice_clones.tenant_id) DESC
        LIMIT 1
    ), '')
WHERE btrim(COALESCE(gateway_name, '')) <> ''
  AND btrim(COALESCE(protocol, '')) = '';

-- 历史协议快照（siliconflow / openai_compatible）统一为 custom_http，避免绑定校验误报协议变化。
UPDATE voice_clones
SET protocol = 'custom_http'
WHERE protocol IN ('siliconflow', 'openai_compatible');
