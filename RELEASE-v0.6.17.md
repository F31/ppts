# PPTS 0.6.17

通用化再进一步：新增 `custom_http` 自定义 HTTP 协议适配器，无需改代码、无需重新发版，在「设置 → 模型服务」填写请求模板与响应提取规则即可接入任意 TTS / ASR HTTP 接口。

## 自定义 HTTP 协议（custom_http）

- 新增共享适配库 `internal/integrations/customhttp`：
  - JSON 请求体模板（`{{model}}`、`{{text}}`、`{{voice}}`、`{{language}}`、`{{sampleRate}}`、`{{speed}}`；ASR 另支持 `{{filename}}`、`{{contentType}}`、`{{audioSize}}`、`{{audioBase64}}`）。字符串正确转义，整段值仅为占位符时保留数字/布尔类型；未知占位符在保存时即拒绝。
  - 响应提取：`binary`（响应体即 WAV）、`json_base64`（含 data URI 前缀）、`json_url`（支持相对路径）、`json_text`（点分字段路径，支持 `a.0.b` / `a[0].b`）。
  - 请求控制：相对路径或完整 http(s) URL、方法（POST / PUT / PATCH / GET）、JSON 或 multipart、附加请求头、鉴权头与前缀（默认 `Authorization: Bearer`，自定义头默认无前缀）、超时（1-300 秒）、响应/请求体大小上限。
- TTS 适配器 `tts.CustomHTTPProvider`：按模板合成并规范化 PCM16 WAV，估算对齐，支持二进制 / JSON Base64 / JSON 音频 URL 响应；声明能力为基础合成（不具备克隆能力时不会误报）。
- ASR 适配器：在 `asr.Config` 增加 `Options` 自定义协议路径，支持 multipart 文件上传与 JSON Base64 两种请求格式，遵循自定义响应字段提取与文本清洗；`custom_http` 网关允许空 API Key（免鉴权接口）。
- 网关组件接入：
  - 协议目录新增 TTS / ASR 的 `custom_http` 协议项并随目录下发默认请求映射（界面选择协议时自动预填）。
  - `PrepareProtocolOptions` 统一校验并规整：非 `custom_http` 协议携带 `options` 返回 400；按类别校验占位符、响应类型与字段路径。
  - 探活支持自定义 TTS / ASR 请求路径与提取规则；ASR 候选优先使用独立 `kind=asr` 的 `custom_http` 网关，且旧的 TTS → LLM 兜底路径不会把自定义 TTS 网关误当转写接口；试听 / 克隆允许 `custom_http` 免密钥。
  - 模型服务接口创建/更新接受 `options`，未提交时更新保留既有映射；目录、列表与响应继续下发 `protocol` / `capabilities` / `options`。

## 数据与兼容

- 新增迁移 `0061_custom_http_gateway_options.sql`（PostgreSQL）与 SQLite `0027_custom_http_gateway_options.sql`：`model_gateways` 增加 `options`（默认 `{}`，旧行无需回填）。
- 新增协议常量 `custom_http`、网关存储读写 `options` 列并随 `Resolve` / `ResolveNamed` 带出。

## 前端

- 「设置 → 模型服务」选择「自定义 HTTP（请求模板）」/「自定义 HTTP 转写」时展示高级请求映射：请求方法、请求路径、请求格式、响应提取方式、响应字段路径、超时、multipart 文件字段、请求体模板、鉴权请求头与鉴权前缀；提交时仅 `custom_http` 携带 `options`，编辑时自动合并目录默认值与已保存配置。
- `custom_http` 网关允许免 API Key 仍视为可用凭据；中英文新增对应协议与高级字段文案；补齐表单 textarea 样式与门禁断言。

## 验证

- Go：`go test ./internal/integrations/... ./internal/gateway/... ./internal/api ./internal/config ./internal/retention`、`ok internal/db` 与声音克隆相关 `internal/app` 用例全部通过；使用 `-tags pg` 编译检查通过。
- 前端：`npm run gateway:test`、`npm run cloneaudio:test`、`npm run i18n:check`、`npm run typecheck`、`npm run build` 全部通过。

## 升级与部署

- 自动执行迁移 0061 / 0027；旧网关心跳与数据不受影响。
- 更新二进制并重启 `ppts-api` / `ppts-worker` 即可；无需修改现有网关配置。
- 在「设置 → 模型服务」新建或编辑网关时选择「自定义 HTTP」即可接入非内置厂商接口。

## 回滚

替换为 v0.6.16 二进制即可；`options` 列为新增可空默认列，旧版本读写不受影响（旧版本会忽略该列）。
