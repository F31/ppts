-- 模型网关新增独立语音识别（ASR）类别；声音克隆记录绑定创建时的网关与协议。
--
-- ASR 不再复用 TTS/LLM 网关凭据与写死的 SenseVoiceSmall 模型，而是作为自己的
-- model_gateways(kind='asr') 行管理（模型服务页单独配置、单独探活）。
ALTER TABLE model_gateways
    DROP CONSTRAINT IF EXISTS model_gateways_kind_check;

ALTER TABLE model_gateways
    ADD CONSTRAINT model_gateways_kind_check CHECK (kind IN ('tts','llm','asr'));

-- 克隆音色记录创建它 / 试听应使用的 TTS 网关名与协议快照：
--   gateway_name 为空表示历史数据（按 model / 默认 TTS 网关解析，保持兼容）；
--   protocol 用于校验绑定网关的协议是否仍与克隆方式匹配（远端注册 / 零样本参考）。
ALTER TABLE voice_clones
    ADD COLUMN IF NOT EXISTS gateway_name text NOT NULL DEFAULT '';
ALTER TABLE voice_clones
    ADD COLUMN IF NOT EXISTS protocol text NOT NULL DEFAULT '';
