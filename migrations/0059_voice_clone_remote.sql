-- 声音克隆远端音色 ID：硅基流动自定义音色上传后返回 speech:... uri，
-- 合成时直接作为 voice 传入，无需每次拼接参考音频。
ALTER TABLE voice_clones
  ADD COLUMN IF NOT EXISTS remote_voice_id text NOT NULL DEFAULT '';

-- 旧配置兼容：硅基流动官方地址的 TTS 行原先存为 openai_compatible，
-- 归一为 siliconflow 以便运行时启用 /v1/uploads/audio/voice 克隆能力。
UPDATE model_gateways
   SET provider = 'siliconflow'
 WHERE kind = 'tts'
   AND provider IN ('', 'openai_compatible')
   AND lower(base_url) LIKE '%siliconflow.cn%';
