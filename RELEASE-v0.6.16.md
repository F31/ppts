# PPTS 0.6.16

模型网关组件化与通用化改造：新增独立 ASR 语音识别网关、协议目录由后端统一下发、克隆音色绑定创建网关并支持在克隆向导中选择网关。

## 架构与组件化

- 新增 `internal/gateway/protocol.go` 协议注册表：以 `ProtocolDescriptor{id, kind, labelKey, hintKey, capabilities, defaults}` 统一声明 TTS / LLM / ASR 协议及其能力（`tts.synthesize`、`voice_clone.remote`、`voice_clone.reference`、`llm.generate`、`llm.vision`、`asr.transcribe`）。
  - 新增协议只需在注册表登记并实现对应强类型客户端，无需在 API、Worker 与前端散落 `provider == ...` 分支。
  - 统一能力判定：`CapabilitiesFor` / `HasCapability` / `CloneModeFor` / `EffectiveProtocol` / `NormalizeProviderForKind`；TTS / ASR 旧 `openai_compatible + 硅基流动域名` 行自动归一为 `siliconflow`。
  - 新增 ASR 静音 WAV 探活：按上游状态码区分凭据、额度、限流、模型与不可达错误。
- 新增 `internal/gateway/component.go` 组件入口：`Component` 统一提供 `SpeechFor` / `LLMFor` / `ASRFor` 客户端缓存与 `Speech` / `LLM` / `Transcribe` 解析；API 与 Worker 改用组件入口，不直接拼装协议客户端。
- 语音识别（ASR）独立为 `kind=asr` 网关：
  - 新增迁移 `0060_asr_gateway_and_clone_binding.sql` / SQLite `0026_asr_gateway_and_clone_binding.sql`：`model_gateways.kind` CHECK 扩展为 `tts / llm / asr`。
  - 新增配置项 `PPTS_ASR_PROVIDER`、`PPTS_ASR_BASE_URL`、`PPTS_ASR_API_KEY`、`PPTS_ASR_MODEL`；未单独配置时自动沿用硅基流动 TTS 的地址与密钥播种独立 ASR 网关，旧部署升级无需重录密钥。
  - 克隆参考文本转写（`asrCandidateConfigs`）优先使用独立 ASR 网关并尊重其配置模型，不再写死 `FunAudioLLM/SenseVoiceSmall`；未配置独立 ASR 网关时保留旧 TTS → LLM 回退逻辑。

## 管理面与前端

- 新增 `GET /api/model-gateways/catalog`：下发类别、协议目录、能力清单、界面文案键与默认地址/模型。
- 模型网关列表 / 创建 / 更新响应新增 `protocol` 与 `capabilities`；`GET /api/model-gateways` 支持 `kind=asr`，非法 kind 返回 400。
- 「设置 → 模型服务」改为目录驱动：
  - 类型下拉包含 TTS 语音合成 / ASR 语音识别 / LLM 文本视觉；协议下拉按目录渲染并显示协议提示，切换协议时联动预填默认地址与模型。
  - 列表按后端下发的协议与能力显示标签：TTS 显示声音克隆能力、ASR 显示支持语音识别、协议名称与探活结果；ASR 表单隐藏 TTS 音色与 LLM 视觉字段。
- 声音克隆绑定网关与协议：
  - `voice_clones` 新增 `gateway_name`、`protocol`（兼容历史空值行）。
  - 创建音色可指定 `gateway`，试听时优先回到绑定网关；绑定网关缺失或协议变化返回明确错误 `clone_gateway_unavailable`，不会串用其它网关的音色。
  - `GET /api/voice-clones` 的 `capability` 新增 `gateways[]`（默认网关优先，枚举租户与平台共享中启用且支持克隆的网关，同名遮挡去重）。
  - 克隆向导新增「克隆网关」选择并随创建请求提交；音色列表展示绑定网关；中英文文案同步更新。

## 修复

- 对象保留登记表补登声音克隆样本类型 `sample`（归属 `voice_clones.sample_key`，音色删除后按孤儿回收）。

## 验证

- Go：`go test ./internal/api ./internal/gateway ./internal/retention ./internal/config` 及声音克隆相关用例通过。
- 前端：`npm run gateway:test`、`npm run cloneaudio:test`、`npm run i18n:check`、`npm run typecheck`、`npm run build` 全部通过。

## 升级与部署

- 自动执行迁移 0060 / 0026；无需手工改库。
- 如需独立调整 ASR，可选设置 `PPTS_ASR_*`；不设置时升级后自动生成平台默认 ASR 网关。
- 更新二进制并重启 `ppts-api` / `ppts-worker` 即可。

## 回滚

使用 v0.6.15 二进制与对应前端资源替换。迁移仅新增列与放宽 `kind` 约束，旧版本可正常读取原有 TTS/LLM 行；ASR 行不会被旧版本使用。
