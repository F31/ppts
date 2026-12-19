-- 0028_unify_custom_http_gateways.sql
-- SQLite 同步迁移：旧 TTS / ASR 协议行改为 custom_http 并写入默认请求映射；
-- voice_clones 的空绑定回填为生效的默认 TTS 网关（优先本租户，其次平台），旧协议快照归一到 custom_http。

UPDATE model_gateways
SET provider = 'custom_http',
    voice = CASE
        WHEN kind = 'tts' AND provider = 'siliconflow' AND trim(voice) = '' THEN model || ':alex'
        ELSE voice
    END,
    options = CASE
        WHEN kind = 'tts' AND provider = 'siliconflow' THEN '{"path":"/v1/audio/speech","method":"POST","requestFormat":"json","requestTemplate":"{\"model\":\"{{model}}\",\"input\":\"{{text}}\",\"voice\":\"{{voice}}\",\"response_format\":\"wav\",\"speed\":\"{{speed}}\"}","responseType":"binary","authHeader":"Authorization","authPrefix":"Bearer ","clonePath":"/v1/uploads/audio/voice","cloneMethod":"POST","cloneRequestTemplate":"{\"model\":\"{{model}}\",\"customName\":\"{{name}}\",\"text\":\"{{text}}\"}","cloneFileField":"file","cloneResponsePath":"uri"}'
        WHEN kind = 'tts' THEN '{"path":"/v1/audio/speech","method":"POST","requestFormat":"json","requestTemplate":"{\"model\":\"{{model}}\",\"input\":\"{{text}}\",\"voice\":\"{{voice}}\",\"response_format\":\"wav\",\"speed\":\"{{speed}}\"}","responseType":"binary","authHeader":"Authorization","authPrefix":"Bearer "}'
        WHEN kind = 'asr' THEN '{"path":"/v1/audio/transcriptions","method":"POST","requestFormat":"multipart","requestTemplate":"{\"model\":\"{{model}}\"}","fileField":"file","responseType":"json_text","responsePath":"text","authHeader":"Authorization","authPrefix":"Bearer "}'
        ELSE options
    END
WHERE kind IN ('tts', 'asr')
  AND provider IN ('siliconflow', 'openai_compatible')
  AND (options IS NULL OR options = '' OR options = '{}');

UPDATE voice_clones
SET gateway_name = COALESCE(
        (SELECT name FROM model_gateways
         WHERE kind = 'tts' AND enabled = 1 AND is_default = 1
           AND tenant_id = voice_clones.tenant_id),
        (SELECT name FROM model_gateways
         WHERE kind = 'tts' AND enabled = 1 AND is_default = 1
           AND tenant_id = '00000000-0000-0000-0000-000000000000'),
        ''),
    protocol = COALESCE(
        (SELECT provider FROM model_gateways
         WHERE kind = 'tts' AND enabled = 1 AND is_default = 1
           AND tenant_id = voice_clones.tenant_id),
        (SELECT provider FROM model_gateways
         WHERE kind = 'tts' AND enabled = 1 AND is_default = 1
           AND tenant_id = '00000000-0000-0000-0000-000000000000'),
        '')
WHERE trim(COALESCE(gateway_name, '')) = '';

UPDATE voice_clones
SET protocol = COALESCE(
        (SELECT provider FROM model_gateways
         WHERE kind = 'tts' AND name = voice_clones.gateway_name
           AND tenant_id = voice_clones.tenant_id),
        (SELECT provider FROM model_gateways
         WHERE kind = 'tts' AND name = voice_clones.gateway_name
           AND tenant_id = '00000000-0000-0000-0000-000000000000'),
        '')
WHERE trim(COALESCE(gateway_name, '')) <> ''
  AND trim(COALESCE(protocol, '')) = '';

UPDATE voice_clones
SET protocol = 'custom_http'
WHERE protocol IN ('siliconflow', 'openai_compatible');
