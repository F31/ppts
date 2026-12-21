# PPTS 0.6.25

升级 go-pptx 到 v2.6.2（ADR-100）：演示文稿层容忍项（`sldId` 范围、`sldSz` 缺省）、ZIP64 夹具与语料统计门禁；ppts 解析预算显式配置化。前端与数据库无改动。

## 变化内容

### 1. go-pptx v2.6.2

- `go.mod`：`github.com/F31/go-pptx/v2 v2.6.2`，`GoPPTXVersion = "v2.6.2"`。
- 读取侧把 `p:sldId@id` 作为不透明 `uint32` 接受（越界产出 `PRES_SLDID_RANGE` Warning；新分配 id 仍在 `[256,2147483647]`）。
- `p:sldSz` 缺失按 OOXML 缺省 4:3（9144000×6858000）处理并产出 `PRES_SLDSZ_MISSING` Warning；ppts 画布比例随规范缺省。审计语料 552 个文件均显式带 `p:sldSz`，无影响面。
- ZIP64 合成测试与 `testdata/compat/zip64.pptx` 夹具；新增 `cmd/corpusstats` 与 `scripts/run_corpus_stats.sh`（nightly 语料统计与基线门禁）。

### 2. ppts 解析预算配置化

- `project.Limits` 新增 `MaxEntries`；`GoPPTXReader.InspectNamed` 用 `pptx.DefaultBudget()` 取基线后写入 `MaxEntries`，通过 `pptx.OpenReader(..., pptx.WithBudget(budget))` 显式传给 go-pptx，不依赖库默认值。
- 新增配置项 `PPTS_PARSE_MAX_ENTRIES`（int，默认 `20000`，安装模板同步）：包内 ZIP 条目数上限（含目录条目）。`cmd/ppts/worker.go` 的 `parseLimits()` 读取并透传。
- 条目数超限：`classifyOpenError` 归类为 `too_large`，`ErrTooLarge` 哨兵保留，提示指向 `PPTS_PARSE_MAX_ENTRIES`。
- `Document.Diagnostics` 不再添加重复的 `OPC ` 前缀，直接输出 go-pptx 诊断码（含新增 `PRES_*`）。

## 配置项

- 新增：`PPTS_PARSE_MAX_ENTRIES`（默认 `20000`）。`packaging/config.md`、`packaging/config.env.example` 已由 `go generate ./internal/config/` 同步。

## 验证

- WSL（`GOWORK=off`）：`go build ./...`、`go vet`、`go test ./internal/project ./internal/app ./internal/pipeline ./internal/api ./internal/config` 通过。
- 新增测试：`TestInspectExplicitBudgetFromLimits`、`TestDefaultParseLimitsIncludeEntries`；版本一致性 `TestGoPPTXVersionMatchesGoMod` 通过。
