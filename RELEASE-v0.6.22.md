# PPTS 0.6.22

修复 v0.6.21 中反斜杠 ZIP 规范化重写包无法被 LibreOffice 渲染的问题。

## 问题原因

- v0.6.21 用 `zip.Writer.CreateHeader` 重写条目时，Go 会为所有非目录条目强制写入 data descriptor（通用标志位 0x8）。Go 的 ZIP 读取器（go-pptx）与 Python 可以正常读取，但 LibreOffice 的 ZIP 读取器拒绝加载该包（`Error: source file could not be loaded`）。
- 结果：解析任务能读出 16 页并成功，但 `pages` 渲染步骤失败、没有页面图（缩略图/播放帧/导出素材缺失）。

## 修复内容

- `internal/project/zipnormalize.go` 重写条目改用 `zip.Writer.CreateRaw`：按原条目的压缩方法（Store / Deflate）压缩，预填 CRC32、压缩大小与解压大小，并清除标志位 0x8；保留其余标志位（如 UTF-8 位 0x800）与修改时间。
- 回归测试 `TestGoPPTXReaderAcceptsBackslashDirectoryEntries` 补断言：重写后的每个条目不得带 data descriptor 标志位。

## 验证

- 云主机上以 `ppts` 用户复现：v0.6.21 的规范化包执行 `soffice --headless --convert-to pdf` 报 `source file could not be loaded`；改用 `CreateRaw` 后同一文件转换成功，`pdfinfo` 显示 16 页、960×540 pts，`pdftoppm -png -r 192` 产出 16 张页图。
- Go：`go build ./...`、`internal/project` 等测试通过。

## 升级

- 替换 `ppts-api` / `ppts-worker` 二进制并重启服务即可，无需数据库迁移。
- 升级后对 v0.6.21 期间导入失败或页面渲染失败的项目重新导入/重试解析任务一次即可。
