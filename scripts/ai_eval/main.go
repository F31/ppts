// ai_eval 运行 G2-6 专业语料 AI 评测集：≥100 页语料逐页 polish，
// 用确定性实体校验器检查关键数字/单位/型号/日期是否忠于来源。
// 门禁：任一页出现实体漂移即失败（关键数字全部忠于来源）。
//
// 用法（仓库根执行）：
//
//	PPTS_LLM_PROVIDER=siliconflow PPTS_LLM_API_KEY=... go run ./scripts/ai_eval
//
// 未配置 LLM 供应商时跳过（exit 0），供无密钥环境/CI 占位。
// 报告写入 testdata/ai-eval/report.json。
//
// 加 -decks s113,s114 -limit 20 可只抽样小跑真实模型基线；-report 可改报告路径。
// 无模型密钥时可用 -coverage 只统计语料按页型覆盖（见 make eval-coverage）。
//
// 加 -dump-pairs <path> 时，顺带把每页 (原文, 成稿) 写成校验回放语料（真实模型输出，
// 不预设对错，作为"判定基线"）：
//
//	... go run ./scripts/ai_eval -dump-pairs internal/validation/replay/testdata/recorded.json
//
// 之后用 scripts/replay_eval 离线比对（不需要 LLM）。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/F31/ppts/internal/integrations/llm"
	"github.com/F31/ppts/internal/project"
	"github.com/F31/ppts/internal/validation"
	"github.com/F31/ppts/internal/validation/replay"
)

const corpusDir = "testdata/corpus/generated"
const reportDir = "testdata/ai-eval"

type pageResult struct {
	Deck      string   `json:"deck"`
	Index     int      `json:"index"`
	SlideID   string   `json:"slideId"`
	SlideType string   `json:"slideType"`
	Runes     int      `json:"runes,omitempty"`
	OK        bool     `json:"ok"`
	Missing   []string `json:"missing,omitempty"`
	Inserted  []string `json:"inserted,omitempty"`
	Error     string   `json:"error,omitempty"`
	DurationS float64  `json:"durationSeconds"`
}

type bucketStats struct {
	Pages      int     `json:"pages"`
	PagesOK    int     `json:"pagesOk"`
	PagesError int     `json:"pagesErrored"`
	PassRate   float64 `json:"passRate"`
	AvgSeconds float64 `json:"avgSeconds"`
	P95Seconds float64 `json:"p95Seconds"`
}

type report struct {
	GeneratedAt    string                 `json:"generatedAt"`
	Model          string                 `json:"model"`
	PagesEvaluated int                    `json:"pagesEvaluated"`
	PagesOK        int                    `json:"pagesOk"`
	PagesFailed    int                    `json:"pagesFailed"`
	PagesErrored   int                    `json:"pagesErrored"`
	PassRate       float64                `json:"passRate"`
	P95Seconds     float64                `json:"p95Seconds"`
	Buckets        map[string]bucketStats `json:"buckets"`
	Pages          []pageResult           `json:"pages"`
}

func main() {
	dumpPairs := flag.String("dump-pairs", "",
		"把每页 (原文, 成稿) 写成校验回放语料（记录模型输出的判定基线，不预设对错）")
	coverageOnly := flag.Bool("coverage", false, "只统计语料按页型覆盖（不调用模型，无需密钥）")
	limit := flag.Int("limit", 0, "最多评测页面数（0=全部），用于快速真实模型基线")
	deckFilter := flag.String("decks", "", "只评测指定语料名（逗号分隔，如 s113,s114）")
	reportPath := flag.String("report", filepath.Join(reportDir, "report.json"), "JSON 报告输出路径")
	flag.Parse()

	if *coverageOnly {
		runCoverage()
		return
	}

	polisher, err := llm.FromEnv()
	if err != nil {
		fatal(err)
	}
	if polisher == nil {
		fmt.Println("ai_eval: LLM provider not configured; skipped (set PPTS_LLM_PROVIDER=siliconflow + PPTS_LLM_API_KEY to run)")
		return
	}
	decks, err := filepath.Glob(filepath.Join(corpusDir, "*.pptx"))
	if err != nil {
		fatal(err)
	}
	sort.Strings(decks)
	filter := parseDeckFilter(*deckFilter)
	if len(filter) > 0 {
		kept := make([]string, 0, len(decks))
		for _, deck := range decks {
			name := strings.TrimSuffix(filepath.Base(deck), ".pptx")
			if filter[name] {
				kept = append(kept, deck)
			}
		}
		decks = kept
	}
	if len(decks) == 0 {
		fatal(errors.New("no corpus decks found; run go run ./scripts/gen_corpus first"))
	}
	reader := project.NewGoPPTXReader(project.Limits{})
	rep := report{GeneratedAt: time.Now().UTC().Format(time.RFC3339)}
	ctx := context.Background()
	// rec 收集 (原文, 成稿) 对，供校验规则做**行为基线**回放（见 -dump-pairs）。
	// 记的是真实模型输出的判定快照，不预设对错；对错判定由 replay 包的带 want 用例负责。
	var rec []replay.Case

	reachedLimit := false
	for _, deckPath := range decks {
		deck := strings.TrimSuffix(filepath.Base(deckPath), ".pptx")
		doc, err := inspect(ctx, reader, deckPath)
		if err != nil {
			fatal(fmt.Errorf("%s: %w", deck, err))
		}
		for _, pg := range doc.Pages {
			if *limit > 0 && rep.PagesEvaluated >= *limit {
				reachedLimit = true
				break
			}
			source := pageText(pg)
			if strings.TrimSpace(source) == "" {
				continue
			}
			res, out := evalPage(ctx, polisher, deck, pg, source)
			rep.Pages = append(rep.Pages, res)
			if *dumpPairs != "" && res.Error == "" && strings.TrimSpace(out) != "" {
				rec = append(rec, replay.Case{
					ID:         fmt.Sprintf("rec-%s-p%d", deck, pg.Index),
					Source:     source,
					Target:     out,
					Tag:        "recorded",
					Provenance: replay.ProvenanceRecorded,
					Note:       "真实模型输出（只比基线，不判对错）",
				})
			}
			switch {
			case res.Error != "":
				rep.PagesErrored++
			case res.OK:
				rep.PagesOK++
			default:
				rep.PagesFailed++
			}
			rep.PagesEvaluated++
		}
		if reachedLimit {
			break
		}
	}
	if rep.PagesEvaluated == 0 {
		fatal(errors.New("no pages evaluated"))
	}
	rep.Model = modelOf()
	rep.PassRate = float64(rep.PagesOK) / float64(rep.PagesEvaluated)
	rep.P95Seconds = p95(rep.Pages)
	rep.Buckets = summarizeBuckets(rep.Pages)

	if dir := filepath.Dir(*reportPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			fatal(err)
		}
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		fatal(err)
	}
	out := *reportPath
	if err := os.WriteFile(out, data, 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("pages=%d ok=%d failed=%d errored=%d passRate=%.2f p95=%.2fs\n",
		rep.PagesEvaluated, rep.PagesOK, rep.PagesFailed, rep.PagesErrored, rep.PassRate, rep.P95Seconds)
	for _, kind := range sortedBucketNames(rep.Buckets) {
		b := rep.Buckets[kind]
		fmt.Printf("  bucket=%-5s pages=%d ok=%d errored=%d passRate=%.2f avg=%.2fs p95=%.2fs\n",
			kind, b.Pages, b.PagesOK, b.PagesError, b.PassRate, b.AvgSeconds, b.P95Seconds)
	}
	fmt.Printf("report written to %s\n", out)
	if *dumpPairs != "" {
		if err := replay.WriteFile(*dumpPairs, rec); err != nil {
			fatal(err)
		}
		fmt.Printf("recorded %d pairs -> %s\n", len(rec), *dumpPairs)
		fmt.Println("下一步：review 后提交，并跑 `go run ./scripts/replay_eval -update-baseline` 锁定判定基线。")
	}
	// G2-6 门禁：关键数字全部忠于来源（任一页实体漂移即失败）。
	if rep.PagesFailed > 0 || rep.PagesErrored > 0 {
		os.Exit(1)
	}
}

// runCoverage 统计评测语料按页型覆盖。不调用模型，供无密钥环境/CI 检查语料是否覆盖
// 表格、图表、图片、备注与纯文本页——某类样本缺失时通过率再高也不能代表该类质量。
func runCoverage() {
	decks, err := filepath.Glob(filepath.Join(corpusDir, "*.pptx"))
	if err != nil {
		fatal(err)
	}
	sort.Strings(decks)
	if len(decks) == 0 {
		fatal(errors.New("no corpus decks found; run go run ./scripts/gen_corpus first"))
	}
	reader := project.NewGoPPTXReader(project.Limits{})
	ctx := context.Background()
	counts := map[string]int{}
	total := 0
	for _, deckPath := range decks {
		doc, err := inspect(ctx, reader, deckPath)
		if err != nil {
			fatal(fmt.Errorf("%s: %w", filepath.Base(deckPath), err))
		}
		for _, pg := range doc.Pages {
			counts[slideType(pg)]++
			total++
		}
	}
	fmt.Printf("corpus decks=%d pages=%d\n", len(decks), total)
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Printf("  bucket=%-5s pages=%d\n", name, counts[name])
	}
}

func inspect(ctx context.Context, reader *project.GoPPTXReader, path string) (*project.Document, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return reader.Inspect(ctx, f, st.Size())
}

// evalPage 返回逐页结果与模型**原始输出**（后者供 -dump-pairs 录制回放语料）。
func evalPage(ctx context.Context, polisher llm.TextRewriter, deck string, pg *project.Page, source string) (pageResult, string) {
	res := pageResult{Deck: deck, Index: pg.Index, SlideID: pg.SlideID, SlideType: slideType(pg)}
	started := time.Now()
	defer func() { res.DurationS = time.Since(started).Seconds() }()

	var result llm.RewriteResult
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		result, err = polisher.Rewrite(ctx, llm.RewriteRequest{
			LogicalOpID: "ai-eval:" + deck + ":" + pg.SlideID,
			Mode:        "polish",
			Language:    "zh-CN",
			SourceText:  source,
			// 评测指令必须与**生产校验器同源**（等价写法 + 量词族说明都取自 validation）。
			// 否则测到的是另一套规则：模型按指令写成"12 毫秒"却被按字面判违规，
			// 通过率失真，还会把问题归因给模型。
			Instructions: "把原文改写为更适合 PPT 演示讲解的自然口播稿；必须逐字保留所有数字、单位、日期、型号，不新增未经原文支持的数字。" +
				validation.FormatCountHint() + validation.FormatMeasureHint() + validation.FormatEquivalenceHint() + "只输出正文。",
		})
		if err == nil {
			break
		}
		var retryable *llm.RetryableError
		if !errors.As(err, &retryable) {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		res.Error = err.Error()
		return res, ""
	}
	check := validation.CheckPreserved(source, result.Text)
	res.OK = check.OK()
	res.Runes = len([]rune(strings.TrimSpace(result.Text)))
	res.Missing = validation.FormatEntities(check.Missing)
	res.Inserted = validation.FormatEntities(check.Inserted)
	return res, result.Text
}

// slideType 按页面包含的元素把语料页分桶（表格 > 图表 > 图片 > 备注 > 纯文本）。
// 评测报告必须能回答"表格页/图表页通过率是否掉队"，而不是只给一个总通过率。
func slideType(pg *project.Page) string {
	hasNotes := strings.TrimSpace(pg.NotesText) != ""
	hasImage := false
	for _, sh := range pg.Shapes {
		if sh == nil {
			continue
		}
		if len(sh.TableCells) > 0 || strings.Contains(strings.ToLower(sh.Kind), "table") {
			return "table"
		}
		if len(sh.ChartSeries) > 0 || strings.Contains(strings.ToLower(sh.Kind), "chart") {
			return "chart"
		}
		kind := strings.ToLower(sh.Kind)
		if strings.Contains(kind, "picture") || strings.Contains(kind, "image") || sh.Opaque {
			hasImage = true
		}
	}
	if hasImage {
		return "image"
	}
	if hasNotes {
		return "notes"
	}
	return "text"
}

func summarizeBuckets(pages []pageResult) map[string]bucketStats {
	grouped := map[string][]pageResult{}
	for _, p := range pages {
		kind := p.SlideType
		if kind == "" {
			kind = "text"
		}
		grouped[kind] = append(grouped[kind], p)
	}
	out := make(map[string]bucketStats, len(grouped))
	for kind, list := range grouped {
		b := bucketStats{Pages: len(list)}
		totalDur := 0.0
		for _, p := range list {
			if p.Error != "" {
				b.PagesError++
				continue
			}
			if p.OK {
				b.PagesOK++
			}
			totalDur += p.DurationS
		}
		okAndFailed := len(list) - b.PagesError
		if okAndFailed > 0 {
			b.PassRate = float64(b.PagesOK) / float64(okAndFailed)
			b.AvgSeconds = totalDur / float64(okAndFailed)
		}
		b.P95Seconds = p95(list)
		out[kind] = b
	}
	return out
}

func sortedBucketNames(buckets map[string]bucketStats) []string {
	names := make([]string, 0, len(buckets))
	for name := range buckets {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// pageText 拼接页面正文；为空时回退备注（与 ScriptDraftHandler 同口径）。
func pageText(pg *project.Page) string {
	var parts []string
	for _, sh := range pg.Shapes {
		if t := strings.TrimSpace(sh.Text); t != "" {
			parts = append(parts, t)
		}
	}
	text := strings.TrimSpace(strings.Join(parts, "\n"))
	if text == "" {
		text = strings.TrimSpace(pg.NotesText)
	}
	return text
}

func modelOf() string {
	if m := strings.TrimSpace(os.Getenv("PPTS_LLM_MODEL")); m != "" {
		return m
	}
	return "Qwen/Qwen2.5-7B-Instruct"
}

func p95(pages []pageResult) float64 {
	durations := make([]float64, 0, len(pages))
	for _, p := range pages {
		if p.Error == "" {
			durations = append(durations, p.DurationS)
		}
	}
	if len(durations) == 0 {
		return 0
	}
	sort.Float64s(durations)
	idx := int(float64(len(durations)-1) * 0.95)
	return durations[idx]
}

// parseDeckFilter 解析 -decks 逗号分隔过滤清单（去空、忽略大小写）。
func parseDeckFilter(raw string) map[string]bool {
	out := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name != "" {
			out[name] = true
		}
	}
	return out
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "ai_eval:", err)
	os.Exit(1)
}
