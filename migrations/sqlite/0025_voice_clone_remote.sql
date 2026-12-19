-- 声音克隆远端音色 ID（与 pg 0059 对齐）。
ALTER TABLE voice_clones ADD COLUMN remote_voice_id TEXT NOT NULL DEFAULT '';

-- 旧配置兼容：硅基流动官方地址的 TTS 行归一为 siliconflow。
UPDATE model_gateways
   SET provider = 'siliconflow'
 WHERE kind = 'tts'
   AND (provider = '' OR provider = 'openai_compatible')
   AND lower(base_url) LIKE '%siliconflow.cn%';
