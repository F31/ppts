# PPTS 0.6.24

升级 go-pptx 到 v2.6.1（ADR-099）：Strict OOXML 只读导入、GBK/GB18030 ZIP 条目名回退与 ZIP 加密条目原因码。前端与数据库无改动。

## 变化内容

### 1. go-pptx v2.6.1

- `go.mod`：`github.com/F31/go-pptx/v2 v2.6.1`，`GoPPTXVersion = "v2.6.1"`。

### 2. Strict OOXML 只读导入

- PowerPoint「严格开放 XML 演示文稿」（ISO/IEC 29500 Strict）经 go-pptx 命名空间/关系类型归一到 Transitional 后可打开、读取页/形状/文本与页尺寸。
- `Validate` 的 `OPC_STRICT_OOXML`（Warning）随其余兼容性诊断写入 `Document.Diagnostics`（最多 64 条）。
- Strict 包在 go-pptx 层为只读：任何写回路径返回 `ErrUnsupportedEdit`，ppts 不对 Strict 源包做原地改写。

### 3. 非 UTF-8 ZIP 条目名

- go-pptx 解析侧对非法 UTF-8 条目名做 GBK/GB18030 解码回退（往返校验；碰撞/路径安全校验不变）。
- ppts `NormalizePackage` 触发条件增加「条目名不是合法 UTF-8」：解码为 UTF-8 并置 UTF-8 标志位后重写包（保持 `CreateRaw`、无 data descriptor），使 LibreOffice 渲染能按关系中的 UTF-8 目标名定位部件；无法解码的字节仍返回 `ErrMalformedPackage`。

### 4. ZIP 加密条目

- 条目 flags bit 0 置位的 ZIP 包在 go-pptx 打开阶段即返回 `ErrUnsupportedFormat`（消息含 `encrypted`）；ppts 归类为 `encrypted` 原因码，提示「文件已加密（ZIP 密码保护）」。

## 验证

- WSL（`GOWORK=off`）：`go test ./internal/project ./internal/app ./internal/pipeline ./internal/api ./internal/config` 通过。
- `go build ./internal/project/... ./...`、`gofmt` 通过。
