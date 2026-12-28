package app

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/F31/ppts/internal/integrations/llm"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/narration"
)

// fakeVision 统计视觉提取调用次数，用于验证 insight 快照复用不重复调模型。
type fakeVision struct {
	calls int
	value llm.VisualAnchor
}

func (f *fakeVision) ExtractVisual(context.Context, llm.VisualExtractRequest) ([]llm.VisualAnchor, error) {
	f.calls++
	return []llm.VisualAnchor{f.value}, nil
}

// TestFactsFromAnchorsClassifiesKinds 锁定事实分类：同一份 anchors 投影成
// 带 ElementKind/Source 的原子事实，供 prompt 与后续按类型模板使用。
func TestFactsFromAnchorsClassifiesKinds(t *testing.T) {
	anchors := []narration.SourceAnchor{
		{SlideID: "slide-1", ShapeID: "shape-1", Kind: "shape_table", Raw: "A\t1\nB\t2", Confidence: 1.0},
		{SlideID: "slide-1", Kind: "visual_text", Raw: "图中标题", Confidence: 0.8},
		{SlideID: "slide-1", Kind: "notes", Raw: "演讲者备注", Confidence: 1.0},
	}
	facts := factsFromAnchors("slide-1", anchors)
	if len(facts) != 3 {
		t.Fatalf("facts len = %d, want 3", len(facts))
	}
	if facts[0].ElementKind != "table" || facts[0].Source != "structural" ||
		!strings.Contains(facts[0].Value, "表格内容") {
		t.Errorf("table fact = %+v", facts[0])
	}
	if facts[1].ElementKind != "image" || facts[1].Source != "visual" ||
		!strings.Contains(facts[1].Value, "图片/页面视觉观察") {
		t.Errorf("visual fact = %+v", facts[1])
	}
	if facts[2].ElementKind != "notes" || facts[2].Source != "structural" {
		t.Errorf("notes fact = %+v", facts[2])
	}
	seen := map[string]bool{}
	for _, f := range facts {
		if seen[f.ID] {
			t.Errorf("fact ID 重复：%q", f.ID)
		}
		seen[f.ID] = true
	}
}

// TestAugmentDraftSourceWithAndWithoutFacts 锁定 prompt 与校验基准的拆分：
// 有事实时 prompt 带 ID 编号、必现事实并入 required 基准；无事实时三返回一致透传原素材。
func TestAugmentDraftSourceWithAndWithoutFacts(t *testing.T) {
	// 无事实：三返回透传原素材（缓存键、校验基准、model 输入全一致）。
	plainPrompt, plainRequired, plainOptional := augmentDraftSource("容量 80GB", nil, nil)
	if plainPrompt != "容量 80GB" || plainRequired != "容量 80GB" || plainOptional != "" {
		t.Fatalf("nil facts must passthrough: prompt=%q required=%q optional=%q", plainPrompt, plainRequired, plainOptional)
	}
	facts := []draftFact{
		{ID: "fact-a", Value: "表格列：型号A 128GB"},
		{ID: "fact-b", Value: "图中趋势上升"},
	}
	prompt, required, optional := augmentDraftSource("容量 80GB", facts, nil)
	if !strings.Contains(prompt, "[fact-a]") || !strings.Contains(prompt, "结构化事实") {
		t.Errorf("prompt 缺少事实段落：%q", prompt)
	}
	if !strings.Contains(prompt, "容量 80GB") {
		t.Errorf("prompt 丢失原素材：%q", prompt)
	}
	for _, want := range []string{"容量 80GB", "表格列：型号A 128GB", "图中趋势上升"} {
		if !strings.Contains(required, want) {
			t.Errorf("必现基准缺少 %q：%q", want, required)
		}
	}
	if optional != "" {
		t.Errorf("默认（空 Requirement）事实应按必现处理，optional 应为空：%q", optional)
	}

	// may_cite 事实进 prompt 与 optional，不进 required。
	tiered := []draftFact{
		{ID: "fact-a", Value: "核心结论 100", Requirement: factRequirementMust},
		{ID: "fact-b", Value: "表格明细 200", Requirement: factRequirementMay},
	}
	prompt2, req2, opt2 := augmentDraftSource("本页素材", tiered, nil)
	if !strings.Contains(prompt2, "【必须讲到】") || !strings.Contains(prompt2, "【可选用作佐证】") {
		t.Fatalf("prompt 应按事实级别分区：%q", prompt2)
	}
	if !strings.Contains(req2, "核心结论 100") || strings.Contains(req2, "表格明细 200") {
		t.Fatalf("required 只应含必现事实：%q", req2)
	}
	if !strings.Contains(opt2, "表格明细 200") {
		t.Fatalf("optional 应含可引用事实：%q", opt2)
	}
}

// TestSlideInsightSnapshotReusesCachedVisual 锁定快照复用：相同 (页, 来源) 第二次
// 取 insight 必须命中缓存，不再调用视觉模型（非确定性提取只做一次）。
func TestSlideInsightSnapshotReusesCachedVisual(t *testing.T) {
	objects := objectstore.NewLocal(t.TempDir(), nil)
	oKey := objectstore.ObjectKey{
		TenantID: "tenant-1", ProjectID: "project-1",
		Revision: "src-01", AssetType: "render", AssetID: "page-0001", Ext: "png",
	}
	if err := objects.Put(context.Background(), oKey, strings.NewReader("png"), objectstore.ObjectMeta{ContentType: "image/png"}); err != nil {
		t.Fatal(err)
	}
	vision := &fakeVision{value: llm.VisualAnchor{Kind: "text", Raw: "图中可见 42%", Confidence: 0.8}}
	renderKeys := map[string]string{"slide-1": oKey.String()}
	pg := parsedPage{SlideID: "slide-1", Shapes: []parsedShape{{ID: "shape-1", Kind: "text", Text: "可见文字"}}}
	h := NewScriptDraftHandler(nil, objects).WithVisualExtractor(vision)

	anchors1, facts1 := h.slideInsight(context.Background(), vision, "tenant-1", "project-1", 1, "zh-CN", pg, "", renderKeys)
	if vision.calls != 1 {
		t.Fatalf("第一次 visual calls = %d, want 1", vision.calls)
	}
	anchors2, facts2 := h.slideInsight(context.Background(), vision, "tenant-1", "project-1", 1, "zh-CN", pg, "", renderKeys)
	if vision.calls != 1 {
		t.Fatalf("命中快照后 visual calls = %d, want 1", vision.calls)
	}
	if len(anchors1) != len(anchors2) || len(facts1) != len(facts2) {
		t.Fatalf("快照复用内容不一致：anchors %d→%d, facts %d→%d",
			len(anchors1), len(anchors2), len(facts1), len(facts2))
	}
	hasVisualFact := false
	for _, f := range facts2 {
		if f.Source == "visual" {
			hasVisualFact = true
		}
	}
	if !hasVisualFact {
		t.Errorf("fastsnapshot facts 缺少视觉事实：%+v", facts2)
	}
}

// TestDraftTextWithFactsKeepsGuardSemantics 锁定「事实注入不改守门语义」：
// 事实里的数字仍参与校验（防幻觉），原素材缺数字时判定维持 result 语义。
func TestDraftTextWithFactsKeepsGuardSemantics(t *testing.T) {
	const source = "容量 80GB"
	facts := []draftFact{{ID: "fact-a", Value: "表格列：型号B 128GB"}}
	f := &fakeRewriter{replies: []string{"这款设备的存储能力足够充裕。"}}
	h := newDraftHandlerForTest(f)
	_, _, degraded, err := h.draftText(context.Background(), "tenant-1", "project-1", "slide-1", "zh-CN",
		narration.ModePolish, draftInput{Kind: inputPage, Text: source}, facts, ScriptDraftSnapshot{}, f)
	if err != nil {
		t.Fatalf("draftText: %v", err)
	}
	if !degraded {
		t.Fatalf("事实/原素材数字都被丢弃应 degraded（模型必须保留 80GB 与 128GB）")
	}
}

// TestTableStatFacts 锁定表格确定性统计与事实分级：
// 范围/排名保持既有可追溯性；主指标列排名为 must_cover、其余为 may_cite；
// 新增合计/均值、最高占比、首末变化等由代码计算的派生指标（可选引用）。
func TestTableStatFacts(t *testing.T) {
	sh := parsedShape{
		ID:   "shape-t1",
		Kind: "table",
		TableCells: [][]string{
			{"型号", "容量(GB)", "价格"},
			{"A100", "80", "10000"},
			{"H800", "128", "15000"},
			{"H900", "256", "12000"},
		},
		TableRows: 4,
		TableCols: 3,
	}
	facts := factsFromStructuredShapes(parsedPage{SlideID: "slide-1", Shapes: []parsedShape{sh}}, "")
	byKind := map[string][]draftFact{}
	for _, f := range facts {
		if f.ElementKind != "table" || f.Source != "structural" || f.Confidence != 1.0 {
			t.Errorf("fact 元数据异常：%+v", f)
		}
		byKind[f.Kind] = append(byKind[f.Kind], f)
	}
	// 第二列（容量）：最小 80 最大 256。
	if len(byKind["table_stat"]) != 2 {
		t.Fatalf("table_stat facts = %+v", byKind["table_stat"])
	}
	var capFact *draftFact
	for i := range byKind["table_stat"] {
		if strings.Contains(byKind["table_stat"][i].Value, "容量(GB)") {
			capFact = &byKind["table_stat"][i]
		}
	}
	if capFact == nil {
		t.Fatalf("缺容量列事实：%+v", byKind["table_stat"])
	}
	if !strings.Contains(capFact.Value, "最小 80") || !strings.Contains(capFact.Value, "最大 256") {
		t.Fatalf("容量列范围 = %q", capFact.Value)
	}
	if capFact.Requirement != factRequirementMay {
		t.Errorf("全列范围是可选佐证，应标 may_cite：%+v", capFact)
	}

	// 排名事实：容量列数值最大 H900（256）、最小 A100（80）；容量是主指标列 → must_cover。
	if len(byKind["table_rank"]) != 2 {
		t.Fatalf("table_rank facts = %+v", byKind["table_rank"])
	}
	var capRank, priceRank *draftFact
	for i := range byKind["table_rank"] {
		if strings.Contains(byKind["table_rank"][i].Value, "容量(GB)") {
			capRank = &byKind["table_rank"][i]
		}
		if strings.Contains(byKind["table_rank"][i].Value, "价格") {
			priceRank = &byKind["table_rank"][i]
		}
	}
	if capRank == nil || priceRank == nil {
		t.Fatalf("排名事实缺列：%+v", byKind["table_rank"])
	}
	if !strings.Contains(capRank.Value, "数值最大的维度是「H900」（256）") ||
		!strings.Contains(capRank.Value, "数值最小的维度是「A100」（80）") {
		t.Fatalf("容量排名事实缺极值对应维度：%q", capRank.Value)
	}
	if capRank.Requirement != factRequirementMust {
		t.Errorf("主指标列排名应标 must_cover：%+v", capRank)
	}
	if priceRank.Requirement != factRequirementMay {
		t.Errorf("非主指标列排名应标 may_cite：%+v", priceRank)
	}

	// 派生指标：合计/均值、最高占比、首末变化，全部可选引用。
	allDerived := strings.Join(func() []string {
		out := make([]string, 0, 8)
		for _, kind := range []string{"table_total", "table_share", "table_change"} {
			for _, f := range byKind[kind] {
				if f.Requirement != factRequirementMay {
					t.Errorf("%s 应标 may_cite：%+v", kind, f)
				}
				out = append(out, f.Value)
			}
		}
		return out
	}(), "\n")
	for _, want := range []string{"合计为 464", "平均为 154.67", "「H900」占比最高，约为 55.2%", "增加 176", "变化率 220%"} {
		if !strings.Contains(allDerived, want) {
			t.Errorf("派生指标缺少 %q：%s", want, allDerived)
		}
	}
}

// TestChartStatFacts 锁定图表确定性统计：每条系列产出「最小/最大」范围事实，
// 含对应类别名；NaN/Inf 不进入统计。
func TestChartStatFacts(t *testing.T) {
	sh := parsedShape{
		ID:              "shape-c1",
		Kind:            "chart",
		ChartType:       "bar",
		ChartCategories: []string{"Q1", "Q2", "Q3"},
		ChartSeries: []parsedChartSerie{
			{Name: "华东", Values: []float64{12.5, 20, 1676.0}},
			{Name: "华北", Values: []float64{30, 25, 8}},
		},
	}
	facts := factsFromStructuredShapes(parsedPage{SlideID: "slide-1", Shapes: []parsedShape{sh}}, "")
	// 每条系列产出 range + trend 两个事实（2 系列 × 2 = 4）。
	if len(facts) != 4 {
		t.Fatalf("facts = %+v，want 4（每系列 range+trend）", facts)
	}
	var east, north, eastTrend *draftFact
	for i := range facts {
		if facts[i].ElementKind != "chart" || facts[i].Confidence != 1.0 {
			t.Errorf("fact 元数据异常：%+v", facts[i])
		}
		switch facts[i].Kind {
		case "chart_stat":
			if strings.Contains(facts[i].Value, "华东") {
				east = &facts[i]
			}
			if strings.Contains(facts[i].Value, "华北") {
				north = &facts[i]
			}
		case "chart_trend":
			if strings.Contains(facts[i].Value, "华东") {
				eastTrend = &facts[i]
			}
		}
	}
	if east == nil || !strings.Contains(east.Value, "最小 12.5") || !strings.Contains(east.Value, "最大 1676") ||
		!strings.Contains(east.Value, "最小对应「Q1」") || !strings.Contains(east.Value, "最大对应「Q3」") {
		t.Fatalf("华东系列事实 = %+v", east)
	}
	if north == nil || !strings.Contains(north.Value, "最小 8") || !strings.Contains(north.Value, "最大 30") {
		t.Fatalf("华北系列事实 = %+v", north)
	}
	// 华东 12.5→20→1676：单调上升。
	if eastTrend == nil || !strings.Contains(eastTrend.Value, "上升") ||
		!strings.Contains(eastTrend.Value, "起始 12.5") || !strings.Contains(eastTrend.Value, "结束 1676") {
		t.Fatalf("华东趋势事实 = %+v", eastTrend)
	}
}

// TestSeriesTrend 锁定趋势判定：单调上升/下降、持平、波动、数据不足。
func TestSeriesTrend(t *testing.T) {
	cases := []struct {
		name   string
		values []float64
		want   string
	}{
		{"单调上升", []float64{1, 2, 3, 4}, "上升"},
		{"单调下降", []float64{10, 8, 6}, "下降"},
		{"持平", []float64{5, 5, 5}, "持平"},
		{"波动", []float64{10, 20, 5, 30}, "波动"},
		{"数据不足", []float64{42}, "数据不足"},
		{"空", nil, "数据不足"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			trend, first, last, ok := seriesTrend(c.values)
			if trend != c.want {
				t.Fatalf("trend = %q, want %q (first=%v last=%v ok=%v)", trend, c.want, first, last, ok)
			}
			if c.want == "数据不足" && ok {
				t.Fatalf("数据不足应 ok=false")
			}
			if c.want != "数据不足" && !ok {
				t.Fatalf("%s 应 ok=true", c.want)
			}
		})
	}
}

// TestFmtFactNumber 锁定数值格式化：定点无科学计数、去尾零、-0 归一。
func TestFmtFactNumber(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{1676.0, "1676"},
		{12.5, "12.5"},
		{0, "0"},
		// Go 里字面量 -0.0 就是 +0，必须用 Copysign 造真正的负零，
		// 否则这条用例与 {0, "0"} 完全重复，fmtFactNumber 的 "-0" 兜底无人验证。
		{math.Copysign(0, -1), "0"},
		{1e-7, "0.0000001"},
	}
	for _, c := range cases {
		if got := fmtFactNumber(c.in); got != c.want {
			t.Errorf("fmtFactNumber(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestExtractFactCitations 锁定引用标记的提取与剥离：只摘出 [A-Za-z0-9-]
// 范围内的 fact ID、保序去重，正文标记被剥干净。
func TestExtractFactCitations(t *testing.T) {
	text := "模型容量是 128GB〔fact-a〕，支持 80GB〔fact-b〕 与 12.5 倍速〔fact-a〕。"
	clean, cited := extractFactCitations(text)
	if clean != "模型容量是 128GB，支持 80GB 与 12.5 倍速。" {
		t.Fatalf("clean = %q", clean)
	}
	if len(cited) != 2 || cited[0] != "fact-a" || cited[1] != "fact-b" {
		t.Fatalf("cited = %v, want [fact-a fact-b]（保序去重）", cited)
	}
	// 无标记原样返回。
	plain, none := extractFactCitations("纯正文没有引用")
	if plain != "纯正文没有引用" || len(none) != 0 {
		t.Fatalf("plain = %q cited=%v", plain, none)
	}
	// 非法/畸形标记不匹配白名单 → 原样保留、不产生引用（宁可漏判也不误剥）。
	weird, wCited := extractFactCitations("异常〔fact-©〕〔fact-〕〔fact-a b〕")
	if len(wCited) != 0 {
		t.Fatalf("weird cited = %v, want none", wCited)
	}
	if weird != "异常〔fact-©〕〔fact-〕〔fact-a b〕" {
		t.Fatalf("weird clean = %q，畸形标记应原样保留", weird)
	}
}

// TestUnknownFactCitations 锁定幻觉引用识别：available 外的 ID 被判为未知。
func TestUnknownFactCitations(t *testing.T) {
	facts := []draftFact{{ID: "fact-a"}, {ID: "fact-b"}}
	if got := unknownFactCitations([]string{"fact-a"}, facts); len(got) != 0 {
		t.Fatalf("known citation flagged: %v", got)
	}
	got := unknownFactCitations([]string{"fact-a", "fact-z"}, facts)
	if len(got) != 1 || got[0] != "fact-z" {
		t.Fatalf("unknown = %v, want [fact-z]", got)
	}
	if got := unknownFactCitations(nil, facts); len(got) != 0 {
		t.Fatalf("empty citations = %v", got)
	}
	// 无可用 facts 时出现的任何引用都无依据 → 判未知（触发二轮删标，防幻觉）。
	if got := unknownFactCitations([]string{"fact-a"}, nil); len(got) != 1 || got[0] != "fact-a" {
		t.Fatalf("no available facts: %v", got)
	}
}

// TestDraftTextRejectsUnknownFactCitation 锁定幻觉引用进第二轮修补：
// 首轮标注了不存在的 fact-z → 二轮指令必须点名该编号；二轮修正后落库纯文本。
func TestDraftTextRejectsUnknownFactCitation(t *testing.T) {
	const source = "容量 80GB"
	facts := []draftFact{{ID: "fact-a", Value: "容量 80GB"}}
	f := &fakeRewriter{replies: []string{
		"容量为 80GB，依据事实〔fact-z〕。",
		"容量为 80GB。", // 二轮删除幻觉引用
	}}
	h := newDraftHandlerForTest(f)
	text, _, degraded, err := h.draftText(context.Background(), "tenant-1", "project-1", "slide-1", "zh-CN",
		narration.ModePolish, draftInput{Kind: inputPage, Text: source}, facts, ScriptDraftSnapshot{}, f)
	if err != nil {
		t.Fatalf("draftText: %v", err)
	}
	if degraded {
		t.Fatalf("二轮修正后不应 degraded")
	}
	if text != "容量为 80GB。" {
		t.Fatalf("text = %q，应为二轮纯文本（剥离标记）", text)
	}
	if len(f.calls) != 2 {
		t.Fatalf("应调用两次（首轮 + 修补），实际 %d", len(f.calls))
	}
	if !strings.Contains(f.calls[1].Instructions, "fact-z") {
		t.Fatalf("二轮指令未点名幻觉引用：%q", f.calls[1].Instructions)
	}
}

// TestDraftTextCitationOKNoGuard 锁定合法引用不触发二轮且标记被剥离。
func TestDraftTextCitationOKNoGuard(t *testing.T) {
	const source = "容量 80GB"
	facts := []draftFact{{ID: "fact-a", Value: "容量 80GB"}}
	f := &fakeRewriter{replies: []string{"容量为 80GB〔fact-a〕，满足设计要求。"}}
	h := newDraftHandlerForTest(f)
	text, _, degraded, err := h.draftText(context.Background(), "tenant-1", "project-1", "slide-1", "zh-CN",
		narration.ModePolish, draftInput{Kind: inputPage, Text: source}, facts, ScriptDraftSnapshot{}, f)
	if err != nil {
		t.Fatalf("draftText: %v", err)
	}
	if degraded || len(f.calls) != 1 {
		t.Fatalf("合法引用应一次通过（calls=%d, degraded=%v）", len(f.calls), degraded)
	}
	if text != "容量为 80GB，满足设计要求。" {
		t.Fatalf("text = %q，应剥离标记", text)
	}
}

// TestAugmentDraftSourceCohesionInstruction 锁定页面级编排指令：
// 多异构元素页的 prompt 含【编排】引导、单元素页与无 facts 页不含；且该指令
// 不进校验基准（它没有可校验的事实数字，混入会污染 CheckPreserved）。
func TestAugmentDraftSourceCohesionInstruction(t *testing.T) {
	// 多元素页：表格 + 图表 → 编排指令出现。
	multi := []draftFact{
		{ID: "fact-a", ElementKind: "table", Value: "表格列「容量」数值范围：最小 80，最大 256"},
		{ID: "fact-b", ElementKind: "chart", Value: "图表系列「华东」数值范围：最小 12.5，最大 1676"},
	}
	promptMulti, requiredMulti, optionalMulti := augmentDraftSource("容量 80GB", multi, nil)
	if !strings.Contains(promptMulti, "【编排】") || !strings.Contains(promptMulti, "chart、table") {
		t.Fatalf("多元素 prompt 应含编排指令（枚举 ElementKind 排序后）：%q", promptMulti)
	}
	if requiredMulti != "容量 80GB\n表格列「容量」数值范围：最小 80，最大 256\n图表系列「华东」数值范围：最小 12.5，最大 1676" {
		t.Fatalf("多元素必现基准应只含素材与默认必现事实值，不含编排说明：%q", requiredMulti)
	}
	if optionalMulti != "" {
		t.Fatalf("默认必现事实不应进 optional：%q", optionalMulti)
	}

	// 单元素页：事实虽多但同类型 → 无编排指令。
	single := []draftFact{
		{ID: "fact-a", ElementKind: "chart", Value: "图表系列「华东」数值范围：最小 12.5，最大 1676"},
		{ID: "fact-b", ElementKind: "chart", Value: "图表系列「华北」数值范围：最小 8，最大 30"},
	}
	promptSingle, requiredSingle, _ := augmentDraftSource("销量", single, nil)
	if strings.Contains(promptSingle, "【编排】") {
		t.Fatalf("单元素页不应有编排指令：%q", promptSingle)
	}
	if !strings.Contains(requiredSingle, "销量") {
		t.Fatalf("单元素页必现基准丢失素材：%q", requiredSingle)
	}

	// 无 facts：三返回透传原素材。
	plainP, plainReq, plainOpt := augmentDraftSource("容量 80GB", nil, nil)
	if plainP != "容量 80GB" || plainReq != "容量 80GB" || plainOpt != "" {
		t.Fatalf("nil facts 应透传：prompt=%q required=%q optional=%q", plainP, plainReq, plainOpt)
	}
}

// TestElementTemplatePrompt 锁定按类型模板：按页面含有的元素类型给出讲解结构，
// 模板只讲结构不含数字；无任何已识别类型时返回空串。
func TestElementTemplatePrompt(t *testing.T) {
	// 图表 + 表格 + 图片。
	chartTableImage := elementTemplatePrompt(map[string]bool{"chart": true, "table": true, "image": true})
	for _, want := range []string{"【讲解结构】", "图表：优先讲趋势/对比/极值", "表格：优先讲结构含义", "图片：讲这张图展示的对象"} {
		if !strings.Contains(chartTableImage, want) {
			t.Fatalf("多类型模板缺 %q：%q", want, chartTableImage)
		}
	}
	if strings.Contains(chartTableImage, "备注：") {
		t.Fatalf("未包含备注类型不应出现备注模板：%q", chartTableImage)
	}
	// 仅图表。
	chartOnly := elementTemplatePrompt(map[string]bool{"chart": true})
	if !strings.Contains(chartOnly, "图表：") || strings.Contains(chartOnly, "表格：") {
		t.Fatalf("仅图表模板 = %q", chartOnly)
	}
	// 未知类型（如文本）→ 空串。
	if got := elementTemplatePrompt(map[string]bool{"text": true}); got != "" {
		t.Fatalf("未知类型应返回空串：%q", got)
	}
	if got := elementTemplatePrompt(nil); got != "" {
		t.Fatalf("空 kinds 应返回空串：%q", got)
	}
}

// TestAugmentDraftSourceTemplateNoPollution 锁定模板/编排说明不进校验基准：
// 多类型页 prompt 含模板与编排，但 required/optional 仍只有素材与事实值（无模板文字）。
func TestAugmentDraftSourceTemplateNoPollution(t *testing.T) {
	facts := []draftFact{
		{ID: "fact-a", ElementKind: "chart", Value: "图表系列「华东」数值范围：最小 12.5，最大 1676"},
		{ID: "fact-b", ElementKind: "table", Value: "表格列「容量」数值范围：最小 80，最大 256"},
	}
	prompt, required, optional := augmentDraftSource("销量 1676", facts, nil)
	if !strings.Contains(prompt, "【讲解结构】") || !strings.Contains(prompt, "【编排】") {
		t.Fatalf("多类型页 prompt 应含模板与编排：%q", prompt)
	}
	for _, text := range []string{required, optional} {
		if strings.Contains(text, "【讲解结构】") || strings.Contains(text, "【编排】") ||
			strings.Contains(text, "优先讲") {
			t.Fatalf("校验基准不应含模板/编排说明：%q", text)
		}
	}
	if required != "销量 1676\n图表系列「华东」数值范围：最小 12.5，最大 1676\n表格列「容量」数值范围：最小 80，最大 256" {
		t.Fatalf("必现基准应为素材+默认必现事实：%q", required)
	}
	if optional != "" {
		t.Fatalf("全部默认必现时 optional 应为空：%q", optional)
	}
}

// TestVisualScenePromptOnly 锁定视觉事实的分级语义：
//   - visual_scene 低置信自由文本：只进 prompt/可选允许集，不作必现基准（M11）；
//   - visual_text 图片文字：可引用但不强制（may_cite）——图片页不该被逼逐字念出图中所有数字。
func TestVisualScenePromptOnly(t *testing.T) {
	anchors := []narration.SourceAnchor{
		{SlideID: "slide-1", Kind: "visual_scene", Raw: "页面左侧是产品实拍图，右侧为参数表", Confidence: 0.5},
		{SlideID: "slide-1", Kind: "visual_text", Raw: "128GB", Confidence: 0.8},
	}
	facts := factsFromAnchors("slide-1", anchors)
	if len(facts) != 2 {
		t.Fatalf("facts = %+v", facts)
	}
	if !facts[0].PromptOnly || !isSceneKind(facts[0].Kind) {
		t.Fatalf("visual_scene 应为 PromptOnly：%+v", facts[0])
	}
	if facts[1].PromptOnly || isSceneKind(facts[1].Kind) {
		t.Fatalf("visual_text 不应 PromptOnly：%+v", facts[1])
	}
	if facts[1].Requirement != factRequirementMay {
		t.Fatalf("visual_text 应为 may_cite（允许引用、不强制）：%+v", facts[1])
	}

	prompt, required, optional := augmentDraftSource("容量参数", facts, nil)
	if !strings.Contains(prompt, "整页视觉场景：页面左侧是产品实拍图") || !strings.Contains(prompt, "【画面理解参考】") {
		t.Fatalf("prompt 应含场景描述与画面参考分区：%q", prompt)
	}
	if !strings.Contains(prompt, "【可选用作佐证】") || !strings.Contains(prompt, "128GB") {
		t.Fatalf("prompt 应把图片文字放进可选事实：%q", prompt)
	}
	// 必现基准只含原素材（容量参数），不含 visual_text 与场景描述，不逼模型念图。
	if required != "容量参数" {
		t.Fatalf("必现基准不应包含可选视觉事实：%q", required)
	}
	if !strings.Contains(optional, "128GB") {
		t.Fatalf("可选基准应允许引用 visual_text：%q", optional)
	}
	if strings.Contains(required, "页面左侧是产品实拍图") {
		t.Fatalf("必现基准不应包含视觉场景描述：%q", required)
	}
}

// TestDraftTextSceneCitationValid 锁定视觉可选事实也可被引用且校验通过——
// 引用校验只看 ID 存在性；可选事实（may_cite）准确引用不判新增。
func TestDraftTextSceneCitationValid(t *testing.T) {
	const source = "容量参数"
	facts := []draftFact{
		{ID: "fact-a", ElementKind: "image", Kind: "visual_scene", Value: "整页视觉场景：产品实拍与参数表", PromptOnly: true},
		{ID: "fact-b", ElementKind: "image", Kind: "visual_text", Value: "图片/页面视觉观察：128GB", Requirement: factRequirementMay},
	}
	f := &fakeRewriter{replies: []string{"从图上看容量为 128GB〔fact-b〕，配图展示了产品实拍。〔fact-a〕"}}
	h := newDraftHandlerForTest(f)
	text, _, degraded, err := h.draftText(context.Background(), "tenant-1", "project-1", "slide-1", "zh-CN",
		narration.ModePolish, draftInput{Kind: inputPage, Text: source}, facts, ScriptDraftSnapshot{}, f)
	if err != nil {
		t.Fatalf("draftText: %v", err)
	}
	if degraded || len(f.calls) != 1 {
		t.Fatalf("合法可选事实引用应一次通过（calls=%d, degraded=%v）", len(f.calls), degraded)
	}
	if strings.Contains(text, "〔") {
		t.Fatalf("落库文本应剥离引用标记：%q", text)
	}
	if !strings.Contains(text, "配图展示了产品实拍") || !strings.Contains(text, "128GB") {
		t.Fatalf("可选事实应能进入讲解：%q", text)
	}
}

// TestLooksLikeCode 锁定代码启发式：含关键字的文本形状判为代码，自然语言不判。
func TestLooksLikeCode(t *testing.T) {
	code := "func main() {\n\tlog.Println(\"start\")\n\treturn\n}"
	if !looksLikeCode(code) {
		t.Fatalf("代码应判为 true")
	}
	if !looksLikeCode("import os\nprint(os.getcwd())") {
		t.Fatalf("Python 代码应判为 true")
	}
	if looksLikeCode("这是我们最新一代高性能计算平台，支持PCIe 5.0") {
		t.Fatalf("自然语言不应判为代码")
	}
	if looksLikeCode("") {
		t.Fatalf("空文本不应判为代码")
	}
}

// TestCodeBlockFacts 锁定代码块事实：产出 code_block 事实、含注释提示、不进校验数字。
func TestCodeBlockFacts(t *testing.T) {
	sh := parsedShape{
		ID:   "shape-code1",
		Kind: "autoshape",
		Text: "// 初始化连接\nfunc init() {\n\tconn := NewConn()\n\treturn conn\n}",
	}
	facts := factsFromStructuredShapes(parsedPage{SlideID: "slide-1", Shapes: []parsedShape{sh}}, "")
	if len(facts) != 1 {
		t.Fatalf("facts = %+v，want 1 个 code_block 事实", facts)
	}
	f := facts[0]
	if f.ElementKind != "code" || f.Kind != "code_block" || f.Source != "structural" || f.Confidence != 1.0 {
		t.Fatalf("code fact 元数据异常：%+v", f)
	}
	if !strings.Contains(f.Value, "含注释") || !strings.Contains(f.Value, "概括这段代码的意图") {
		t.Fatalf("code fact 内容异常：%q", f.Value)
	}
	// 无注释的代码块 → 不含"含注释"提示。
	noComment := parsedShape{ID: "shape-code2", Kind: "textbox", Text: "x := 1\ny := 2\nz := x + y"}
	nf := factsFromStructuredShapes(parsedPage{SlideID: "slide-1", Shapes: []parsedShape{noComment}}, "")
	if len(nf) == 0 || strings.Contains(nf[0].Value, "含注释") {
		t.Fatalf("无注释代码 facts = %+v", nf)
	}
}

// TestOpaqueToImageMapping 锁定 SmartArt/OLE/未解析框的 element 归类为 image
// （无法确定性解析 → 退化视觉讲解）。
func TestOpaqueToImageMapping(t *testing.T) {
	for _, kind := range []string{"graphicframe", "opaque", "ole"} {
		if got := factElementKind(kind); got != "image" {
			t.Fatalf("factElementKind(%q) = %q, want image", kind, got)
		}
	}
	if got := factElementKind("code_block"); got != "code" {
		t.Fatalf("factElementKind(code_block) = %q, want code", got)
	}
	if got := factElementKind("textbox"); got != "text" {
		t.Fatalf("factElementKind(textbox) = %q, want text", got)
	}
}

// TestCodeTemplatePrompt 锁定代码块讲解结构模板。
func TestCodeTemplatePrompt(t *testing.T) {
	got := elementTemplatePrompt(map[string]bool{"code": true})
	if !strings.Contains(got, "代码：讲这段代码做什么（意图）") || !strings.Contains(got, "不要逐行解释语法") {
		t.Fatalf("code 模板 = %q", got)
	}
	if strings.Contains(got, "表格：") || strings.Contains(got, "图表：") {
		t.Fatalf("code 模板不应混入其它类型：%q", got)
	}
}
