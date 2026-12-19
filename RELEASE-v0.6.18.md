# PPTS 0.6.18

协议收敛与声音克隆通用化：TTS / ASR 全部走 `custom_http` 协议，任意网关只要配置了克隆上传映射即可远端克隆；旧 SiliconFlow 适配器、旧协议兼容层与全部旧兜底路径已删除。

## 协议收敛

- 协议目录仅保留 4 项：TTS `cosyvoice`（内置零样本参考音频）、TTS `custom_http`、ASR `custom_http`、LLM `openai_compatible`。
- `EffectiveProtocol` 不再依据域名或历史 provider 名推断：TTS 仅 `cosyvoice` 保留原协议，其余统一 `custom_http`；ASR 统一 `custom_http`；LLM 统一 `openai_compatible`。
- 删除 `ProviderSiliconFlow`、`IsSiliconFlowBaseURL`、`EffectiveProvider`、`NormalizeProvider`、`SupportsVoiceClone`、`SupportsRemoteVoiceClone` 等旧兼容层；新增 `ValidateProtocolInput` 统一校验管理面提交的协议标识（兼容历史别名后归一落库）。
- 能力改由 `CapabilitiesForConfig` / `CloneModeForConfig` 按网关实际 `options` 判定：TTS `custom_http` 配置 `clonePath` 才声明 `voice_clone.remote`；API 列表/详情按实际配置下发 `protocol` 与 `capabilities`，前端不再硬编码 provider 分支。

## custom_http 增强（克隆 / 分块 / 模板）

- `customhttp.Config` 新增远端克隆上传配置：`clonePath`、`cloneMethod`（POST/PUT/PATCH，默认 POST）、`cloneRequestTemplate`（默认 `{"model":"{{model}}","customName":"{{name}}","text":"{{text}}"}`，占位符 `model / name / text / filename`）、`cloneFileField`（默认 `file`）、`cloneResponsePath`（为空时依次尝试 `uri / id / data.uri / data.id / voice / voice_id / data.voice_id`）。
- 新增 `RenderFields` 将模板渲染为有序表单字段（数字/布尔按字面量输出）；克隆上传按模板构造 multipart 表单并上传参考音频，错误保留可重试分类。
- TTS `custom_http` 默认请求模板补充 `speed` 占位符（`{{speed}}` 渲染为数字），试听/成片语速可透传上游；本机回环地址（http 127.0.0.1 / localhost / ::1）自动按 100 字分块合成并拼接 PCM16 WAV。
- `ResolveURL` 修正 BaseURL 以 `/v1` 结尾且路径以 `/v1/` 开头时重复拼接 `/v1/v1/...` 的问题。
- ASR 适配器删除旧 OpenAI 兼容直发分支，统一使用 `custom_http` 模板（未配置 options 时使用 `DefaultASR()`：multipart `/v1/audio/transcriptions`，取 `text` 字段）。

## 旧代码与兜底删除

- 删除 TTS 旧 SiliconFlow 适配器 `internal/integrations/tts/siliconflow.go` 及两个测试文件；WAV 工具函数抽取到 `internal/integrations/tts/wav.go`。
- 删除参考文本转写中「借用 TTS / LLM 网关凭据」的兜底路径：ASR 候选只解析独立 `kind=asr` 网关；空 API Key 仅允许显式配置了 `options` 的 custom_http 网关，裸配置仍报缺凭据。
- 试听/克隆/配音中不再出现旧协议名提示，统一为 CosyVoice 或配置了克隆上传路径的 `custom_http` 网关；默认音色辅助更名为 `tts.DefaultVoice`。

## 数据迁移

- 新增迁移 `migrations/0062_unify_custom_http_gateways.sql` 与 SQLite `migrations/sqlite/0028_unify_custom_http_gateways.sql`：
  - `kind IN ('tts','asr')` 且 `provider IN ('siliconflow','openai_compatible')` 且 `options` 为空/`{}` 的网关改为 `custom_http` 并写入默认请求映射；TTS `siliconflow` 行附带远端克隆字段（`/v1/uploads/audio/voice`），空音色补 `模型:alex`；LLM 与 CosyVoice 行保持不变。
  - `voice_clones` 空 `gateway_name` 按「本租户默认 TTS → 平台默认 TTS」回填网关名与协议；已有网关名但协议为空的行按网关补齐；历史协议快照 `siliconflow` / `openai_compatible` 归一为 `custom_http`。
- 新增 SQLite 数据迁移回归测试 `TestSQLiteUnifyCustomHTTPGatewaysMigration`，并在临时 PostgreSQL 16 上演练 `0062` 校验迁移结果。

## 前端

- 「设置 → 模型服务」协议下拉移除旧 TTS/ASR 协议项；TTS `custom_http` 表单新增「远端音色克隆（可选）」区块：克隆上传路径、请求方法、音色 ID 字段路径、文件字段名、克隆表单模板。
- `gatewayState.ts` 删除旧 provider 归一分支：`effectiveGatewayProtocol` 与后端一致；`gatewaySupportsVoiceClone` 优先使用后端下发的 `capabilities`；`hasUsableCredential` 允许 `custom_http` 免密钥。
- 更新中英文文案（1827 / 1827 对等）与 `gateway-share-check.mjs` 门禁断言。

## 验证

- Go：`go build ./...`、`go test ./internal/integrations/... ./internal/gateway/... ./internal/api ./internal/config ./internal/retention ./internal/db/... ./cmd/...` 全部通过；`internal/app` 声音克隆/旁白相关用例通过。
- 前端：`npm run build`（含 typecheck、全部门禁测试、vite 构建）、`npm run gateway:test`、`npm run i18n:check` 全部通过。
- 迁移：SQLite 回归测试通过；PostgreSQL 16 临时库演练 `0062` 后旧 TTS/ASR 行转为 `custom_http` 且带默认映射，`voice_clones` 绑定回填正确。

## 升级与部署

- 自动执行迁移 `0062` / `0028`；线上旧的 TTS/ASR 网关行会转为 `custom_http` 并保留地址、模型、音色与密钥，原有配音/试听/克隆行为不变。
- 升级后如需新的远端克隆网关，在「设置 → 模型服务」编辑 TTS 自定义 HTTP 网关，填写「远端音色克隆」配置即可，无需重新输入 API Key。

## 回滚

- 替换为 v0.6.17 二进制即可运行；迁移后的 `provider='custom_http'` 与默认 `options` 为 v0.6.17 已支持的协议格式，旧版本可正常读取（仅无法识别新增克隆字段，克隆功能退回旧逻辑）。若需彻底回退数据，可将 TTS/ASR 网关的 `provider` 改回原值并清空 `options`，但 `voice_clones` 回填的网关绑定可继续保留。
