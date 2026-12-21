package project

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	pptx "github.com/F31/go-pptx/v2/pptx"
)

// GoPPTXVersion 是本二进制链接的 go-pptx 版本，写入每次解析结果。
// internal/project 的测试会对照 go.mod 的 require，升库时这里必须一起改。
const GoPPTXVersion = "v2.6.2"

// 解析失败原因码（稳定字符串，写入 pipeline.JobError.Code 供界面与排障使用）。
const (
	CodeNotZip           = "not_zip"
	CodeIncomplete       = "incomplete"
	CodeEncrypted        = "encrypted"
	CodeLegacyPPT        = "legacy_ppt"
	CodeLockFile         = "lock_file"
	CodeUnsupported      = "unsupported_format"
	CodeXMLMalformed     = "xml_malformed"
	CodeEncoding         = "encoding"
	CodeDupEntry         = "dup_entry"
	CodeMalformedPackage = "malformed_package"
	CodeTooLarge         = "too_large"
	CodeTooManyPages     = "too_many_pages"
)

// ParseError 是带稳定原因码的解析错误。
// Unwrap 返回底层哨兵错误，errors.Is(err, ErrUnsupportedFormat/ErrMalformedPackage/ErrTooLarge)
// 的判断语义不变；pipeline 通过 ErrorCode() 把 Code 写入 JobError.
type ParseError struct {
	Code    string
	Message string
	Err     error
}

func (e *ParseError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Code
}

func (e *ParseError) Unwrap() error { return e.Err }

// ErrorCode 实现 pipeline 识别的原因码接口。
func (e *ParseError) ErrorCode() string { return e.Code }

// ErrorCodeOf 返回错误链上的原因码；没有则返回空串。
func ErrorCodeOf(err error) string {
	var ce interface{ ErrorCode() string }
	if errors.As(err, &ce) {
		return ce.ErrorCode()
	}
	return ""
}

// DocumentReader 读适配器端口（V4.0 §5.1）。页序、正文、备注、表格、图片与特性清单。
// 由 go-pptx 适配实现；渲染与播放能力不在此端口（分别由 integrations 的渲染/TTS 适配承担）。
type DocumentReader interface {
	// Inspect 只做结构与特性扫描，产出领域 Document（含逐页报告）。
	Inspect(ctx context.Context, r io.ReaderAt, size int64) (*Document, error)
}

// NamedDocumentReader 是 DocumentReader 的可选扩展：额外接收原始文件名，
// 用于识别 Office 锁文件（~$ 前缀）等仅凭内容无法区分的类别。
type NamedDocumentReader interface {
	DocumentReader
	InspectNamed(ctx context.Context, r io.ReaderAt, size int64, name string) (*Document, error)
}

var (
	// ErrUnsupportedFormat 表示文件不是受支持的 OOXML/PPTX（宏、加密、未知格式）。
	ErrUnsupportedFormat = errors.New("project: unsupported document format")
	// ErrTooLarge 表示超过保护阈值（页数/大小在任务创建前已检查，这里是二次防线）。
	ErrTooLarge = errors.New("project: document exceeds protection limits")
)

// DefaultParseMaxEntries 是 ZIP 条目数预算的缺省值（含目录条目），与 go-pptx
// 默认预算一致；服务端可用 PPTS_PARSE_MAX_ENTRIES 调整。
const DefaultParseMaxEntries = 20000

// DefaultLimits 是解析保护阈值（V4.0 §3.4 默认边界；压测后调整）。
var DefaultLimits = Limits{MaxPages: 100, MaxBytes: 100 << 20, MaxEntries: DefaultParseMaxEntries}

// Limits 解析保护阈值。
type Limits struct {
	MaxPages int
	MaxBytes int64
	// MaxEntries 限制包内 ZIP 条目总数（含目录条目），显式传给 go-pptx 预算，
	// 不依赖库默认值；<=0 时回退 DefaultParseMaxEntries。
	MaxEntries int
}

func (l Limits) maxEntries() int {
	if l.MaxEntries > 0 {
		return l.MaxEntries
	}
	return DefaultParseMaxEntries
}

// GoPPTXReader 以 go-pptx 实现 DocumentReader。版本见 GoPPTXVersion。
type GoPPTXReader struct {
	limits  Limits
	parser  string
	version string
}

// NewGoPPTXReader 创建读适配器。limits 为零值时使用 DefaultLimits。
func NewGoPPTXReader(limits Limits) *GoPPTXReader {
	if limits.MaxPages == 0 && limits.MaxBytes == 0 && limits.MaxEntries == 0 {
		limits = DefaultLimits
	}
	return &GoPPTXReader{limits: limits, parser: "go-pptx", version: GoPPTXVersion}
}

// Inspect 打开 OOXML 包并提取领域视图。
func (g *GoPPTXReader) Inspect(ctx context.Context, r io.ReaderAt, size int64) (*Document, error) {
	return g.InspectNamed(ctx, r, size, "")
}

// InspectNamed 与 Inspect 同语义，额外接收原始文件名用于入口嗅探（锁文件识别）。
func (g *GoPPTXReader) InspectNamed(ctx context.Context, r io.ReaderAt, size int64, name string) (*Document, error) {
	if size > g.limits.MaxBytes {
		return nil, &ParseError{
			Code: CodeTooLarge, Err: ErrTooLarge,
			Message: fmt.Sprintf("文件大小 %s 超过当前上限 %s，请压缩或拆分后重试（too_large）", humanBytes(size), humanBytes(g.limits.MaxBytes)),
		}
	}
	// 入口嗅探（go-pptx v2.6 Sniff/ADR-098）：把锁文件、截断包、加密/旧版 .ppt
	// 与未知内容分开并给出可读原因，而不是统一落成 "not a valid zip file"。
	if format := pptx.Sniff(r, size, name); format != pptx.FormatZip {
		return nil, sniffParseError(format, r, size)
	}
	// 真实世界 PPTX 的 ZIP 目录条目可能带反斜杠（如 `ppt\slides/`），严格 OPC 校验会拒整包。
	// 仅在检测到这类条目时重写为规范包；正常包零拷贝、零额外开销。
	normalized, err := normalizePackageReader(r, size, g.limits.MaxBytes)
	if err != nil {
		return nil, ClassifyPackageError(err, g.limits.MaxBytes)
	}
	if normalized != nil {
		r = bytes.NewReader(normalized)
		size = int64(len(normalized))
	}
	// 显式传入资源预算（ADR-100）：条目上限由 ppts 自己的配置决定，
	// 不依赖 go-pptx 默认值的漂移；其余字段取库基线。
	budget := pptx.DefaultBudget()
	budget.MaxEntries = g.limits.maxEntries()
	p, err := pptx.OpenReader(r, size, pptx.WithBudget(budget))
	if err != nil {
		return nil, classifyOpenError(err)
	}
	defer p.Close()

	doc, err := g.extract(p)
	if err != nil {
		return nil, err
	}
	if len(doc.Pages) > g.limits.MaxPages {
		return nil, &ParseError{
			Code: CodeTooManyPages, Err: ErrTooLarge,
			Message: fmt.Sprintf("文档共 %d 页，超过当前上限 %d 页；可在服务端调整 PPTS_MAX_PARSE_PAGES 后重试（too_many_pages）",
				len(doc.Pages), g.limits.MaxPages),
		}
	}
	// go-pptx v2.6 起 SlideSize 走关系发现主 Part，能覆盖主 Part 非标准命名
	// 与经转码的 UTF-16 presentation.xml；缺失时按 OOXML 缺省 4:3（go-pptx
	// v2.6.2 起；Validate 的 PRES_SLDSZ_MISSING 告警会进入诊断）。
	if sz, szErr := p.SlideSize(); szErr != nil {
		doc.Diagnostics = append(doc.Diagnostics, "IR_SLDSZ_READ: "+szErr.Error())
	} else if sz.Width > 0 && sz.Height > 0 {
		doc.SlideWidthEMU, doc.SlideHeightEMU = int64(sz.Width), int64(sz.Height)
	} else {
		doc.Diagnostics = append(doc.Diagnostics, "IR_SLDSZ_MISSING")
	}
	// 兼容性诊断（ADR-098/099/100，均为 Warning，不阻断打开）：把 go-pptx Validate 的结果
	// 写入 Document.Diagnostics 供排查，上限截断避免大包把诊断清单撑爆。
	doc.Diagnostics = append(doc.Diagnostics, collectValidateDiagnostics(ctx, p)...)
	return doc, nil
}

// maxCompatDiagnostics 是写入 Document.Diagnostics 的兼容性诊断上限。
const maxCompatDiagnostics = 64

// collectValidateDiagnostics 把 go-pptx Validate 的 Warning 级诊断投影为诊断字符串。
func collectValidateDiagnostics(ctx context.Context, p *pptx.Presentation) []string {
	if p == nil {
		return nil
	}
	report := p.Validate(ctx)
	var out []string
	for _, d := range report.Diagnostics {
		if d.Severity != pptx.SeverityWarning {
			continue
		}
		line := d.Code
		if d.Part != "" {
			line += " " + d.Part
		}
		if d.Message != "" {
			line += ": " + d.Message
		}
		out = append(out, line)
		if len(out) >= maxCompatDiagnostics {
			break
		}
	}
	return out
}

func (g *GoPPTXReader) extract(p *pptx.Presentation) (*Document, error) {
	// go-pptx v2 起 ir 子包转为内部实现（门面收敛），这里直接用公共对象模型
	// （Presentation → Slide → Shape）投影领域视图，字段语义对齐 v1 ir：
	// 页序遍历、SpeakerNotesText、HasTiming、PartName，组合形状子项平铺到页级。
	slides, err := p.Slides()
	if err != nil {
		return nil, classifyOpenError(err)
	}
	doc := &Document{
		SchemaVersion: SchemaVersion,
		ParserName:    g.parser,
		ParserVersion: g.version,
		Pages:         make([]*Page, 0, len(slides)),
		Features:      &Features{},
	}
	for i, s := range slides {
		pg := &Page{
			Index:     i,
			SlideID:   slideIDString(s.ID()),
			Part:      s.PartName(),
			Name:      s.Name(),
			HasTiming: s.HasTiming(),
		}
		// 隐藏页（p:sldId@show="0"）：放映与 PDF 导出都会跳过。读取失败则保持 nil（无法确定），
		// 消费方（如渲染页对齐）按"可见"保守处理。
		if hidden, err := s.Hidden(); err == nil {
			pg.Hidden = &hidden
		}
		if notes, err := s.SpeakerNotesText(); err == nil {
			pg.NotesText = notes
		}
		// 切页过渡与自动换页：两者都在 p:transition 上，但语义不同 ——
		// 过渡是"怎么切"，自动换页是"多久切"。成片两者都不还原，
		// 所以都要作为事实暴露，而不是笼统并进"有动画"。
		if spec, err := s.Transition(); err == nil && spec.Type != "" && spec.Type != pptx.TransitionNone {
			pg.Transition = string(spec.Type)
		} else if err != nil && !errors.Is(err, pptx.ErrNotFound) {
			doc.Diagnostics = append(doc.Diagnostics, "IR_TRANSITION_READ: "+err.Error())
		}
		if d, ok, err := s.AdvanceAfter(); err == nil && ok && d > 0 {
			ms := d.Milliseconds()
			pg.AutoAdvanceMS = &ms
		} else if err != nil {
			doc.Diagnostics = append(doc.Diagnostics, "IR_ADVANCE_READ: "+err.Error())
		}
		shapes, err := s.Shapes()
		if err != nil {
			doc.Diagnostics = append(doc.Diagnostics, "IR_SHAPES_READ: "+err.Error())
		}
		for _, sh := range shapes {
			// 组合（GroupShape）：子形状平铺到页级，组本身不入列（v1 ir 语义）。
			if gs, ok := sh.(*pptx.GroupShape); ok && gs != nil {
				if children, err := gs.Children(); err == nil {
					for _, c := range children {
						pg.Shapes = append(pg.Shapes, mapShape(c))
					}
					continue
				}
			}
			pg.Shapes = append(pg.Shapes, mapShape(sh))
		}
		pg.FeatureFlags = collectPageFeatures(pg)
		doc.Pages = append(doc.Pages, pg)
		doc.Features.PageCount++
		if pg.HasTiming {
			doc.Features.SlidesWithTiming++
		}
		if pg.Transition != "" {
			doc.Features.SlidesWithTransition++
		}
		if pg.AutoAdvanceMS != nil {
			doc.Features.SlidesAutoAdvance++
		}
		if len(pg.NotesText) > 0 {
			doc.Features.PagesWithNotes++
		}
	}
	doc.Features = aggregateFeatures(doc.Pages, doc.Features)
	return doc, nil
}

// mapShape 把 v2 公共对象模型的形状句柄投影为领域 Shape（等价 v1 ir 的
// shapeSummary+projectShape：文本框/自选图形取段落文本，表格取行列与单元格
// 文本，图表取类型与标题/分类摘要，图片等仅元信息）。
func mapShape(sh pptx.Shape) *Shape {
	kind := sh.Kind().String()
	out := &Shape{
		ID:       shapeIDString(sh.ID()),
		Name:     sh.Name(),
		Kind:     kind,
		Opaque:   isOpaqueKind(kind),
		NodePath: sh.NodePath(),
		AltText:  sh.AltText(),
	}
	if b, err := sh.Bounds(); err == nil {
		out.Bounds = &Box{X: int64(b.X), Y: int64(b.Y), Width: int64(b.W), Height: int64(b.H)}
	}
	switch s := sh.(type) {
	case *pptx.TableShape:
		rows, _ := s.RowCount()
		cols, _ := s.ColumnCount()
		out.TableRows = rows
		out.TableCols = cols
		out.Text = tableText(s, rows, cols)
		out.TableCells = tableCells(s, rows, cols)
	case *pptx.ChartShape:
		if data, err := s.Data(); err == nil {
			out.ChartType = data.Type.String()
			var sb strings.Builder
			if data.Title != "" {
				sb.WriteString(data.Title)
				sb.WriteString(": ")
			}
			for i, c := range data.Categories {
				if i > 0 {
					sb.WriteString(", ")
				}
				sb.WriteString(c)
			}
			out.Text = sb.String()
			out.ChartCategories = data.Categories
			out.ChartSeries = chartSeries(data.Series)
		}
	case *pptx.AutoShape:
		out.Text = shapeText(s)
	}
	return out
}

// tableCells 把表格逐行逐列抽取为结构化二维切片，供确定性事实提取使用。
func tableCells(ts *pptx.TableShape, rows, cols int) [][]string {
	if rows <= 0 || cols <= 0 {
		return nil
	}
	out := make([][]string, rows)
	for r := 0; r < rows; r++ {
		row := make([]string, cols)
		for c := 0; c < cols; c++ {
			cell, err := ts.Cell(r, c)
			if err != nil {
				continue
			}
			if tf, err := cell.TextFrame(); err == nil {
				row[c] = strings.TrimRight(textFrameText(tf), "\n")
			}
		}
		out[r] = row
	}
	return out
}

// chartSeries 把图表的底层数据系列投影为可确定性计算的视图。
// 每条系列只保留名称与数值（等价于工作簿行）；无内嵌数据时返回 nil。
func chartSeries(series []pptx.ChartSeries) []ChartSeriesData {
	if len(series) == 0 {
		return nil
	}
	out := make([]ChartSeriesData, 0, len(series))
	for _, s := range series {
		out = append(out, ChartSeriesData{Name: s.Name, Values: s.Values})
	}
	return out
}

// shapeText 提取文本框/自选图形正文（段落以 '\n' 连接）；无正文返回空串。
func shapeText(s *pptx.AutoShape) string {
	tf, err := s.TextFrame()
	if err != nil {
		return ""
	}
	return textFrameText(tf)
}

// textFrameText 拼接 TextFrame 全部段落文本（'\n' 分隔）。
func textFrameText(tf *pptx.TextFrame) string {
	paragraphs, err := tf.Paragraphs()
	if err != nil {
		return ""
	}
	var sb strings.Builder
	for i, par := range paragraphs {
		if i > 0 {
			sb.WriteByte('\n')
		}
		if txt, err := par.Text(); err == nil {
			sb.WriteString(txt)
		}
	}
	return sb.String()
}

// tableText 把表格内容序列化为多行 tab 分隔串。
func tableText(ts *pptx.TableShape, rows, cols int) string {
	if rows <= 0 || cols <= 0 {
		return ""
	}
	var sb strings.Builder
	for r := 0; r < rows; r++ {
		if r > 0 {
			sb.WriteByte('\n')
		}
		for c := 0; c < cols; c++ {
			cell, err := ts.Cell(r, c)
			if err != nil {
				continue
			}
			if c > 0 {
				sb.WriteByte('\t')
			}
			if tf, err := cell.TextFrame(); err == nil {
				sb.WriteString(strings.TrimRight(textFrameText(tf), "\n"))
			}
		}
	}
	return sb.String()
}

// isOpaqueKind 判定未知/未解析形状。go-pptx ShapeKind 字符串为短名
// （"opaque"/"picture"/…），未知枚举值形如 "ShapeKind(n)"。
func isOpaqueKind(kind string) bool {
	return kind == "opaque" || kind == "" || strings.HasPrefix(kind, "ShapeKind(")
}

// collectPageFeatures 汇总单页特性提示。
func collectPageFeatures(pg *Page) []string {
	var flags []string
	// 隐藏页（p:sldId@show="0"）：放映、PDF 导出都会跳过它。以前这个事实只存在于
	// Page.Hidden 里，接口不返回，界面上隐藏页与普通页长得一模一样——用户看不出
	// 「为什么这页成片里没有」，也看不出自己正在给一页不会播出的内容写讲稿。
	// 用既有的 featureFlags 通道带出去，避免为它单独改契约。
	// 读取失败时 Page.Hidden 为 nil（无法确定），按可见处理，不加标记。
	if pg.Hidden != nil && *pg.Hidden {
		flags = append(flags, "hidden")
	}
	for _, sh := range pg.Shapes {
		if sh.Opaque {
			flags = append(flags, "opaque_shape:"+sh.Name)
		}
		switch strings.ToLower(sh.Kind) {
		case "picture":
			flags = append(flags, "picture")
		case "audio":
			flags = append(flags, "audio")
		case "video":
			flags = append(flags, "video")
		case "chart":
			flags = append(flags, "chart")
		case "table":
			flags = append(flags, "table")
		}
	}
	if pg.HasTiming {
		flags = append(flags, "timing")
	}
	// 过渡与自动换页分开标记：前者是观感差异，后者是节奏差异。
	// 都归进 timing 会让"这页有动画"与"这页 3 秒自动翻"混为一谈。
	if pg.Transition != "" {
		flags = append(flags, "transition")
	}
	if pg.AutoAdvanceMS != nil {
		flags = append(flags, "auto_advance")
	}
	return dedupe(flags)
}

func aggregateFeatures(pages []*Page, f *Features) *Features {
	for _, pg := range pages {
		for _, sh := range pg.Shapes {
			switch strings.ToLower(sh.Kind) {
			case "picture":
				f.Pictures++
			case "audio":
				f.AudioClips++
			case "video":
				f.VideoClips++
			case "chart":
				f.ChartShapes++
			case "table":
				f.TableShapes++
			}
			if sh.Opaque {
				f.OpaqueShapes++
			}
		}
	}
	return f
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func slideIDString(id pptx.SlideID) string {
	if id == 0 {
		return ""
	}
	return "slide-" + uint32String(uint32(id))
}

func shapeIDString(id pptx.ShapeID) string {
	if id == 0 {
		return ""
	}
	return "shape-" + uint32String(uint32(id))
}

func uint32String(v uint32) string {
	// 小整数用十进制；避免 fmt 引入额外开销，直接手工转换。
	if v == 0 {
		return "0"
	}
	var buf [10]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// sniffParseError 把 go-pptx 嗅探类别映射为带原因码的解析错误。
func sniffParseError(format pptx.Format, r io.ReaderAt, size int64) error {
	switch format {
	case pptx.FormatLockFile:
		return &ParseError{
			Code: CodeLockFile, Err: ErrUnsupportedFormat,
			Message: "这是 Office 打开文件时生成的临时锁文件（~$ 开头），请关闭 Office 后上传正式文件（lock_file）",
		}
	case pptx.FormatCFB:
		code, message := classifyCFB(r, size)
		return &ParseError{Code: code, Err: ErrUnsupportedFormat, Message: message}
	case pptx.FormatIncomplete:
		return &ParseError{
			Code: CodeIncomplete, Err: ErrMalformedPackage,
			Message: "文件不完整或已损坏（可能复制或下载中断），请重新导出后重试（incomplete）",
		}
	default:
		return &ParseError{
			Code: CodeNotZip, Err: ErrUnsupportedFormat,
			Message: "文件不是受支持的演示文稿（不是有效的 PPTX 包）（not_zip）",
		}
	}
}

// classifyCFB 区分加密 OOXML 与旧版二进制 .ppt：两者都是 OLE2 复合文档，
// 但目录流里分别带 "EncryptedPackage" 与 "PowerPoint Document"（UTF-16LE）。
// 识别不到时按"加密或旧版"合并提示。
func classifyCFB(r io.ReaderAt, size int64) (code, message string) {
	const sniffLimit = 1 << 20
	buf := make([]byte, sniffLimit)
	n := size
	if n > sniffLimit {
		n = sniffLimit
	}
	got, _ := r.ReadAt(buf[:n], 0)
	buf = buf[:got]
	if containsUTF16LE(buf, "EncryptedPackage") {
		return CodeEncrypted, "文件已加密，请在 PowerPoint 中解除密码后再上传（encrypted）"
	}
	if containsUTF16LE(buf, "PowerPoint Document") {
		return CodeLegacyPPT, "文件是旧版二进制 .ppt 格式，请在 PowerPoint 中另存为 .pptx 后重试（legacy_ppt）"
	}
	return CodeEncrypted, "文件已加密或为旧版 .ppt，请在 PowerPoint 中解除密码或另存为 .pptx 后重试（encrypted）"
}

func containsUTF16LE(data []byte, s string) bool {
	needle := make([]byte, 0, len(s)*2)
	for _, r := range s {
		needle = append(needle, byte(r), 0)
	}
	return bytes.Contains(data, needle)
}

// classifyOpenError 把 go-pptx 的打开/读取错误映射为带原因码的 ParseError。
// 保留原始错误文本到 Message 末尾（诊断日志可见），Unwrap 保持哨兵判断语义。
func classifyOpenError(err error) error {
	if err == nil {
		return nil
	}
	var pe *ParseError
	if errors.As(err, &pe) {
		return err
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	code, message := CodeMalformedPackage, "文件包结构异常，无法解析"
	base := error(ErrMalformedPackage)
	switch {
	case errors.Is(err, pptx.ErrLimitExceeded) || strings.Contains(lower, "budget") || strings.Contains(lower, "limit exceeded"):
		base = ErrTooLarge
		if strings.Contains(lower, "entries") {
			code, message = CodeTooLarge, "文件内部条目数超过解析预算上限，可在服务端调整 PPTS_PARSE_MAX_ENTRIES 后重试"
		} else {
			code, message = CodeTooLarge, "文件内部结构过大，超过解析预算限制"
		}
	case strings.Contains(lower, "is encrypted") || strings.Contains(lower, "password-protected zip"):
		code, message, base = CodeEncrypted, "文件已加密（ZIP 密码保护），请在 PowerPoint 中解除密码或重新导出后再上传", ErrUnsupportedFormat
	case errors.Is(err, pptx.ErrUnsupportedFormat):
		code, message, base = CodeUnsupported, "文件类型不受支持", ErrUnsupportedFormat
	case strings.Contains(lower, "incomplete zip archive"):
		code, message = CodeIncomplete, "文件不完整或已损坏（可能复制或下载中断），请重新导出后重试"
	case strings.Contains(lower, "office lock file"):
		code, message, base = CodeLockFile, "这是 Office 打开文件时生成的临时锁文件（~$ 开头），请关闭 Office 后上传正式文件", ErrUnsupportedFormat
	case strings.Contains(lower, "ole2 compound"):
		code, message, base = CodeEncrypted, "文件已加密或为旧版 .ppt，请在 PowerPoint 中解除密码或另存为 .pptx 后重试", ErrUnsupportedFormat
	case strings.Contains(lower, "not a zip"):
		code, message, base = CodeNotZip, "文件不是受支持的演示文稿（不是有效的 PPTX 包）", ErrUnsupportedFormat
	case strings.Contains(lower, "encoding") || strings.Contains(lower, "utf-8") || strings.Contains(lower, "utf-16") ||
		strings.Contains(lower, "gbk") || strings.Contains(lower, "gb18030"):
		code, message = CodeEncoding, "文件包含不支持的 XML 编码，请在 PowerPoint 中重新保存后再试"
	case strings.Contains(lower, "part name") || strings.Contains(lower, "collide") || strings.Contains(lower, "duplicate"):
		code, message = CodeDupEntry, "文件包内存在冲突或重名条目，无法可靠解析"
	case strings.Contains(lower, "content types") || strings.Contains(lower, "xml") || strings.Contains(lower, "namespace") ||
		strings.Contains(lower, "unexpected") || strings.Contains(lower, "syntax"):
		code, message = CodeXMLMalformed, "文件内部的 XML 内容损坏或不规范，无法解析"
	}
	return &ParseError{
		Code:    code,
		Err:     base,
		Message: fmt.Sprintf("%s（%s）", message, msg),
	}
}

// ClassifyPackageError 把 NormalizePackage 的错误映射为带原因码的 ParseError。
// limit 是本次规范化使用的字节上限，仅用于生成可读提示。
func ClassifyPackageError(err error, limit int64) error {
	if err == nil {
		return nil
	}
	var pe *ParseError
	if errors.As(err, &pe) {
		return err
	}
	detail := err.Error()
	if errors.Is(err, ErrTooLarge) {
		return &ParseError{
			Code: CodeTooLarge, Err: ErrTooLarge,
			Message: fmt.Sprintf("文件内容解压后超过当前上限 %s，无法安全处理（%s）", humanBytes(limit), detail),
		}
	}
	if strings.Contains(detail, "duplicate") {
		return &ParseError{
			Code: CodeDupEntry, Err: ErrMalformedPackage,
			Message: "文件包内存在冲突或重名条目，无法安全处理（" + detail + "）",
		}
	}
	return &ParseError{
		Code: CodeMalformedPackage, Err: ErrMalformedPackage,
		Message: "文件包结构异常，无法安全处理（" + detail + "）",
	}
}

// humanBytes 把字节数格式化为易读单位（B / KiB / MiB / GiB）。
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	v := float64(n)
	i := -1
	for v >= unit && i < len(units)-1 {
		v /= unit
		i++
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}
