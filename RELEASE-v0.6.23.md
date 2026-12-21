# PPTS 0.6.23

升级 go-pptx 到 v2.6.0，并把「处理失败」拆成可读、可定位的原因码；导入格式扩展到 `.pptm` / `.ppsx` / `.potx`，解析/规范化预算与上传上限统一联动。

## 背景

真实 PPTX 语料审计发现三类问题：

1. 用户上传锁文件、截断包、加密文件或旧版 `.ppt` 时，入口统一报 `not a valid zip file`，ppts 再压成 `project: unsupported document format`，界面只显示「处理失败」；
2. ppts 的 `ReadSlideSize` 硬编码 ZIP 路径 `ppt/presentation.xml`，不走 go-pptx 的关系发现与编码容错；
3. 导入入口与后端只接受 `.pptx`，且解析前规范化固定使用 100 MiB 常量，与可配置的 `PPTS_MAX_UPLOAD_BYTES` 脱节。

## 变化内容

### 1. go-pptx v2.6.0 真实钉住

- `go.mod`：`github.com/F31/go-pptx/v2 v2.6.0`，`GoPPTXVersion = "v2.6.0"`。
- 无 `go.work` 的构建（`GOWORK=off`）与 WSL 拉取均验证通过，不再依赖本地 `../go-pptx`。

### 2. 解析错误分类与原因码

- 新增 `project.ParseError{Code, Message, Err}` 与 `ErrorCodeOf`；`GoPPTXReader.InspectNamed(ctx, r, size, name)` 先用 `pptx.Sniff` 分类容器，再做 OPC 解析。
- 原因码：`not_zip`、`incomplete`、`lock_file`、`encrypted`、`legacy_ppt`、`unsupported_format`、`xml_malformed`、`encoding`、`dup_entry`、`malformed_package`、`too_large`、`too_many_pages`。
- `pipeline.TryMarshalJobError` 识别错误链上的 `ErrorCode()` 并写入 `JobError.Code`；任务列表与详情继续展示 `({code}) 失败原因`。
- 超限错误带实际值与上限：`too_large` 给出文件大小与字节上限，`too_many_pages` 给出页数与 `PPTS_MAX_PARSE_PAGES` 上限。
- 原有哨兵错误判断保留：`errors.Is(err, project.ErrUnsupportedFormat)`、`ErrMalformedPackage`、`ErrTooLarge`。

### 3. 页尺寸读取复用 go-pptx

- `ReadSlideSize` 改走 `pptx.OpenReader` + `Presentation.SlideSize()`：通过关系发现主 Part，并受益于 UTF-16/GBK 转码容错；删除手写 `ppt/presentation.xml` 解析。
- `Inspect` 直接复用 `p.SlideSize()`，不再二次打开 ZIP。

### 4. Validate 兼容诊断

- 解析成功后将 go-pptx `Validate` 的 Warning 级诊断（`OPC_DUPLICATE_ENTRY`、`OPC_REL_TARGET_EMPTY`、`OPC_REL_INCOMPLETE`、`OPC_REL_TARGET_NONCANONICAL`、`OPC_ORPHAN_RELS`、`OPC_PART_CASE_MISMATCH`、`OPC_XML_ENCODING_TRANSCODED` 等）以 `OPC <CODE> <PART>: <MESSAGE>` 写入 `Document.Diagnostics`，上限 64 条，不影响导入。

### 5. 导入边界

- 后端 `CreateUpload` 校验扩展名：`.pptx` / `.pptm` / `.ppsx` / `.potx`；不支持格式返回 `InvalidArgument`（`ErrUploadUnsupportedFormat`）。
- 源对象 Content-Type 按扩展名区分（pptm 为 macroEnabled、ppsx 为 slideshow、potx 为 template）。
- 前端 `ImportDialog` 的 `accept`、扩展名/MIME 校验与提示文案同步扩展；选择 `.pptm` 时提示「只读取页面与文字内容，不会执行宏」。
- `ParseSnapshot` 新增 `filename` 字段（旧快照缺省为空），用于识别 `~$` 锁文件。

### 6. 预算联动

- `ParseHandler.Handle` 的 `NormalizePackage`、旁白 PPTX 写回与 300DPI 重渲统一使用 `UploadLimit()`（`PPTS_MAX_UPLOAD_BYTES`，默认 100 MiB）；页数上限仍由 `PPTS_MAX_PARSE_PAGES`（默认 100）控制。

## 验证

- Go（WSL，`GOWORK=off`）：`go test ./internal/app ./internal/project ./internal/pipeline ./internal/api ./internal/config` 全部通过。
- 真实语料回归：WPS 另存语料 133 个文件全部解析成功（1587 页，0 失败），`3FS技术调研报告.pptx` 16 页、12192000×6858000 EMU。
- 前端：`npm run build`（含 contrast、contract 检查、`tsc -b`、`vite build`）与 `node i18n-check.mjs` 通过。
- 说明：Windows 宿主机 ffmpeg 缺少 libx264，MP4 导出相关用例在宿主机失败属本机编码器缺失，WSL 下同一套用例全部通过。

## 升级

- 替换 `ppts-api` / `ppts-worker` 二进制并重启服务，无需数据库迁移。
- 新增配置项无（沿用已有 `PPTS_MAX_UPLOAD_BYTES`、`PPTS_MAX_PARSE_PAGES`）。
- 历史失败任务可直接点「重试」重新入队，失败原因会以原因码与可读文案展示。
