package app

import (
	"context"
	"strings"
	"testing"

	"github.com/F31/ppts/internal/narration"
)

func tableFixturePage() parsedPage {
	sh := parsedShape{
		ID:   "shape-t1",
		Kind: "table",
		Text: "型号\t容量(GB)\t价格\nA100\t80\t10000\nH800\t128\t15000\nH900\t256\t12000",
		TableCells: [][]string{
			{"型号", "容量(GB)", "价格"},
			{"A100", "80", "10000"},
			{"H800", "128", "15000"},
			{"H900", "256", "12000"},
		},
		TableRows: 4,
		TableCols: 3,
	}
	return parsedPage{SlideID: "slide-1", Shapes: []parsedShape{sh}}
}

// TestTableNarrationCoversKeyFactsWithoutReadingEveryCell：
// 表格页只讲主指标结论（容量最大/最小），不逐格念出其余单元格，校验应一次通过；
// 编造表格里没有的数字仍触发定向修补。
func TestTableNarrationCoversKeyFactsWithoutReadingEveryCell(t *testing.T) {
	pg := tableFixturePage()
	in := pgInput(pg, "layout", "")
	if len(in.OmitFromValidation) == 0 {
		t.Fatalf("表格原文应记入 OmitFromValidation：%+v", in)
	}
	anchors := pgAnchors(pg, "layout")
	facts := buildPageFacts(pg, "layout", anchors)
	_, required, optional := augmentDraftSource(in.Text, facts, in.OmitFromValidation)
	if strings.Contains(required, "15000") || strings.Contains(required, "128") {
		t.Fatalf("表格明细数字不应进入必现基准：%q", required)
	}
	if !strings.Contains(optional, "15000") && !strings.Contains(optional, "表格内容") {
		t.Fatalf("表格明细应进入可选引用基准：%q", optional)
	}

	const clean = "容量最高的是 H900 的 256，最低的是 A100 的 80，覆盖不同档位需求。"
	f := &fakeRewriter{replies: []string{clean}}
	h := newDraftHandlerForTest(f)
	text, _, degraded, err := h.draftText(context.Background(), "tenant-1", "project-1", "slide-1", "zh-CN",
		narration.ModePolish, in, facts, ScriptDraftSnapshot{}, f)
	if err != nil {
		t.Fatalf("draftText: %v", err)
	}
	if degraded || text != clean || len(f.calls) != 1 {
		t.Fatalf("只讲重点应一次通过：degraded=%v calls=%d text=%q", degraded, len(f.calls), text)
	}

	// 编造 35% 触发一次修补；修补后保留关键事实即通过。
	f2 := &fakeRewriter{replies: []string{
		"容量最高的是 H900 的 256，最低的是 A100 的 80，整体提升 35%。",
		clean,
	}}
	h2 := newDraftHandlerForTest(f2)
	text2, _, degraded2, err := h2.draftText(context.Background(), "tenant-1", "project-1", "slide-1", "zh-CN",
		narration.ModePolish, in, facts, ScriptDraftSnapshot{}, f2)
	if err != nil {
		t.Fatalf("draftText: %v", err)
	}
	if degraded2 || text2 != clean || len(f2.calls) != 2 {
		t.Fatalf("编造数字应触发二轮修补：degraded=%v calls=%d text=%q", degraded2, len(f2.calls), text2)
	}
	if !strings.Contains(f2.calls[1].Instructions, "35") {
		t.Fatalf("修补指令应点名新增的 35：%q", f2.calls[1].Instructions)
	}
}

// TestVisualTextOptionalButConsistent：图片文字可省略、可准确引用，编造仍被拦。
func TestVisualTextOptionalButConsistent(t *testing.T) {
	facts := []draftFact{
		{ID: "fact-a", ElementKind: "image", Kind: "visual_scene", Value: "整页视觉场景：右侧是产品图", PromptOnly: true},
		{ID: "fact-b", ElementKind: "image", Kind: "visual_text", Value: "图片/页面视觉观察：128GB", Requirement: factRequirementMay},
	}
	in := draftInput{Kind: inputPage, Text: "产品外观"}

	cases := []struct {
		name      string
		reply     string
		wantCalls int
	}{
		{"省略图中数字", "整体外观简洁，适合放在方案首页。", 1},
		{"准确引用图中数字", "整体外观简洁，图中标注存储为 128GB。", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeRewriter{replies: []string{tc.reply}}
			h := newDraftHandlerForTest(f)
			text, _, degraded, err := h.draftText(context.Background(), "tenant-1", "project-1", "slide-1", "zh-CN",
				narration.ModePolish, in, facts, ScriptDraftSnapshot{}, f)
			if err != nil {
				t.Fatalf("draftText: %v", err)
			}
			if degraded || text != tc.reply || len(f.calls) != tc.wantCalls {
				t.Fatalf("结果异常：degraded=%v calls=%d text=%q", degraded, len(f.calls), text)
			}
		})
	}

	// 编造 256GB：首轮 inserted → 二轮删掉后通过。
	f := &fakeRewriter{replies: []string{"整体外观简洁，存储为 256GB。", "整体外观简洁，质感不错。"}}
	h := newDraftHandlerForTest(f)
	text, _, degraded, err := h.draftText(context.Background(), "tenant-1", "project-1", "slide-1", "zh-CN",
		narration.ModePolish, in, facts, ScriptDraftSnapshot{}, f)
	if err != nil {
		t.Fatalf("draftText: %v", err)
	}
	if degraded || len(f.calls) != 2 || !strings.Contains(text, "质感不错") {
		t.Fatalf("编造图片数字应进入修补：degraded=%v calls=%d text=%q", degraded, len(f.calls), text)
	}
}

// TestTableDerivedFactsPercentTotalRow：百分比列、合计行与单元格格式解析。
func TestTableDerivedFactsPercentTotalRow(t *testing.T) {
	sh := parsedShape{
		ID:   "shape-t2",
		Kind: "table",
		TableCells: [][]string{
			{"地区", "占比", "同比"},
			{"华东", "45%", "8%"},
			{"华南", "30%", "(5%)"},
			{"合计", "75%", "13%"},
		},
	}
	facts := factsFromStructuredShapes(parsedPage{SlideID: "slide-1", Shapes: []parsedShape{sh}}, "")
	byKind := map[string][]draftFact{}
	for _, f := range facts {
		byKind[f.Kind] = append(byKind[f.Kind], f)
	}
	// 占比列范围带 %（合计行被跳过：最大 45% 而不是 75%）。
	var shareStat *draftFact
	for i := range byKind["table_stat"] {
		if strings.Contains(byKind["table_stat"][i].Value, "占比") {
			shareStat = &byKind["table_stat"][i]
		}
	}
	if shareStat == nil || !strings.Contains(shareStat.Value, "最小 30%") || !strings.Contains(shareStat.Value, "最大 45%") {
		t.Fatalf("占比列范围异常（应跳过合计行）：%+v", byKind["table_stat"])
	}
	// 百分比列不产出合计/占比派生（百分比求和/占比无意义）。
	for _, f := range byKind["table_total"] {
		if strings.Contains(f.Value, "占比") {
			t.Fatalf("百分比列不应产出合计：%q", f.Value)
		}
	}
	// 合计行维度的「合计」不得出现在极值排名中。
	for _, f := range byKind["table_rank"] {
		if strings.Contains(f.Value, "「合计」") {
			t.Fatalf("合计行不应参与排名：%q", f.Value)
		}
	}
	// 同比列有首末变化（8% → -5%）。
	joined := ""
	for _, f := range byKind["table_change"] {
		joined += f.Value + "\n"
	}
	if !strings.Contains(joined, "减少") || !strings.Contains(joined, "13%") {
		t.Fatalf("同比列应产出首末变化：%q", joined)
	}

	cases := []struct {
		raw    string
		want   float64
		suffix string
		wantOK bool
	}{
		{"1,234.5", 1234.5, "", true},
		{"(12.5)", -12.5, "", true},
		{"45%", 45, "%", true},
		{"¥1,000", 1000, "", true},
		{"—", 0, "", false},
		{"NA", 0, "", false},
	}
	for _, c := range cases {
		v, s, ok := parseTableNumber(c.raw)
		if ok != c.wantOK || (ok && (v != c.want || s != c.suffix)) {
			t.Errorf("parseTableNumber(%q) = (%v,%q,%v), want (%v,%q,%v)", c.raw, v, s, ok, c.want, c.suffix, c.wantOK)
		}
	}
}

// TestDeckContextAndInstructions：整稿大纲、当前页标记、衔接提示与兜底。
func TestDeckContextAndInstructions(t *testing.T) {
	pages := []parsedPage{
		{SlideID: "s1", Shapes: []parsedShape{{Kind: "title", Text: "年度复盘"}}},
		{SlideID: "s2", Shapes: []parsedShape{{Kind: "title", Text: "核心数据"}}},
		{SlideID: "s3", Shapes: []parsedShape{{Kind: "textbox", Text: "下一步计划"}}},
	}
	ctx2 := buildDeckContext(pages, "s2")
	for _, want := range []string{"全篇共 3 页", "【当前第2页：核心数据】", "上一页是《年度复盘》", "下一页是《下一步计划》"} {
		if !strings.Contains(ctx2, want) {
			t.Errorf("整稿上下文缺少 %q：%q", want, ctx2)
		}
	}
	if ctx1 := buildDeckContext(pages, "s1"); !strings.Contains(ctx1, "本页是开篇") {
		t.Errorf("首页应提示开篇角色：%q", ctx1)
	}
	if ctx3 := buildDeckContext(pages, "s3"); !strings.Contains(ctx3, "本页是收尾") {
		t.Errorf("末页应提示收尾角色：%q", ctx3)
	}
	if got := buildDeckContext(pages[:1], "s1"); got != "" {
		t.Errorf("单页不应生成整稿上下文：%q", got)
	}
	// 超长 deck 只给邻页，不列全量大纲。
	many := make([]parsedPage, 0, 35)
	for i := 0; i < 35; i++ {
		many = append(many, parsedPage{SlideID: string(rune('a'+i%26)) + string(rune('0'+i/26))})
	}
	longCtx := buildDeckContext(many, many[10].SlideID)
	if strings.Contains(longCtx, "页面大纲") || !strings.Contains(longCtx, "当前为第 11 页") {
		t.Errorf("长 deck 上下文应精简：%q", longCtx)
	}
	// 指令携带整稿上下文。
	got := draftInstructions(narration.ModePolish, inputPage, ScriptDraftSnapshot{DeckContext: ctx2})
	if !strings.Contains(got, "【整稿上下文】") {
		t.Errorf("draftInstructions 未注入整稿上下文：%q", got)
	}
}

// TestTableIndexColumnSkippedAndNotesSourceExcluded：序号列不应成为主指标列；
// 只用备注来源时不掺入页面表格结构事实。
func TestTableIndexColumnSkippedAndNotesSourceExcluded(t *testing.T) {
	sh := parsedShape{
		ID:   "shape-t3",
		Kind: "table",
		TableCells: [][]string{
			{"序号", "型号", "销量"},
			{"1", "A100", "80"},
			{"2", "H800", "128"},
			{"3", "H900", "256"},
		},
	}
	pg := parsedPage{SlideID: "slide-1", Shapes: []parsedShape{sh}}
	facts := factsFromStructuredShapes(pg, "layout")
	rank := ""
	for _, f := range facts {
		if f.Kind == "table_rank" {
			rank += f.Value + "\n"
			if f.Requirement != factRequirementMust && strings.Contains(f.Value, "销量") {
				t.Errorf("销量为主指标列，其排名应为 must_cover：%+v", f)
			}
		}
		if strings.Contains(f.Value, "序号") {
			t.Errorf("序号列不应产出事实：%+v", f)
		}
	}
	if !strings.Contains(rank, "销量") || !strings.Contains(rank, "「H900」（256）") {
		t.Fatalf("应选销量列为主指标并给极值：%q", rank)
	}

	if got := factsFromStructuredShapes(pg, "notes"); len(got) != 0 {
		t.Fatalf("notes 来源不应包含页面表格事实：%+v", got)
	}
}

type identityRewriter struct {
	fakeRewriter
	id string
}

func (r *identityRewriter) CacheIdentity() string { return r.id }

// TestScriptCacheKeyIncludesModelIdentity：切换模型后缓存 key 必须不同，避免复用旧模型产出。
func TestScriptCacheKeyIncludesModelIdentity(t *testing.T) {
	h := NewScriptDraftHandler(nil, nil)
	a := &identityRewriter{id: "siliconflow:model-a"}
	b := &identityRewriter{id: "siliconflow:model-b"}
	if scriptCacheModelIdentity(a) != "siliconflow:model-a" {
		t.Fatalf("CacheIdentity 未生效")
	}
	ka := h.scriptCacheKey("t", narration.ModePolish, "zh-CN", "instr", "src", scriptCacheModelIdentity(a))
	kb := h.scriptCacheKey("t", narration.ModePolish, "zh-CN", "instr", "src", scriptCacheModelIdentity(b))
	if ka.AssetID == kb.AssetID {
		t.Fatalf("不同模型必须得到不同缓存 key")
	}
	if ka.AssetID != h.scriptCacheKey("t", narration.ModePolish, "zh-CN", "instr", "src", scriptCacheModelIdentity(a)).AssetID {
		t.Fatalf("同一模型/输入应稳定得到相同缓存 key")
	}
}
