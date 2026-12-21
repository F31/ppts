# PPTS 0.6.21

修复导入部分真实世界 PPTX 时提示「处理失败」的问题。

## 问题原因

- 该 PPTX 的文件条目都是正斜杠，但 ZIP 目录条目由生成工具写成了反斜杠形式（如 `ppt\slides/`、`ppt\slides\media/`、`ppt\_rels/`，共 13 个）。
- OPC 规范要求条目名使用 `/`；go-pptx 的严格校验遇到任一含反斜杠的条目就拒绝整个包（`opc: malformed package: backslash in entry name`），ppts 再把它映射为 `unsupported document format`，导入任务于是失败。
- 这些反斜杠条目都只是目录条目，不承载任何 Part 数据；PowerPoint / LibreOffice 可正常打开该文件，文件内部的 `[Content_Types].xml` 与关系引用也完整无缺。

## 修复内容

- 新增 `internal/project/zipnormalize.go`：
  - `NormalizePackage` / `normalizePackageReader` 仅在检测到含反斜杠的条目名时重写 ZIP：`\` 统一替换为 `/`，丢弃目录条目；正常包原样返回（零拷贝）。
  - 安全边界：绝对路径、空段、`.`/`..` 段、盘符段、规范化后重名返回 `ErrMalformedPackage`；重写时按实际解压字节计数，超限返回 `ErrTooLarge`；条目数上限 20000。
- 解析与渲染统一走规范化后的数据：
  - `GoPPTXReader.Inspect`（所有直接读取 PPTX 的调用方）；
  - `ParseHandler.Handle`（解析与页面渲染共用同一份规范化包）；
  - `renderAudioPPTX`（带音频 PPTX 导出时 go-pptx 写回源包）；
  - `rerenderHiResPages`（动画导出 300DPI 重渲源包）。
- 新增回归测试：`internal/project/zipnormalize_test.go`、`internal/app/ingest_zipnormalize_test.go`。

## 验证

- 真实文件 `3FS技术调研报告.pptx` 修复前 `Inspect` 返回 `project: unsupported document format`；修复后 `Inspect` 成功，解析出 16 页、16:9 尺寸（12192000×6858000 EMU），无诊断项。
- Go：`go build ./...`、`go vet`、`internal/project` / `internal/api` / `internal/pipeline` / `internal/upload` 测试通过；`internal/app` 中新增用例与音频 PPTX 导出用例通过，MP4 相关旧用例失败为本机 ffmpeg 缺 `libx264` 的已知环境问题。

## 升级

- 替换 `ppts-api` / `ppts-worker` 二进制并重启服务即可，无需数据库迁移、无需清理数据。
- 之前导入失败的该项目重新导入一次即可；已上传的源文件对象不必重新上传（重试解析任务同样生效）。
