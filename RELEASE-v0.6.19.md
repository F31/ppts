# PPTS 0.6.19

环境变量播种通用化 + 旧协议文档清理，以及 custom_http 分块并发与可观测性增强。

## 环境变量播种通用化

- `PPTS_TTS_PROVIDER` 支持 `custom_http`（`siliconflow` 仍为兼容别名）；`SeedFromEnv` 与 worker 环境变量回退共用 `gateway.TTSConfigFromEnv`，不再各写一套默认值。
- SiliconFlow 兼容行为保持不变：`siliconflow` 或 BaseURL 为 SiliconFlow 域名时，仍自动补默认模型 `FunAudioLLM/CosyVoice2-0.5B`、默认音色 `<模型>:alex` 与克隆上传映射 `/v1/uploads/audio/voice`。
- 通用 `custom_http` 不再默认套用 SiliconFlow 端点/模型/音色：必须显式设置 `PPTS_TTS_BASE_URL` 与 `PPTS_TTS_MODEL`；克隆上传路径由新增的 `PPTS_TTS_CLONE_PATH` 显式开启，未设置时不会在界面误称支持声音克隆。
- ASR 播种统一写 `custom_http`；仅历史 `siliconflow` TTS 部署沿用 TTS 地址与密钥，通用 custom_http TTS 需显式 `PPTS_ASR_*` 才会播种独立 ASR 网关。
- 多处类别独立播种：TTS 配置校验失败不再阻止 LLM / ASR 播种，错误合并返回。

## custom_http 增强与可观测性

- 本机回环地址分块合成改为受限并发（2 路）并按原顺序拼接；首个失败块取消其余在途请求并原样返回该错误，不把取消错误误报为根因。
- 新增指标：
  - `ppts_tts_custom_http_chunks_total`：分块数分桶（`chunks=1` / `2-3` / `4-8` / `9+`）；
  - `ppts_custom_http_upstream_total`、`ppts_custom_http_upstream_duration_ms_total`：按 `op=tts|clone|asr` 与 HTTP 状态码（或 `transport`）统计调用次数与耗时；
  - `ppts_voice_clone_total`：克隆创建结果（`ok_remote` / `ok_local` / `upload_failed` / `unsupported`）。

## 文档与文案清理

- README / README.zh-CN 更新环境变量与协议表：协议目录统一列为 TTS `custom_http`（兼容别名 `siliconflow`）/ `cosyvoice`、ASR `custom_http`、LLM `openai_compatible`，并说明 `PPTS_TTS_CLONE_PATH`。
- 配置登记表说明与重新生成的 `packaging/config.env.example` / `packaging/config.md` 同步更新。
- 界面网关名占位符改为通用示例（如 `my-tts-gateway`）；克隆与语音样本相关注释去掉写死的硅基流动措辞。
- `NormalizeProviderForKind` 注释明确标注为历史协议别名兼容层，新代码只提交标准协议标识。

## 验证

- Go：`go build ./...`、`go test ./internal/integrations/... ./internal/gateway/... ./internal/config ./internal/observability ./internal/api ./internal/retention ./internal/db/... ./cmd/...` 全部通过；新增 `seed_test.go`、worker `custom_http` 回退用例、并发分块保序用例与指标用例。
- 前端：`npm run build`（含类型检查、全部门禁测试与 vite 构建）通过。

## 兼容与升级

- 无需数据库迁移。升级只需替换二进制与重启 `ppts-api` / `ppts-worker`。
- 现有部署（含平台 `env` 网关）行为不变：迁移后的 `custom_http` 网关行已有显式 `options`，不依赖环境变量重新播种；如欲让旧的 env 部署改用其它模型服务，修改 `PPTS_TTS_BASE_URL` / `PPTS_TTS_MODEL` / `PPTS_TTS_CLONE_PATH` 并清空或替换平台网关行即可。
