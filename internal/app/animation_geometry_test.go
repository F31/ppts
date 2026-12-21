package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"

	pptx "github.com/F31/go-pptx/v2/pptx"

	"github.com/F31/ppts/internal/animation"
	"github.com/F31/ppts/internal/animation/animdefault"
	"github.com/F31/ppts/internal/design"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/project"
	"github.com/F31/ppts/internal/render"
)

// seedDocument 把一份 extracted document 落到与解析期完全相同的键上。
// 键写错的话几何会永远读不到，而失败只表现为「元素级动效静默消失」——
// 所以用例直接照抄 ingest.go 的 key 构造，而不是另造一个更好记的路径。
func seedDocument(t *testing.T, objects objectstore.ObjectStore, tenantID, projectID string, revNo int, doc project.Document) {
	t.Helper()
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal document: %v", err)
	}
	putObject(t, objects, objectstore.ObjectKey{
		TenantID: tenantID, ProjectID: projectID,
		Revision: srcRevString(revNo), AssetType: "document", AssetID: "extracted", Ext: "json",
	}, data, "application/json")
}

func geometryDocument() project.Document {
	box := func(x, y, w, h int64) *project.Box { return &project.Box{X: x, Y: y, Width: w, Height: h} }
	return project.Document{
		SchemaVersion: project.SchemaVersion,
		Pages: []*project.Page{
			{
				Index: 0, SlideID: "s1",
				Shapes: []*project.Shape{
					// 故意把要点写在前面：几何的顺序必须由阅读顺序（Y 小在前）决定，
					// 而不是 JSON 里的先后——那就成了「文件里怎么排，动效就怎么排」。
					// 尺寸用真实 EMU（13.33in 宽页）：几十 EMU 的框换算成像素是 0，
					// 编译期会以「无可用包围盒」跳过，用例就测不到自己要测的东西。
					{ID: "sh-bullet", Kind: "text", Text: "第二条", Bounds: box(838200, 2286000, 7315200, 571500)},
					{ID: "sh-bullet-2", Kind: "text", Text: "第三条", Bounds: box(838200, 3000000, 7315200, 571500)},
					{ID: "sh-title", Kind: "text", Text: "标题", Bounds: box(838200, 838200, 7315200, 1143000)},
					// 无包围盒的形状不该出现在几何里：渲染侧无法对它做位移/缩放。
					{ID: "sh-nobounds", Kind: "text", Text: "无框"},
				},
			},
			{
				Index: 1, SlideID: "s2",
				Shapes: []*project.Shape{
					{ID: "sh-image", Kind: "picture", Bounds: box(0, 0, 640, 360)},
				},
			},
		},
	}
}

func TestDocumentGeometryReadsExtractedDocument(t *testing.T) {
	objects := objectstore.NewLocal(t.TempDir(), nil)
	seedDocument(t, objects, "t1", "p1", 2, geometryDocument())

	bySlide, err := NewDocumentGeometry(objects).ElementsBySlide(context.Background(),
		PageGeometryScope{TenantID: "t1", ProjectID: "p1", SourceRevisionNo: 2})
	if err != nil {
		t.Fatalf("read geometry: %v", err)
	}
	if len(bySlide) != 2 {
		t.Fatalf("页数 = %d, want 2（每页都要在表里，哪怕元素为空）", len(bySlide))
	}

	page := bySlide["s1"]
	if len(page) != 3 {
		t.Fatalf("s1 元素 = %d, want 3（无包围盒的必须跳过）: %+v", len(page), page)
	}
	if page[0].ID != "sh-title" || page[0].Kind != "title" {
		t.Fatalf("首个元素 = %+v, want sh-title/title（阅读顺序 + 第一个文字元素算标题）", page[0])
	}
	if page[1].ID != "sh-bullet" || page[1].Kind != "bullet" {
		t.Fatalf("第二个元素 = %+v, want sh-bullet/bullet", page[1])
	}
	if page[2].ID != "sh-bullet-2" || page[2].Kind != "bullet" {
		t.Fatalf("第三个元素 = %+v, want sh-bullet-2/bullet", page[2])
	}
	if b := page[0].Bounds; b == nil || b.X != 838200 || b.Y != 838200 || b.Width != 7315200 || b.Height != 1143000 {
		t.Fatalf("几何没有原样带过来：%+v", b)
	}
	if got := bySlide["s2"]; len(got) != 1 || got[0].Kind != "image" {
		t.Fatalf("s2 = %+v, want 单个 image 元素", got)
	}
}

func TestPageElementsIncludesEmptyCardFrames(t *testing.T) {
	box := func(x, y, w, h int64) *project.Box { return &project.Box{X: x, Y: y, Width: w, Height: h} }
	page := &project.Page{
		Index: 0, SlideID: "cards",
		Shapes: []*project.Shape{
			{ID: "card-a", Kind: "roundRect", Bounds: box(100, 200, 4000, 3000)},
			{ID: "title-a", Kind: "text", Text: "大会全景", Bounds: box(200, 400, 3000, 800)},
			{ID: "card-b", Kind: "roundRect", Bounds: box(5000, 200, 4000, 3000)},
			{ID: "title-b", Kind: "text", Text: "AI Coding", Bounds: box(5100, 400, 3000, 800)},
		},
	}
	got := PageElements(page)
	ids := map[string]string{}
	for _, e := range got {
		ids[e.ID] = e.Kind
	}
	if ids["title-a"] == "" || ids["title-b"] == "" {
		t.Fatalf("titles missing: %+v", ids)
	}
	if ids["card-a"] != "shape" || ids["card-b"] != "shape" {
		t.Fatalf("empty cards must be shape frames: %+v", ids)
	}
	byID := map[string]string{}
	for _, e := range got {
		byID[e.ID] = e.Text
	}
	if byID["title-a"] != "大会全景" || byID["title-b"] != "AI Coding" {
		t.Fatalf("shape text dropped: %+v", byID)
	}
}

// 源版本缺失时不能退化成读 src-00：那是「上一次解析到第 0 版」的内容，
// 与当前讲稿可能毫无关系，拿它编译出的元素轨道会动错东西。
func TestDocumentGeometryRefusesUnknownSourceRevision(t *testing.T) {
	objects := objectstore.NewLocal(t.TempDir(), nil)
	seedDocument(t, objects, "t1", "p1", 0, geometryDocument())

	_, err := NewDocumentGeometry(objects).ElementsBySlide(context.Background(),
		PageGeometryScope{TenantID: "t1", ProjectID: "p1", SourceRevisionNo: 0})
	if err == nil {
		t.Fatal("源版本为 0 时必须报错，而不是去读 src-00")
	}
	if !strings.Contains(err.Error(), "source revision") {
		t.Fatalf("错误信息应点明缺的是源版本：%v", err)
	}
}

func TestDocumentGeometryReportsMissingDocument(t *testing.T) {
	objects := objectstore.NewLocal(t.TempDir(), nil)
	_, err := NewDocumentGeometry(objects).ElementsBySlide(context.Background(),
		PageGeometryScope{TenantID: "t1", ProjectID: "p1", SourceRevisionNo: 3})
	if err == nil {
		t.Fatal("没有解析产物时必须报错：调用方据此只编整页轨道")
	}
}

// 尾部有垃圾的文档必须判失败：json.Decoder.Decode 会忽略尾部多余字节，
// 于是一份被截断拼接的产物会「成功」解析出半页形状，几何随之静默错位。
func TestDocumentGeometryRejectsTrailingGarbage(t *testing.T) {
	objects := objectstore.NewLocal(t.TempDir(), nil)
	putObject(t, objects, objectstore.ObjectKey{
		TenantID: "t1", ProjectID: "p1",
		Revision: srcRevString(4), AssetType: "document", AssetID: "extracted", Ext: "json",
	}, []byte(`{"pages":[{"slideId":"s1"}]}{"pages":[]}`), "application/json")

	if _, err := NewDocumentGeometry(objects).ElementsBySlide(context.Background(),
		PageGeometryScope{TenantID: "t1", ProjectID: "p1", SourceRevisionNo: 4}); err == nil {
		t.Fatal("尾部多余的 JSON 必须判为损坏")
	}
}

func TestDocumentGeometryLoadMemoized(t *testing.T) {
	objects := objectstore.NewLocal(t.TempDir(), nil)
	seedDocument(t, objects, "t1", "p1", 2, geometryDocument())
	inner := objects
	cs := &countingStore{ObjectStore: inner}
	g := NewDocumentGeometry(cs)
	scope := PageGeometryScope{TenantID: "t1", ProjectID: "p1", SourceRevisionNo: 2}
	if _, err := g.ElementsBySlide(context.Background(), scope); err != nil {
		t.Fatal(err)
	}
	if _, err := g.FocusBoxes(context.Background(), scope); err != nil {
		t.Fatal(err)
	}
	pages, err := g.PagesBySlide(context.Background(), scope)
	if err != nil {
		t.Fatal(err)
	}
	if pages["s1"] == nil || pages["s1"].Shapes[0].Text == "" {
		t.Fatalf("PagesBySlide must keep Shape.Text: %+v", pages["s1"])
	}
	if _, _, err := g.SlideSize(context.Background(), scope); err != nil {
		t.Fatal(err)
	}
	if cs.n != 1 {
		t.Fatalf("document.json Get = %d, want 1", cs.n)
	}
}

type countingStore struct {
	objectstore.ObjectStore
	n int
}

func (c *countingStore) Get(ctx context.Context, key objectstore.ObjectKey) (io.ReadCloser, objectstore.ObjectMeta, error) {
	c.n++
	return c.ObjectStore.Get(ctx, key)
}

func TestDocumentGeometryWithoutObjectStore(t *testing.T) {
	if _, err := NewDocumentGeometry(nil).ElementsBySlide(context.Background(),
		PageGeometryScope{TenantID: "t1", ProjectID: "p1", SourceRevisionNo: 1}); err == nil {
		t.Fatal("没有对象存储时必须报错")
	}
}

// 预览与导出共用同一个换算：两处各遍历一遍形状，迟早会在顺序/分类上分叉，
// 表现是「预览动的元素，导出没动」——而输入明明一样。
func TestPageElementsIsPathIndependent(t *testing.T) {
	doc := geometryDocument()
	first := PageElements(doc.Pages[0])
	second := PageElements(doc.Pages[0])
	if len(first) != len(second) {
		t.Fatalf("两次换算长度不同：%d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i].ID != second[i].ID || first[i].Kind != second[i].Kind {
			t.Fatalf("第 %d 个元素不稳定：%+v vs %+v", i, first[i], second[i])
		}
	}
	if PageElements(nil) != nil {
		t.Fatal("nil 页应返回 nil")
	}
}

// 这一条是 2.0b 的验收：从**解析产物**读出的几何必须真的变成渲染计划里的注视矩形。
// 默认规格是 spotlight，不成入口层；几何丢了就会只剩整页静图，和「没配动效」长得一样。
func TestDocumentGeometryReachesRenderPlan(t *testing.T) {
	objects := objectstore.NewLocal(t.TempDir(), nil)
	doc := geometryDocument()
	seedDocument(t, objects, "t1", "p1", 2, doc)

	spec, err := animdefault.DefaultSpec(doc.Pages[0], animdefault.DefaultOptions{
		SlideID: "s1", Language: "zh-CN", DurationMS: 3000, FPS: 24,
	})
	if err != nil {
		t.Fatalf("default spec: %v", err)
	}

	specs := &fakeSpecSource{revs: map[animation.Key]*animation.Revision{
		{TenantID: "t1", ProjectID: "p1", SlideID: "s1", Language: "zh-CN", SourceRevisionNo: 2}: spec,
	}}
	a := NewAnimationPageAssembler(&recordingPublisher{}, specs).
		WithGeometry(NewDocumentGeometry(objects)).
		WithLogger(testLogger(t))

	in := assemblerInput()
	in.Snapshot.Animation.Specs = []AnimationSpecRef{
		{SlideID: "s1", Language: "zh-CN", SourceRevisionNo: 2, Revision: spec.Revision},
	}
	req, err := a.Build(context.Background(), in)
	if err != nil {
		t.Fatalf("build: %v", err)
	}

	compiler, err := render.NewCompiler(render.Options{
		Canvas: design.Canvas{Width: 1280, Height: 720}, FPS: 24, Background: "#FFFFFF",
	})
	if err != nil {
		t.Fatalf("compiler: %v", err)
	}
	plan, err := compiler.Compile([]render.PageInput{
		{Index: 0, SlideID: req.Pages[0].SlideID, DurationMs: req.Pages[0].DurationMs,
			BaseImage: req.Pages[0].BaseImage, Elements: req.Pages[0].Elements,
			Revision: req.Pages[0].Revision, SegmentOffsets: req.Pages[0].SegmentOffsets},
		{Index: 1, SlideID: req.Pages[1].SlideID, DurationMs: req.Pages[1].DurationMs,
			BaseImage: req.Pages[1].BaseImage, Elements: req.Pages[1].Elements,
			Revision: req.Pages[1].Revision, SegmentOffsets: req.Pages[1].SegmentOffsets},
	})
	if err != nil {
		t.Fatalf("compile: %v", err)
	}

	if len(plan.Pages[0].Layers) != 0 {
		t.Fatalf("默认注视规格不应出入口层，got %+v", plan.Pages[0].Layers)
	}
	if len(plan.Pages[0].Focus) < 2 {
		t.Fatalf("几何必须变成 Focus.rect，got %+v", plan.Pages[0].Focus)
	}
	for i, f := range plan.Pages[0].Focus {
		if f.Rect == nil || f.Rect.W <= 0 {
			t.Fatalf("focus[%d] 没有从文档几何得到矩形: %+v", i, f)
		}
	}
	if len(plan.Pages[1].Layers) != 0 || len(plan.Pages[1].Focus) != 0 {
		t.Fatalf("无规格页出现了层或焦点")
	}
}

func TestAnimationPageAssemblerCopiesSlideSize(t *testing.T) {
	objects := objectstore.NewLocal(t.TempDir(), nil)
	doc := geometryDocument()
	doc.SlideWidthEMU = 9144000
	doc.SlideHeightEMU = 5143500
	seedDocument(t, objects, "t1", "p1", 2, doc)

	specs := &fakeSpecSource{revs: map[animation.Key]*animation.Revision{
		{TenantID: "t1", ProjectID: "p1", SlideID: "s1", Language: "zh-CN", SourceRevisionNo: 2}: {Revision: 7},
	}}
	a := NewAnimationPageAssembler(&recordingPublisher{}, specs).
		WithGeometry(NewDocumentGeometry(objects))
	req, err := a.Build(context.Background(), assemblerInput())
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if req.SlideWidthEMU != 9144000 || req.SlideHeightEMU != 5143500 {
		t.Fatalf("slide size = %d×%d, want Office screen16x9", req.SlideWidthEMU, req.SlideHeightEMU)
	}
}

func TestDocumentGeometrySlideSizeFallsBackToSourcePPTX(t *testing.T) {
	objects := objectstore.NewLocal(t.TempDir(), nil)
	doc := geometryDocument()
	seedDocument(t, objects, "t1", "p1", 2, doc)

	srcKey := objectstore.ObjectKey{
		TenantID: "t1", ProjectID: "p1", Revision: "src", AssetType: "source", AssetID: "deck", Ext: "pptx",
	}
	putObject(t, objects, srcKey, sldSzZipForTest(t, 9144000, 5143500), "application/vnd.openxmlformats-officedocument.presentationml.presentation")

	geom := NewDocumentGeometry(objects).WithSourceRevisions(&fakeSourceRevisions{
		rev: &project.SourceRevision{ObjectKey: srcKey.String()},
	})
	w, h, err := geom.SlideSize(context.Background(), PageGeometryScope{
		TenantID: "t1", ProjectID: "p1", SourceRevisionNo: 2,
	})
	if err != nil {
		t.Fatalf("SlideSize: %v", err)
	}
	if w != 9144000 || h != 5143500 {
		t.Fatalf("fallback sldSz = %d×%d, want 9144000×5143500", w, h)
	}
}

// sldSzZipForTest 生成一份结构完整的 PPTX，并把 p:sldSz 改成给定尺寸。
// 页尺寸读取走 go-pptx Presentation.SlideSize()（按关系发现主 Part），因此夹具必须是
// 有效 OPC 包，不能再像以前那样只塞一个 `ppt/presentation.xml`。
func sldSzZipForTest(t *testing.T, cx, cy int64) []byte {
	t.Helper()
	p, err := pptx.New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer p.Close()
	layouts, err := p.Layouts()
	if err != nil || len(layouts) == 0 {
		t.Fatalf("Layouts: %v", err)
	}
	if _, err := p.AddSlide(layouts[0]); err != nil {
		t.Fatalf("AddSlide: %v", err)
	}
	var deck bytes.Buffer
	if _, err := p.Write(context.Background(), &deck); err != nil {
		t.Fatalf("Write: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(deck.Bytes()), int64(deck.Len()))
	if err != nil {
		t.Fatalf("zip: %v", err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	re := regexp.MustCompile(`<(?:[a-zA-Z0-9]+:)?sldSz\b[^>]*/>`)
	repl := []byte(fmt.Sprintf(`<p:sldSz cx="%d" cy="%d" type="screen16x9"/>`, cx, cy))
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		body, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		if f.Name == "ppt/presentation.xml" {
			body = re.ReplaceAll(body, repl)
		}
		w, err := zw.Create(f.Name)
		if err != nil {
			t.Fatalf("create %s: %v", f.Name, err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatalf("write %s: %v", f.Name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return out.Bytes()
}

// TestFocusBarBoxExpandsLabelBand 守「焦点框 = 柱体 + 这根的数字」。
//
// 只框柱体的话，被指的那根柱子自己的数字会被压在纱下面——「指谁谁灰」。
// 四个方向都要测：标签方向是从像素量出来的，负值柱朝下、负值水平条朝左，
// 写死「向上」会把标签带扩到反方向，框与数字分处两侧。
func TestFocusBarBoxExpandsLabelBand(t *testing.T) {
	cases := []struct {
		name string
		bar  project.ChartBar
		want [4]int
	}{
		{
			name: "positive column: label above",
			bar:  project.ChartBar{Box: [4]int{300, 250, 60, 250}, LabelDir: "up", LabelPad: 42},
			want: [4]int{300, 208, 60, 292},
		},
		{
			name: "negative column: label below",
			bar:  project.ChartBar{Box: [4]int{300, 250, 60, 120}, LabelDir: "down", LabelPad: 42},
			want: [4]int{300, 250, 60, 162},
		},
		{
			name: "positive bar: label right",
			bar:  project.ChartBar{Box: [4]int{300, 250, 700, 60}, LabelDir: "right", LabelPad: 71},
			want: [4]int{300, 250, 771, 60},
		},
		{
			name: "negative bar: label left",
			bar:  project.ChartBar{Box: [4]int{300, 250, 200, 60}, LabelDir: "left", LabelPad: 71},
			want: [4]int{229, 250, 271, 60},
		},
		{
			// 没量到标签就不扩：多出来的那块空白在柱子旁边留下一条没被压暗的带，
			// 比不扩更显眼。这条同时守「LabelPad>0 才动框」的前提。
			name: "no measured label: box untouched",
			bar:  project.ChartBar{Box: [4]int{300, 250, 60, 250}},
			want: [4]int{300, 250, 60, 250},
		},
	}
	for _, tc := range cases {
		if got := focusBarBox(tc.bar); got != tc.want {
			t.Errorf("%s: focusBarBox = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestFocusBarBoxClampsToCanvas 守「贴边时能扩多少扩多少」。
//
// 向画布外扩：多出来的部分本来也画不出来，但矩形会变成「原点在画布外」
// 或右下角越界——前者被 toCanvasRect 拒掉（这根柱子整个失去焦点），
// 后者渲染端不查、只是白盖一小块。两头都不该发生。
func TestFocusBarBoxClampsToCanvas(t *testing.T) {
	cases := []struct {
		name string
		bar  project.ChartBar
		want [4]int
	}{
		{
			name: "at top edge: cannot grow",
			bar:  project.ChartBar{Box: [4]int{300, 0, 60, 250}, LabelDir: "up", LabelPad: 42},
			want: [4]int{300, 0, 60, 250},
		},
		{
			name: "near top edge: grow by the room left",
			bar:  project.ChartBar{Box: [4]int{300, 20, 60, 250}, LabelDir: "up", LabelPad: 42},
			want: [4]int{300, 0, 60, 270},
		},
		{
			name: "at bottom edge: cannot grow",
			bar:  project.ChartBar{Box: [4]int{300, 1050, 60, 30}, LabelDir: "down", LabelPad: 42},
			want: [4]int{300, 1050, 60, 30},
		},
		{
			name: "at right edge: cannot grow",
			bar:  project.ChartBar{Box: [4]int{1880, 250, 40, 60}, LabelDir: "right", LabelPad: 71},
			want: [4]int{1880, 250, 40, 60},
		},
		{
			name: "near right edge: grow by the room left",
			bar:  project.ChartBar{Box: [4]int{1880, 250, 20, 60}, LabelDir: "right", LabelPad: 71},
			want: [4]int{1880, 250, 40, 60},
		},
		{
			name: "at left edge: cannot grow",
			bar:  project.ChartBar{Box: [4]int{0, 250, 200, 60}, LabelDir: "left", LabelPad: 71},
			want: [4]int{0, 250, 200, 60},
		},
	}
	for _, tc := range cases {
		if got := focusBarBox(tc.bar); got != tc.want {
			t.Errorf("%s: focusBarBox = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestPageFocusBoxesCarriesLabelBand 守「扩展真的走进了焦点框那条路」。
//
// 单独测 focusBarBox 不够：PageFocusBoxes 若还照着 bar.Box 反推 EMU，
// 函数改得再对，成片里数字照样被压暗。
func TestPageFocusBoxesCarriesLabelBand(t *testing.T) {
	page := &project.Page{SlideID: "s1", Shapes: []*project.Shape{{
		ID: "chart-1", Kind: "chart",
		ChartBars: []project.ChartBar{
			{ID: "b1", Box: [4]int{300, 250, 60, 250}, LabelDir: "up", LabelPad: 42},
			{ID: "b2", Box: [4]int{420, 300, 60, 200}},
		},
	}}}
	byBar := make(map[string]render.EMUBox)
	for _, b := range PageFocusBoxes(page) {
		byBar[b.BarID] = b.Box
	}
	want := render.EMUBox{
		X: pxToEMU(300), Y: pxToEMU(208), Width: pxToEMU(60), Height: pxToEMU(292),
	}
	if got := byBar["b1"]; got != want {
		t.Fatalf("带标签的柱子焦点框 = %+v, want %+v（标签带 42px 必须在框里）", got, want)
	}
	if got, want := byBar["b2"], (render.EMUBox{
		X: pxToEMU(420), Y: pxToEMU(300), Width: pxToEMU(60), Height: pxToEMU(200),
	}); got != want {
		t.Fatalf("没标签的柱子焦点框 = %+v, want %+v（不该被扩）", got, want)
	}
}

func TestPageElementsEmitsBarBodiesNotLabelBand(t *testing.T) {
	page := &project.Page{SlideID: "s1", Shapes: []*project.Shape{{
		ID: "chart-1", Kind: "chart", ChartType: "col",
		ChartOrientation: "vertical",
		Bounds:           &project.Box{X: 1000000, Y: 2000000, Width: 4000000, Height: 3000000},
		ChartBars: []project.ChartBar{
			{ID: "chart-1-b0", Category: "Q1", Value: 174, Box: [4]int{300, 250, 60, 250}, LabelDir: "up", LabelPad: 42},
			{ID: "chart-1-b1", Category: "Q2", Value: -40, Box: [4]int{420, 500, 60, 120}, LabelDir: "down", LabelPad: 30},
		},
	}}}
	got := PageElements(page)
	byID := map[string]render.Element{}
	for _, e := range got {
		byID[e.ID] = e
	}
	b0, ok := byID["chart-1-b0"]
	if !ok {
		t.Fatalf("missing bar element: %+v", byID)
	}
	if b0.Kind != animation.KindBar {
		t.Fatalf("kind = %s, want bar", b0.Kind)
	}
	if b0.GrowAxis != "y" || b0.GrowOrigin != render.OriginBottom {
		t.Fatalf("b0 axis/origin = %s/%s, want y/bottom", b0.GrowAxis, b0.GrowOrigin)
	}
	if b0.Bounds == nil || b0.Bounds.Y != pxToEMU(250) || b0.Bounds.Height != pxToEMU(250) {
		t.Fatalf("grow box used label band: %+v", b0.Bounds)
	}
	if b0.Text != "Q1" {
		t.Fatalf("text = %q, want Q1", b0.Text)
	}
	b1 := byID["chart-1-b1"]
	if b1.GrowOrigin != render.OriginTop {
		t.Fatalf("negative bar origin = %s, want top", b1.GrowOrigin)
	}
}

func TestPageElementsEmitsTableRowsSkipHeader(t *testing.T) {
	const (
		x int64 = 457200
		y int64 = 1280160
		w int64 = 8229600
		h int64 = 914400
	)
	page := &project.Page{SlideID: "s1", Shapes: []*project.Shape{{
		ID: "shape-7", Kind: "table", TableRows: 6, TableCols: 3,
		Bounds: &project.Box{X: x, Y: y, Width: w, Height: h},
		TableCells: [][]string{
			{"时间", "节点", "要点"},
			{"2023-04", "Qwen", "开源"},
			{"2023-08", "Qwen-72B", "长文"},
			{"2024-02", "Qwen1.5", "MoE"},
			{"2024-06", "Qwen2", "多模态"},
			{"2024-09", "Qwen2.5", "代码"},
		},
	}}}
	got := PageElements(page)
	byID := map[string]render.Element{}
	for _, e := range got {
		byID[e.ID] = e
	}
	if _, ok := byID["shape-7-r0"]; ok {
		t.Fatal("header row must stay on the plate")
	}
	r1, ok := byID["shape-7-r1"]
	if !ok {
		t.Fatalf("missing first data row: %+v", byID)
	}
	if r1.Kind != animation.KindRow {
		t.Fatalf("kind = %s, want row", r1.Kind)
	}
	if r1.Text != "2023-04 Qwen 开源" {
		t.Fatalf("text = %q", r1.Text)
	}
	rowH := h / 6
	if r1.Bounds == nil || r1.Bounds.X != x || r1.Bounds.Y != y+rowH || r1.Bounds.Height != rowH {
		t.Fatalf("r1 box = %+v, want y=%d h=%d", r1.Bounds, y+rowH, rowH)
	}
	r5, ok := byID["shape-7-r5"]
	if !ok {
		t.Fatal("missing last data row")
	}
	wantY := y + 5*rowH
	wantH := y + h - wantY
	if r5.Bounds.Y != wantY || r5.Bounds.Height != wantH {
		t.Fatalf("r5 box = %+v, want y=%d h=%d", r5.Bounds, wantY, wantH)
	}
}
