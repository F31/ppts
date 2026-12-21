# 变更说明

## v0.6.25

升级到 go-pptx v2.6.2（ADR-100）：演示文稿层容忍项、ZIP64 夹具与语料统计门禁；ppts 解析预算显式配置化。

### 新增与变化

- **依赖升级**：`go.mod` 固定 `github.com/F31/go-pptx/v2 v2.6.2`，`GoPPTXVersion = "v2.6.2"`。
- **解析预算显式传入**：`GoPPTXReader` 通过 `pptx.WithBudget` 显式传入条目预算，不再依赖库默认值；新增配置项 `PPTS_PARSE_MAX_ENTRIES`（默认 `20000`，含目录条目，非正数退回 20000），由 worker 的 `parseLimits()` 透传。条目数超限归类为 `too_large`（`ErrTooLarge` 哨兵），提示指向 `PPTS_PARSE_MAX_ENTRIES`。
- **演示文稿层容忍（继承自 go-pptx v2.6.2）**：`p:sldId@id` 越界按不透明标识接受（`PRES_SLDID_RANGE` Warning）；`p:sldSz` 缺失按 OOXML 缺省 4:3 处理（`PRES_SLDSZ_MISSING` Warning），页尺寸读取随之为 9144000×6858000。
- **诊断投影**：`Document.Diagnostics` 直接使用 go-pptx 诊断码（此前加了重复的 `OPC ` 前缀），新增 `PRES_*` 码可与 `OPC_*` 并列识别。
- **测试**：新增 `internal/project/budget_test.go`（显式预算超限原因码/哨兵/提示、默认条目预算联动）。

## v0.6.24

升级到 go-pptx v2.6.1（ADR-099）：Strict OOXML 只读导入、GBK 条目名回退、ZIP 加密条目原因码。

### 新增与变化

- **依赖升级**：`go.mod` 固定 `github.com/F31/go-pptx/v2 v2.6.1`，`GoPPTXVersion = "v2.6.1"`。
- **Strict OOXML 只读导入**：PowerPoint「严格开放 XML 演示文稿」可由 go-pptx 只读打开与解析（命名空间/关系类型归一为 Transitional）；`Validate` 的 `OPC_STRICT_OOXML` Warning 进入 `Document.Diagnostics`。pptx 写回（如导出路径）不适用于 Strict 源包。
- **非 UTF-8 ZIP 条目名**：go-pptx 侧按 GBK/GB18030 解码回退（带无损往返校验）；ppts 的 `NormalizePackage` 同步把 GBK 条目名解码为 UTF-8 并置 UTF-8 标志位后重写，确保 LibreOffice 渲染能按关系目标找到部件；无法解码的非法字节仍拒绝。
- **加密 ZIP 条目原因码**：ZIP 条目加密标志位（bit 0）由 go-pptx 显式报 `ErrUnsupportedFormat`，ppts 归类为 `encrypted` 原因码并提示「ZIP 密码保护」。
- **测试**：新增 `TestClassifyEncryptedZipEntry`、`TestNormalizePackageDecodesGBKEntryName`。

## v0.6.23

升级到 go-pptx v2.6.0，补齐 PPTX 入口错误分类、页尺寸读取与导入边界配置化。

### 新增与变化

- **依赖真实化**：`go.mod` 固定 `github.com/F31/go-pptx/v2 v2.6.0`（不再依赖 `go.work` 指向本地目录），`GoPPTXVersion` 同步为 `v2.6.0`；`go mod tidy` 清理旧版本残留。
- **导入失败原因分类**：`GoPPTXReader.InspectNamed` 先用 `pptx.Sniff` 判断容器类别，失败时返回带稳定原因码的 `project.ParseError`：
  - `not_zip`（不是有效 ZIP/演示文稿）、`incomplete`（截断或复制/下载中断）、`lock_file`（`~$` 临时锁文件）、`encrypted`（加密 OOXML）、`legacy_ppt`（旧版二进制 `.ppt`，按 OLE2 复合文档流名区分）；
  - `xml_malformed`、`encoding`（不支持的 XML 编码）、`dup_entry`（冲突/重名条目）、`malformed_package`、`unsupported_format`、`too_large`、`too_many_pages`。
  - 原因码经 `pipeline.TryMarshalJobError` 写入 `JobError.Code` 并在任务列表/详情透出；可读提示保留原始底层错误文本。`errors.Is` 对 `ErrUnsupportedFormat` / `ErrMalformedPackage` / `ErrTooLarge` 的哨兵判断保持不变。
  - 超限提示带实际值与上限（如「文档共 273 页，超过当前上限 100 页」「文件大小 X 超过当前上限 Y」）。
- **页尺寸读取复用 go-pptx**：`ReadSlideSize` / `Inspect` 改用 `Presentation.SlideSize()`（按关系发现主 Part，支持经转码的 UTF-16 XML），删除硬编码 `ppt/presentation.xml` 的 ZIP 解析；`FillSlideSizeFromPPTX` 保留。
- **兼容性诊断入文档**：`Inspect` 把 `Presentation.Validate` 的 Warning 级诊断（`OPC_*`，如重名条目、关系空 Target、孤儿关系流、大小写不匹配、编码转码）写入 `Document.Diagnostics`（最多 64 条），不影响导入。
- **导入格式面放宽**：后端 `SupportedUploadFilename` 与前端导入对话框改为接受 `.pptx` / `.pptm` / `.ppsx` / `.potx`（含对应 MIME）；`.pptm` 导入时界面提示「不执行宏」，后端仍只读解析（忽略 `vbaProject.bin`）；新增 `ErrUploadUnsupportedFormat` 映射为 `InvalidArgument`。
- **上传/解析预算联动**：解析前包规范化、旁白写回与 300DPI 重渲的字节预算统一使用 `UploadLimit()`（`PPTS_MAX_UPLOAD_BYTES`，默认 100 MiB），避免调大上传上限后被旧的 100 MiB 常量误拒；页数上限仍由 `PPTS_MAX_PARSE_PAGES`（默认 100）控制。
- **测试**：新增 `parse_errors_test.go`、`job_error_test.go`、`ingest_classify_test.go`、`upload_format_test.go`；页尺寸测试与 `animation_geometry_test.go` 夹具改为结构完整的 OPC 包；i18n 中英文新增 `import.macroNote` 并更新导入提示文案。

## v0.6.22

修复 v0.6.21 中规范化重写包导致页面渲染失败的问题：go-pptx 可以解析，LibreOffice 却拒绝加载（`source file could not be loaded`）。

### 新增与变化

- `NormalizePackage` 重写 ZIP 条目改用 `zip.Writer.CreateRaw`：自行按原条目方法压缩（Store / Deflate），预填 CRC32、压缩与解压大小，并清除通用标志位 0x8（data descriptor）。`CreateHeader` 会强制给所有非目录条目写 data descriptor，而 LibreOffice 的 ZIP 读取器不接受这类包——此前表现为解析 16 页成功、页面渲染步骤失败。
- 回归测试补断言：重写后的条目不得带 data descriptor 标志位。

## v0.6.21

修复导入部分真实世界 PPTX 时提示处理失败的问题：文件本身完整可打开，但 ZIP 目录条目名使用了反斜杠，被严格的 OPC 校验整包拒绝。

### 新增与变化

- 新增 `project.NormalizePackage`（及 `normalizePackageReader`）：仅在检测到条目名含反斜杠时重写 ZIP 包，把 `\` 统一为 `/` 并丢弃不承载数据的目录条目；正常包零拷贝、零额外开销。
- 规范化只做分隔符替换，不折叠路径：绝对路径、空段、`.`/`..` 段、盘符段、规范化后重名或累计解压超限一律拒绝（新增 `ErrMalformedPackage`，超限沿用 `ErrTooLarge`），不静默覆盖或丢弃可疑条目。
- 解析与渲染共用同一份规范化包：`GoPPTXReader.Inspect`、`ParseHandler.Handle`、带音频 PPTX 导出写回（`renderAudioPPTX`）与动画 300DPI 重渲（`rerenderHiResPages`）均先规范化再交给 go-pptx / 渲染器。
- 补充 `internal/project/zipnormalize_test.go` 与 `internal/app/ingest_zipnormalize_test.go` 回归测试（含原文件复现、内容保留、不安全条目拒绝与超限保护）。

## v0.6.20

修复录音后自动识别失败时提示过于笼统、无法定位 ASR 网关配置问题的情况，并对线上 ASR 网关密钥做同步修复。

### 新增与变化

- ASR 适配器新增类型化 `UpstreamStatusError`（保留上游 HTTP 状态码与响应体）与 `IsAuthError`（401/403 判定），不再依赖错误文本匹配。
- 参考文本转写接口 `/api/voice-clones/transcribe` 按错误原因返回明确错误码：
  - `asr_auth_failed`（502）：ASR 网关鉴权失败（API Key 无效/过期）；
  - `asr_not_configured`（503）：没有可用独立 ASR 网关（未配置、缺密钥或缺少自定义映射）；
  - `asr_failed`（502）：其它上游或识别失败。
- 声音克隆向导按错误码展示可操作提示，并在鉴权失败/未配置时额外提供「去模型服务」直达入口；新增中英文文案 `voiceclone.asrAuthFailed` / `voiceclone.asrNotConfigured`。
- 补充 ASR 错误分类、API 错误码映射与前端门禁断言。

### 运维说明

- 本次无需数据库迁移。线上平台 `env` 的 ASR 网关密钥此前沿用了旧环境变量中的已失效 SiliconFlow Key，导致转写上游返回 401 `Token is invalid.`；已同步为当前 TTS 网关可用的密钥并同步更新 `/etc/ppts/config.env` 中的 `PPTS_TTS_API_KEY`。

## v0.6.19

环境变量播种通用化、旧协议文档清理，以及 custom_http 分块并发与可观测性增强。

### 新增与变化

- `PPTS_TTS_PROVIDER` 现支持 `custom_http`（保留 `siliconflow` 兼容别名），env 播种与 worker 回退共用 `gateway.TTSConfigFromEnv`：
  - `siliconflow` 或 BaseURL 指向 SiliconFlow 域名时保留旧默认值（模型、音色、克隆映射），升级行为不变；
  - 通用 `custom_http` 需显式设置 `PPTS_TTS_BASE_URL` 与 `PPTS_TTS_MODEL`，不再默认指向 SiliconFlow；只有显式设置 `PPTS_TTS_CLONE_PATH`（或为 SiliconFlow 端点）才声明远端克隆能力，避免界面误称支持克隆；
  - 新增 `PPTS_TTS_CLONE_PATH` 配置项，并重新生成 `packaging/config.env.example` / `packaging/config.md`。
- ASR env 播种统一写 `custom_http`；仅历史 `siliconflow` TTS 部署沿用 TTS 地址与密钥，通用 custom_http TTS 不再假设上游提供转写接口，需显式 `PPTS_ASR_*`。
- `SeedFromEnv` 各类别独立播种并合并错误：TTS 配置错误不再阻止 LLM / ASR 落库。
- custom_http TTS 本机回环分块合成改为受限并发（2 路），结果保序拼接；首个错误取消在途请求并原样返回。
- 新增可观测指标：`ppts_tts_custom_http_chunks_total`（分块数分桶）、`ppts_custom_http_upstream_total` / `ppts_custom_http_upstream_duration_ms_total`（op=tts/clone/asr × HTTP 状态码或 transport）、`ppts_voice_clone_total`（ok_remote / ok_local / upload_failed / unsupported）。
- 清理旧协议文档与文案：README / README.zh-CN 环境变量与协议表、配置说明、界面网关名占位符（如 my-tts-gateway）及克隆相关注释；`NormalizeProviderForKind` 明确标注为历史协议别名兼容层。
- 补充 env 播种、worker custom_http 回退、并发分块保序与新增指标的回归测试。

## v0.6.18

协议收敛与声音克隆通用化：TTS / ASR 全部统一到 `custom_http` 协议，补齐远端克隆上传与分块，删除旧 SiliconFlow 适配器与全部旧兜底路径。

### 新增与变化

- `customhttp.Config` 扩展远端克隆上传配置：`clonePath` / `cloneMethod`（POST/PUT/PATCH）/ `cloneRequestTemplate` / `cloneFileField` / `cloneResponsePath`，新增 `RenderFields`（有序表单字段）与 `WithCloneDefaults`；模板与路径校验同步收紧。
- TTS `custom_http` 适配器支持远端音色克隆（`CloneVoice` 按模板渲染 multipart 表单并上传参考音频、按响应路径提取音色 ID）与本机回环地址自动分块（100 字/块，WAV 拼接）；默认请求模板包含 `speed` 占位符，试听语速透传上游。
- 协议目录收敛为 4 项：TTS `cosyvoice` / `custom_http`、ASR `custom_http`、LLM `openai_compatible`；`EffectiveProtocol` 不再按域名判定，删除 `ProviderSiliconFlow` / `IsSiliconFlowBaseURL` / `EffectiveProvider` / `NormalizeProvider` / `SupportsVoiceClone` 等旧兼容层；新增 `ValidateProtocolInput` 校验管理面输入。
- 能力判定改为 `CapabilitiesForConfig` / `CloneModeForConfig`：TTS `custom_http` 配置 `clonePath` 才声明 `voice_clone.remote`，API 按实际 options 下发能力与克隆模式。
- 删除旧 TTS SiliconFlow 适配器（`siliconflow.go` 及测试，WAV 工具抽到 `wav.go`）与 ASR 旧 OpenAI 兼容分支；ASR 统一走 `custom_http` 模板。
- 删除参考文本转写的 TTS → LLM 借用凭据兜底与历史网关归一；ASR 候选只解析独立 `kind=asr` 网关，空密钥仅允许显式配置 `options` 的网关。
- 迁移 `0062_unify_custom_http_gateways.sql` / SQLite `0028_unify_custom_http_gateways.sql`：旧 `siliconflow` / `openai_compatible` 的 TTS、ASR 行改为 `custom_http` 并写入默认请求映射（TTS siliconflow 行带远端克隆配置并补默认音色）；回填 `voice_clones` 空绑定并归一协议快照。
- 模型服务页移除旧协议选项，TTS `custom_http` 表单新增「远端音色克隆（可选）」配置区（上传路径、方法、音色 ID 字段路径、文件字段名、克隆表单模板）；更新中英文文案（1827 键对等）。
- 克隆/试听未支持提示改为通用描述（CosyVoice 或配置了克隆上传路径的 `custom_http` 网关）。

## v0.6.17

通用化再进一步：新增 `custom_http` 自定义 HTTP 协议适配器，零代码接入任意 TTS / ASR HTTP 接口。

### 新增与变化

- 新增共享适配库 `internal/integrations/customhttp`：JSON 请求体模板占位符（整段占位符保留数字/布尔类型）、响应提取（`binary` / `json_base64` / `json_url` / `json_text`，字段路径支持数组下标）、鉴权头/前缀、附加请求头、方法/路径/超时配置、模板与配置校验。
- 新增 TTS `CustomHTTPProvider`（规范化 PCM16 WAV 并估算对齐）与 ASR 自定义协议路径（multipart 文件上传 / JSON Base64，自定义响应字段提取，允许免鉴权）。
- 协议目录新增 TTS / ASR `custom_http` 项并下发默认请求映射；新增 `PrepareProtocolOptions` 统一校验（非 custom_http 携带 options 返回 400、占位符/响应类型/字段路径校验）；网关 API 支持 `options`，部分更新保留既有映射。
- 探活支持自定义请求模板与提取规则；克隆参考文本转写优先使用独立 `kind=asr` 的自定义网关，旧兜底路径跳过自定义 TTS 网关；试听与克隆允许 custom_http 免密钥。
- 迁移 `0061_custom_http_gateway_options.sql` / SQLite `0027_custom_http_gateway_options.sql`：`model_gateways.options`（jsonb / TEXT，默认 `{}`）。
- 模型服务页新增「自定义 HTTP（请求模板）」/「自定义 HTTP 转写」协议与高级请求映射表单（方法、路径、请求格式、响应提取方式与字段路径、超时、文件字段、请求模板、鉴权头/前缀）；新增中英文文案、表单样式与门禁断言。

## v0.6.16

模型网关组件化与通用化改造：独立 ASR 语音识别网关、协议目录下发、克隆音色绑定网关。

### 新增与变化

- 新增协议注册表与统一能力判定（`internal/gateway/protocol.go`）及组件入口（`internal/gateway/component.go`）：TTS / LLM / ASR 协议、能力、默认模板集中声明，API 与 Worker 通过组件获取强类型客户端。
- 新增独立 ASR 网关 `kind=asr`：迁移 `0060` / SQLite `0026` 扩展 `model_gateways.kind`；新增 `PPTS_ASR_PROVIDER` / `PPTS_ASR_BASE_URL` / `PPTS_ASR_API_KEY` / `PPTS_ASR_MODEL`；未配置时沿用硅基流动 TTS 凭据自动播种；ASR 静音 WAV 探活；参考文本转写优先使用独立 ASR 网关并尊重其模型，保留旧回退逻辑。
- 新增 `GET /api/model-gateways/catalog`；网关响应附加 `protocol` 与 `capabilities`；列表支持 `kind=asr`，非法 kind 返回 400。
- 「设置 → 模型服务」改为目录驱动：支持 TTS / ASR / LLM 类型、协议下拉、协议提示与默认值联动、能力标签（声音克隆 / 语音识别）。
- 克隆音色绑定创建网关与协议（`voice_clones.gateway_name` / `protocol`）：创建时可指定 `gateway`，试听回到绑定网关并校验协议，缺失返回 `clone_gateway_unavailable`；能力接口返回可选 `gateways[]`，克隆向导新增网关选择并展示绑定网关。
- 保留登记表补登 `sample` 资产类型（声音克隆样本）。

## v0.6.15

我的音色卡片试听按钮状态修复：播放期间显示「播放中」图标，播放结束后恢复初始状态。

### 修复

- 拆分生成样音中与正在播放状态；播放期间按钮显示暂停/播放状态图标与「播放中」文案并高亮，播放结束、播放出错或再次点击时恢复为播放图标与「试听」。
- 切换试听会停止当前播放并忽略过期请求；组件卸载时停止播放并释放 Blob URL。
- 新增中英文文案 `voiceclone.playing` / `voiceclone.stopPreview` 与按钮状态样式，扩展 `voice-clone-audio-check.mjs` 门禁。

## v0.6.14

声音克隆上传样本格式修复：浏览器录音转标准 WAV 后再提交。

### 修复

- 创建克隆音色时，`MediaRecorder` 录出的 webm/ogg（以及上传的 m4a）在提交前通过 Web Audio 解码、混单声道、重采样到 16 kHz，并编码为 PCM16 WAV（`sample.wav`）；wav / mp3 原样上传。此前直接上传 webm 会被 SiliconFlow 自定义音色接口拒绝并返回 400「Only wav/mp3/pcm/opus are supported.」。
- 转换失败时给出明确提示，引导重新录制或上传 wav / mp3，不再把原始 webm 提交到上游。
- 新增 `voice-clone-audio-check.mjs` 前端门禁并接入构建流程。

## v0.6.13

声音克隆参考文本自动识别稳定性修复：候选网关并发探测，避免失败等待 16 秒。

### 修复

- 语音识别候选由顺序重试改为并发探测：主候选（TTS 网关，12 秒）与兜底候选（LLM 网关，5 秒）同时发起，任一成功立即返回并取消其余请求；全部失败时优先返回主候选错误。此前两候选各超时 8 秒，失败需等待约 16 秒才回退手动填写。
- 语音识别 HTTP 客户端使用独立 Transport（禁用空闲长连接复用、显式建连/TLS 握手超时），避免复用陈旧连接导致请求卡到超时。
- 服务端记录每个失败候选的编号、网关地址与错误，便于排查上游问题（不记录密钥）。
- 仍保留手动填写回退与 `asr_failed` 错误码；无接口与数据迁移变更。

## v0.6.12

模型服务 TTS 网关支持声音克隆配置与硅基流动远端自定义音色。

### 新增与变化

- 「设置 → 模型服务」TTS 新增 Provider 下拉：硅基流动（支持声音克隆）、本地 CosyVoice（零样本参考音频）、OpenAI 兼容（仅预置音色）；新建 TTS 默认硅基流动 `https://api.siliconflow.cn` / `FunAudioLLM/CosyVoice2-0.5B`，切到 CosyVoice 自动填入本地地址与 `Fun-CosyVoice3-0.5B`，并显示协议说明。列表卡片增加「支持声音克隆 / 仅预置音色」标签，探活结果附带克隆能力。
- 使用硅基流动网关创建克隆音色时，调用 `/v1/uploads/audio/voice` 注册远端自定义音色，保存返回的 `speech:...` uri；试听与合成直接作为 `voice` 传入。本地 CosyVoice 保持零样本参考音频模式。
- 当前网关不支持克隆时，克隆页面与向导显示提示与「去模型服务」入口；创建返回 `clone_unsupported`，上传失败返回 `clone_upload_failed`，不再静默回退预置音色。

### API 与数据

- 新增迁移 `0059_voice_clone_remote.sql` / sqlite `0025_voice_clone_remote.sql`：`voice_clones` 增加 `remote_voice_id`；`model_gateways` 中指向硅基流动地址的 TTS 行 provider 归一为 `siliconflow`。
- `GET /api/voice-clones` 新增 `capability: {supported, provider, mode}`；`VoiceClone` 新增可选 `remoteVoiceId`。

## v0.6.11

声音克隆向导参考文本交互修正：不再预置示例句、识别等待更短、失败提示更明确。

### 修复

- 参考文本框初始为空，不再预置「你好，这是我录制的一段声音样本…」示例句；开始新录音、更换或上传新样本、样本校验失败时立即清空，框内文字只来自本次样本的自动识别或用户手动输入。
- 语音识别单候选超时由 45 秒缩短为 8 秒、整体 20 秒（前端请求超时同步改为 20 秒），上游不可用时尽快回到手动填写。
- 识别失败（`asr_failed`）只显示「自动识别失败，请手动填写录音对应的文字」，不再附带技术错误码。

## v0.6.10

声音克隆向导「参考文本」输入框样式与弹窗统一。

### 修复

- 克隆向导中的参考文本 `textarea` 之前沿用浏览器默认样式（白底、系统边框），在深色弹窗里突兀。现套用设计令牌：`--bg-input` 深色底、`--border-strong` 边框、8px 圆角、统一内边距与行高，占位文字用弱化色，聚焦时强调色描边并带柔和外发光。
- 支持垂直方向拖拽调整高度，最小高度 78px。

### 回滚

使用 v0.6.9 二进制替换即可；无数据模型变更。

## v0.6.9

声音克隆向导合并步骤并自动生成参考文本：录音或上传样本后自动语音识别填好参考文本，向导从 3 步精简为 2 步（样本 → 命名授权）。

### 行为变化

- 克隆向导第一步内嵌参考文本框：样本就绪后自动调用语音识别填入识别结果，可对照录音修改；显示识别中 / 已自动填写 / 失败可重试状态，失败时仍可手动填写。
- 向导由 3 步合并为 2 步：原「参考文本」步并入「声音样本」步，第二步为「命名授权」。参考文本仍保持 5–200 字校验。
- 上传样本同样自动识别。识别请求带序号保护，连续重录时旧结果不会覆盖新样本。
- **不新增本地模型与配置项**：后端通过现有 OpenAI 兼容网关凭据（优先 TTS 网关，如 SiliconFlow；LLM 网关兜底）调用托管 `/v1/audio/transcriptions`（默认 `FunAudioLLM/SenseVoiceSmall`），本地 CosyVoice 网关不参与；网关不可用时前端回退手动填写。

### API

- 新增 `POST /api/voice-clones/transcribe`（multipart `sample`）：仅转写、不落对象存储，返回 `{text}`；空文件 400，超 10 MB 413，上游失败 502。

### 回滚

使用 v0.6.8 二进制替换即可；无数据模型变更。

## v0.6.8

声音克隆向导的录音体验完善：波形随真实声音起伏，停止录音后可直接回放样本。

### 行为变化

- 录音时通过 Web Audio `AnalyserNode` 实时分析麦克风频谱，驱动 24 根波形柱随音量高低起伏（帧间平滑 + 静音噪声门），不再使用固定装饰动画；停止后波形停在最后一次的高度。
- 录制完成或上传音频后显示「试听样本」音频播放器，可直接播放刚录的声音；Blob URL 在重新录制、替换样本或关闭向导时释放。
- 上传样本同样支持试听。
- 新增 `voiceclone.playbackLabel` 中英文文案。

### 回滚

使用 v0.6.7 二进制替换即可；无数据模型变更。

## v0.6.7

修复声音克隆向导录制完成后始终显示「样本已就绪：0 秒」，导致无法进入下一步。

### 修复

- 录音时长改用 ref 实时累计：录音停止回调闭包读取旧的 `sampleSec` 状态（恒为 0）导致时长丢失；计时结束时同步更新显示，到达 30 秒上限自动停止。
- 录制不足 3 秒时明确提示「录音时间太短（至少 3 秒），请重新录制」并丢弃该样本，不再留下看似可用但校验无法通过的 0 秒样本。
- 新增 `voiceclone.sampleTooShort` 中英文文案。

### 回滚

使用 v0.6.6 二进制替换即可；无数据模型变更。

## v0.6.6

修复声音克隆向导无法访问麦克风：安全响应头 `Permissions-Policy` 原先写死 `microphone=()`，浏览器按策略直接拒绝同源页面调用 `getUserMedia`。

### 修复

- `Permissions-Policy` 改为 `microphone=(self)`，仅允许同源页面使用麦克风；`geolocation`、`camera`、`payment` 仍保持禁用。
- 录音失败提示细分原因：未检测到麦克风设备、被其他应用占用、权限被拒分别给出对应指引，不再一律提示「权限被拒」。
- 录制文件按浏览器实际返回的编码选择扩展名（webm / ogg / m4a），不再固定写 `.webm`。
- 新增 `voiceclone.micNotFound` / `voiceclone.micBusy` 中英文文案，并补充安全头回归测试。

### 回滚

使用 v0.6.5 二进制替换即可；无数据模型变更。

## v0.6.5

新增「我的音色」：用户可以录制或上传一段自己的声音，创建克隆音色，并在配音面板中直接选用它生成讲解语音。设置侧栏新增管理入口，克隆向导与音色管理页可按租户隔离管理自己的声音资产。

### 行为变化

- 设置子菜单新增「我的音色」（`/settings/voice-clones`）：配额条、音色卡片、试听、重命名、删除，以及 4 步克隆向导（录制/上传样本 → 参考文本 → 命名与授权确认 → 创建）。
- 克隆音色作为账号私有资产保存（`voice_clones` 表，PostgreSQL RLS + SQLite 双迁移），创建/删除入审计日志；样本音频存入对象存储，删除音色后已有配音仍可播放，但无法再用该音色重新生成。
- 配音面板音色下拉新增「我的音色」分组与「管理我的音色 →」入口，克隆音色可直接选中用于配音。
- 合成链路：克隆音色在生成配音时由 resolver 读取样本注入 TTS 请求；CosyVoice 零样本克隆复用用户上传样本替换部署级全局参考音频。仅支持零样本克隆的通道可产出克隆语音，不支持的通道会明确报错而不是静默用其他声音。
- 中英文文案、路由清单与门禁同步更新。

### 运维

- 数据库迁移：`migrations/0058_voice_clones.sql`（PostgreSQL）、`migrations/sqlite/0024_voice_clones.sql`（SQLite）；升级脚本 `ppts migrate` 或进程启动时自动应用。
- 声音克隆依赖本地 CosyVoice zero-shot runtime（`PPTS_COSYVOICE_*`）；在线预置音色通道不具备克隆能力。未部署 CosyVoice 时管理页与面板入口仍可操作，但创建克隆音色或使用克隆音色合成会明确报错。
- 发布构建 `GOWORK=off`。

## v0.6.4

发行包拆成核心包与完整包两种形态；核心包体积从 69 MB 降到约 13 MB。不改产品代码，已有成品与前版二进制行为一致。

### 行为变化

- `scripts/package.sh` 默认一次产出两个包：`ppts-<版本>-linux-amd64.tar.gz`（完整包，自带静态 ffmpeg/ffprobe）与 `ppts-<版本>-linux-amd64-core.tar.gz`（核心包，仅 ppts + 安装脚本）。可用 `PACKAGE_VARIANT=core|full|both` 选择，`SKIP_GO=1` 支持跨平台打包。
- 核心包的 `install.sh` 从系统 PATH 探测 ffmpeg/ffprobe，缺失时给出明确安装指引（含 Debian/Ubuntu 与 RHEL/Fedora 命令），并校验 `subtitles` 滤镜（libass）——缺滤镜直接报错，不静默产出无字幕视频。完整包安装行为不变。
- 两包的 ppts 二进制相同，运行时通过 PATH 或 `PPTS_FFMPEG` 定位 ffmpeg，行为一致。

### 运维

- 常规在线部署用核心包（~13 MB），离线或版本锁定场景用完整包（~69 MB）。
- 核心包需先在目标机装带 libass 的 ffmpeg：`apt-get install -y ffmpeg` 或 `dnf install -y ffmpeg`。
- 发布构建 `GOWORK=off`；两包各带 `.sha256`。

### 回滚

直接用 v0.6.3 的完整包二进制替换即可；本次未改产品代码与数据模型，无需迁移。

## v0.6.3

讲稿编辑栏改为「讲稿 / 配音 / 动效」三个 Tab；项目列表卡片支持悬停展开、移开折叠。只改前端交互与开发联调配置，播放器、导出格式和数据模型不变，已有成品不受影响。

### 行为变化

- 编辑器右侧讲稿栏新增三个 Tab，顺序为讲稿 → 配音 → 动效；原顶部「配音」「动效」按钮移除，配音与动效面板以内联形态落在对应 Tab 内，不再用模态抽屉遮挡主舞台。主区预览和缩略图导航不随 Tab 切换变化，动效预览后不再自动跳回讲稿。
- Tab 选中态由浅阴影改为强调色实心填充 + 高对比文字，与页面其他 segmented 控件一致。
- 卡片视图中项目为可折叠分组，文档为组内独立行：占位缩略图位、可编辑名、当前版本徽章、页数 / 版本 / 标签、配音状态文字徽章，以及查看 / 导出或下载 / 删除。配音状态用文字而非纯色点表达（WCAG 1.4.1）。
- 悬停卡片临时展开文档列表，移出收起；点击项目名固定展开，移出不收，再次点击收起。点击会清除临时悬停态，避免「已展开却点不动」。
- 项目级「导入 / 归档」位于文档列表之前，展开时按钮位置稳定，不会被新增内容顶走。

### 运维

- Vite 开发代理补全 REST 顶级路径，新增 `PPTS_DEV_API_TARGET`（默认 `http://localhost:8080`）。
- 清理无引用 i18n 文案，中英键集合保持对等。
- `.gitignore` 排除本地渲染器安装包与 UI 验证截图目录。
- 发布构建 `GOWORK=off`。备份 `/opt/ppts/bin/ppts.backup-before-v0.6.3`。

### 回滚

还原 `ppts.backup-before-v0.6.3` 后重启 `ppts-api`、`ppts-worker`。无数据迁移，旧二进制不认识新的 Tab 与展开状态，回滚后按钮入口与折叠方式恢复原状。

## v0.6.2

页级片种不被一键冲掉；免 Chrome 纱/框贴近预览；HTML 跟 MP4 同一套 look 钟；导出可选导演加强。已有成品需重新导出才会换像素和 HTML 钟。

### 行为变化

- 逐页编辑器切换注视/显现并保存后，规格记下 `formSource=page`。一键成片与「应用到全部页面」在 overwrite=false 时跳过这些页，原因码 `film_form_override`。
- 一键套用写入 `formSource=batch`。只改强度/预设、片种没变的保存仍是 batch，可被一键覆盖。
- 免 Chrome 注视仍帧的纱孔 8px 羽化、圈选圆角（`min(12px, 短边×0.08)`），与 Remotion/HTML 遮罩 blur 和 `calloutLayout` 对齐。片段键 `paint=feather`。
- HTML 成品包写入 `looks`（start/end/mid/fade）。播放器按 midMs 求值层/纱/圈选，换框 overlay 跟 MP4 look 链同一套钟。旧包没有 looks 时仍走 240ms 淡入。
- 导演加强是导出可选项（一键成片 / 导出对话框）。未勾选时行为不变：阶段 1 已 Valid 不问模型，封面等拍表不够的页导出仍会补救。勾选后对 Valid 拍表再问一次，提示里带上 PHASE1；失败或不合格仍用阶段 1。预览不跑。快照字段 `directBeats`，未勾选时旧成品键不变。
- 导出墙钟拆开：日志 `export wall clock` 带 total/other 与各阶段毫秒；指标 `ppts_export_duration_ms_total{format}`、`ppts_export_stage_duration_ms_total{stage}`。页图、配音、渲染片段最多 4 路并发拉取，不改画面。

### 运维

- 发布构建 `GOWORK=off`。备份 `/opt/ppts/bin/ppts.backup-before-v0.6.2` 与 `ppts-renderer.backup-before-v0.6.2`。控制台硬刷新。

### 回滚

还原 `ppts.backup-before-v0.6.2` 与 `ppts-renderer.backup-before-v0.6.2` 后重启 `ppts-api` `ppts-worker` `ppts-renderer`。已保存的 `formSource=page` 规格在旧二进制上会被忽略，一键套用会重新覆盖这些页。

## v0.6.1

一键成片把「注视 / 显现」做成片种选择。口味（商务稳重等）仍是第二项。已保存规格不改；重新套用才切换片种。

### 行为变化

- 片种 `gaze` 写纯注视，`reveal` 写 `gaze+entrance` 并追加入场模板。旧 `withEntrance` 勾选仍可用；显式片种优先。
- 逐页编辑器同一套片种单选。`ppts apply-animation --form gaze|reveal`。

## v0.6.0

成片跟旁白第一次点到走，教学注视页不再进 Chrome 拍仍帧。已有成品需重新导出。

### 行为变化

- 同一张卡上标题和正文多个拍点时，注视和入场从**第一次被点到**开始；短于 1.6 秒的窗丢掉。入场层跟最早罩住它的注视框走，不再等句末正文拍点。
- 页眉大标题、角标、副标题带保持原清晰度，卡片标题仍随纱压暗。
- 一进页就框第一条；换框用 overlay 淡入（转场头 + 本段尾拼接，页长不截断）。页切硬切。
- 注视页（含「要点依次出现」）用底板 + 层图在 look 中点画纱和黄框，不启动 Chrome。切近、生长、tilt、overlay 仍走 Chrome。
- HTML 掉帧/低电量不再拆入场层（挖空底板不会变成空卡）。
- 片段键 `still=plate2`。发布后不必设新环境变量。

## v0.5.0

注视引导（B + 薄 C）成为新一键片的默认运动。已保存的入场规格再导出仍走入场；换风格或「应用到全部页面」才切到注视。

### 行为变化

- 字幕显示偏移 `displayOffsetMs` 固化进成品库与分享包，编辑器/成品预览/分享播放器共用同一显示时钟；cue 选择与字级高亮不再各走一套时间轴。`Chars` 越界时回落到比例重映射并埋点，网页高亮缺失 `Chars` 时按行均分，与 ASS/SRT 烧录口径一致。
- 目录等多分区页按页面编号和旁白数字引用建立 section 锚点，`第 2 板块`、`第 4 区域` 等不再因为措辞差异被合并成同一个拍点。
- 表格/图表在表头开始朗读时先做整表/整图总览，再按数据行/成员逐项聚焦；表格、数据行、图表和柱状图不再生成词级底部下划线，普通正文仍保留指针。
- 注视目标改为按组对齐：目录等多项目共用一个面板时，不再把不同条目扩成同一矩形后只保留最后一项；`第N部分/步/条` 会作为不可跨合并的 clause 边界；拍点与形状改单调 DP 对齐并补齐倒序空位；导出导演不能把带序数的段落指到别的条目。已有成品需重新导出才会换成新结果。
- SRT/VTT 改为逐行 cue（12–34 字，复用时间轴字符时间戳），分享包的 inline cues 同步；长段落不再用一条字幕覆盖整页。已有成品的字幕文件需重新配音或导出后才会换成新布局。
- 新默认是整页静图 + 旁白时钟上的 spotlight / 圈选 / 压暗，不再为每个要点发射 fadeIn。教学页走 look 链（每条注视一帧 + ffmpeg hold），不按页时长进 Chrome。
- 「要点依次出现」是显式开关：打开后才挖洞、编入场层；包围盒不可靠时本页回退纯注视，并留下 `entrance_skipped`。一键成片与「应用到全部页面」把该勾选发给 apply-all，由 catalog `EntranceClips` 写入 `gaze+entrance`，不必再改主机 JSON。`ppts apply-animation --source-revision 0` 与缺省查询参数一样落到项目 `current_revision`，不再写 src=0 行。
- 一键成片默认第四步导出 MP4：任务入队后出现在任务中心，完成后进入成品库。只套动效、不导出时取消该勾选。没有配音时间轴时会先拦住，不会假装已经成片。
- 页眉大标题不再进入注视：宽条靠上的 `title` 从拍表和 look 候选里剔除，六宫格卡片标题保留。同一张卡上的标题/正文去重时保留更晚的正文起点，小框落在大框里的 look 丢掉，对焦时卡片内容已经入场完毕。
- `callout=auto` 对正方形走圆角矩形，不再内接成圆。只有预设显式 `circle` 才画圆。
- look 仍帧之间的叠化从 240ms 收到 120ms，避免两个圈选叠在一起时切焦闪一下。纱/圈选仍按 240ms 烧进仍帧。带入场层的 look 仍帧采 hold 的 3/4 处，且不早于该条及更早入场层播完、页间 fade 结束 +40ms。入场页取消到达拆帧和空底板前缀窗；fadeIn/slideIn/pop 起点对齐到该元素第一条 Focus。页切改为硬切（页头 ffmpeg xfade 会先切新页再把上一页冲回来）。look 之间同样硬切（同一套 loop 静图 xfade 会先切新框再闪回旧框）；不再拆到达帧。页眉大标题从原页图再贴在纱之上，始终保持原始清晰，卡片标题仍随纱压暗。角标抢走 `title` kind 时仍按几何识别（靠上、不太高、宽过 20%；副标题带 Y < 20%）。一进页就框第一条；look 旅行 overlay 淡入，不用 xfade。片段键 `sample=ready;page=cut;arrive=0;look=over;title=band`。
- 科技预设 `lookCrop` 只写在带 `Focus.rect` 的页上。没有焦点框的页再带这个标记时，渲染器会 `invalid_plan`，worker 把整份成片降成静帧。
- 科技预设 catalog 仍带 `lookCrop`，compile 词表否决：六宫格 / 列表 / 混合 / 图/表一律整页 + 纱 + 圈选。裁切铺满会把文字放大出画、邻卡消失。切近留给以后「大图」开关。片段键 `punch=off`。
- 词级下划线：旁白走到哪几个字，黄条跟到形状原文的那一截。整页保持 1:1，不切近。卡片纱和圈选还在。稀疏页同一张卡最多再采 2 帧；六宫格这类 ≥6 个互异注视的密页不再为词级指针加仍帧，第一条 Focus 也不再拆到达帧，避免 2G 渲染器 OOM。片段键 `pointer=1`。
- 切开的柱状图（`ChartBars`）在 `gaze+entrance` 下按旁白逐柱生长：柱体从基线长到终态，该页离开 look 链走 Chrome。整图 grow 仍跳过。不改片段键。
- 倾斜 opt-in：IR 允许 `rotate`（度），catalog 新增 `tilt`（默认 0→8°，强度缩放，±20° 封顶）。有 tilt/rotate 的页离开 look 链走 Chrome。默认预设不写 tilt，不猜天平形状。不改片段键。
- 带 `TableCells` 的表格在 `gaze+entrance` 下按旁白逐行淡入：表头留在底板，数据行等高切开 fadeIn。整表 fadeIn 仍跳过。有其它注视时行不当圈选；整页因此不足 2 条注视时，数据行成为圈选，整页留在 look 链。柱子仍不当圈选。同一元素在不同时刻可以再亮。不改片段键。
- 阶段 2 拍表导演：阶段 1 字面匹配不够时，导出路径用现有 LLM 通道要一份约束 BeatSheet JSON（只含时间、shapeId、shot）。失败、超时、输出代码/URL/未知 id 都退回阶段 1 均分。预览仍只跑阶段 1，不把模型塞进打开编辑器的路径。不落库、不送页图。不改片段键。
- 版式词表：条目列表纱加深到最多 0.60；其它版式默认纱。圈选到达 1.12→1 只动黄框，不动页图；导出 look 链不再拆到达帧。
- look 旅行 overlay 淡入，一进页就框第一条。同一张卡上未进拍表的标题/正文跟 Focus.rect 对齐入场。注视页（含 gaze+entrance）用底板+层图在 look 中点画纱/黄框，不进 Chrome。look overlay 头尾拼接以免截断时长。同卡多个拍点保留第一次被点到的时刻。片段键 `still=plate2`。HTML 低电量/掉帧不再拆入场层。
- 台上短标签只出现在预览与 HTML 分享页；导出 MP4 不烧台上 caption（ASS/VTT 仍是全文）。
- 已保存的 fadeIn 规格像素不变。发布后不必设新环境变量。
- 注视圈选扩到最小卡片底（空容器）。同一张卡上的标题/正文按矩形去重为一条 look，条数减少时按阅读序重铺时间。无卡片底的页仍用元素盒 + 8px。
- 注视圈选按源页 `sldSz` 换算。Office 默认 16:9（10"×5.625"）不再按 7.5 英寸页高缩放，圈选贴在画出来的卡片上。旧 extracted.json 没有页尺寸时导出/预览只读源 PPTX 的 `presentation.xml`，不重跑解析。
- 教学注视的 look 时钟跟旁白走：按句读或 VAD 停顿切拍，字面命中的形状才成孔。页脚页码按命名规则剔除。有效拍不足或结构化总起句盖住整页时回退均分（仍不圈页脚）。已保存的入场规格不跑拍表。
- 第一 look 晚于页起点时，前缀仍帧取该窗中点，不再采页边界上上一页的末帧。
- 解析页图 DPI 按 `sldSz` 对齐到成片长边 ≥1920（Office 默认 10" 16:9 为 192 DPI）。已有页图需重新解析才会变清晰。
- 「要点依次出现」（`gaze+entrance`）在教学注视页上仍走 look 链：挖洞后按 look 中点仍帧，240ms xfade 承担显现，不把整页丢进 Chrome。包围盒不可靠仍回退纯注视。已保存的纯 `entrance` 规格仍整页合成。
- 教学注视页每页一次 ffmpeg 图（PNG xfade + concat + ultrafast / CRF 18），不再对每条 look 先 medium 再整页 medium。几何与 240ms easeOutCubic 不变。片段键 `looks=once`。
- 成品库的 mp4 成品可以建在线分享链接：打开即为播放器，`/s/{token}/media` 支持 Range 拖动；创建与每次播放写审计（`artifact_share.create` / `artifact_share.play`），卡片显示留存期内的播放次数，分享面板按链接分别显示。链接沿用 128 位随机 token、有效期、口令与撤销，媒体流每次回查链接，不签发脱离撤销状态的预签名 URL。其它格式仍拒绝分享。
- 分组名在租户内唯一：升级时先把同名分组合并到最早一条（项目随迁），再加唯一索引。并发建同名分组会返回「已存在」，不再产生两条同名分组。

### 质量门禁

- V13（HTML vs MP4）注视 look 链页（含带 Focus.rect 的 `gaze+entrance`）取样每条 Focus 稳态中点，避开 240ms 交叉和页间 fade 窗口，不取 0ms。探针摘掉 `.ppts-caption`。
- V13b 注视页对照末 look（带纱），不对源页 PNG 做全帧 0.98。
- V13c 孔内矩形 vs 源页局部 SSIM ≥ 0.97。
- 观测：`ppts_animation_render_duration_ms_total{path=gaze_looks|chrome|still}`；教学导出 chrome 占 gaze+chrome 持续 > 20% 告警。
- 30 页教学 deck、一键成片、1080p30 的墙钟目标 18 min 以金丝雀为准，本版本不把该 SLO 写成硬门禁。

### 运维

- 生产升级走 `scripts/upgrade-production.sh <new-ppts>`：备份二进制、用本机 postgres peer 迁移、重启、healthz 失败自动回滚。
- 生产 HTTPS 改用 Let's Encrypt 证书（lego TLS-ALPN-01，`/etc/lego/certificates/`），`ppts-tls-renew.timer` 每日检查并自动续期。HTTP 80 仍被云侧 webblock 拦截，不影响 HTTPS。

### 回滚

还原 catalog 默认即可回到入场生成。已保存的注视规格再导出仍是注视。

## v1.0.0

首个稳定版本。从更早的构建升级时，先跑 `ppts migrate`，再核对下面四条。

### 行为变化

- 上传与解析共用 100 MiB（`PPTS_MAX_UPLOAD_BYTES=104857600`，页数 `PPTS_MAX_PARSE_PAGES=100`）。此前 API 放到 512 MiB，解析阶段才失败。网页一直是 100 MiB，只改环境变量不会放宽浏览器检查。
- 布尔环境变量认 `1/true/yes/on` 与 `0/false/no/off`。已经写成 `PPTS_AUTH_DEV_HEADERS=1` 的环境，升级后会接受未签名身份头。生产保持不设置或 `false`。
- 终态任务默认保留 30 天（`PPTS_JOB_RETENTION_TTL=720h`）。到期删除会放开 `UNIQUE(tenant_id, idempotency_key, kind)`，同一个键可以再执行一次。本版本的契约是：幂等期等于保留期。同键要永久拒绝，就不能靠删任务行实现，本版本不另建永久幂等表。写成 `0` 或负数不会关闭保留，会退回 30 天。
- 导入报告与解析结果里的解析器版本是 `go-pptx-v2.0.3`。它跟随 `go.mod` 里 `github.com/F31/go-pptx/v2` 的 require，不是环境变量。

### 配置

全表在 `packaging/config.md`，由 `go generate ./internal/config/` 从登记表生成。`packaging/config.env.example` 是 PostgreSQL 单机安装模板（密钥 `CHANGE_ME`，TTS 为 `fake`）。什么都不设时进程走 SQLite，开发头关闭，没配指标 token 则拒绝抓取，没配配音供应商且没有模型网关时 worker 拒绝启动。

`server`、`worker`、`migrate` 遇到未登记的 `PPTS_*` 会打 WARN，日志只有键名。

### 已知限制

- 分组重名靠应用层预检查。库里还没有唯一索引，并发创建仍可能出现同名分组。
- 没装 ffmpeg 时，超长 WAV 混音轨会超过校验的 64 MiB 单条上限。装了 ffmpeg 后成片走 AAC。
- 发布构建必须 `GOWORK=off`。开发机的 `go.work` 挂着 `../go-pptx` 与 `./textnorm`，和发行包解析到的模块版本不是同一条路径。

### 打包

```bash
git tag v1.0.0
scripts/package.sh
```

未打标签时 `scripts/package.sh` 用提交哈希当版本号，只适合试包。
