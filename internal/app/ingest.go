// Package app 组装领域端口与适配器，实现业务用例（G1：上传/解析垂直链路）。
// 不播放 JSON 序列化策略；auth 上下文与 tenant 授权由 HTTP/Connect 层注入，
// 本包所有方法显式接收已授权的 tenantID。
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/integrations/render"
	"github.com/F31/ppts/internal/pipeline"
	"github.com/F31/ppts/internal/project"
)

// ParserVersion 记录解析器版本，供 source revision 与缓存键追踪。
// 版本号跟 go.mod 里的 go-pptx，不做成环境变量：报告里的版本必须是这次二进制真正链接的库。
const ParserVersion = "go-pptx-" + project.GoPPTXVersion

// ParseSnapshot 是 parse 任务的输入快照（与任务强绑定，V4.0 §7.1 Job.input_snapshot）。
type ParseSnapshot struct {
	SourceRevisionID string `json:"sourceRevisionId"`
	TenantID         string `json:"tenantId"`
	ProjectID        string `json:"projectId"`
	ObjectKey        string `json:"objectKey"`
	RevisionNo       int    `json:"revisionNo"`
	ParserVersion    string `json:"parserVersion"`
	// Filename 是上传时的原始文件名，用于入口嗅探识别 Office 锁文件（~$ 前缀）。
	// 旧快照没有该字段时为空串，嗅探按内容判定。
	Filename string `json:"filename,omitempty"`
}

// PageEntry 是渲染后单页与源页面的对应关系（页序与 slideId 对齐）。
type PageEntry struct {
	SlideID string `json:"slideId"`
	Index   int    `json:"index"` // 0 基页序
	Key     string `json:"key"`   // 页面 PNG 对象键
}

// RendererUnavailable 是 PageManifest.Renderer 的哨兵值：渲染器（LibreOffice/poppler）
// 未安装导致本次解析没有页面图。与"渲染失败""尚未渲染"区分开，供前端给出确切原因。
const RendererUnavailable = "unavailable"

// PageManifest 是解析阶段渲染产物的清单（供播放服务按 timeline 页序取页面图）。
type PageManifest struct {
	RevisionNo int         `json:"revisionNo"`
	Renderer   string      `json:"renderer,omitempty"`
	Pages      []PageEntry `json:"pages"`
}

// ParseHandler 是解析任务的 worker handler：
// 读源对象 → DocumentReader.Inspect → 写回解析产物（document/features）→ 可选渲染页面 PNG。
type ParseHandler struct {
	objects  objectstore.ObjectStore
	reader   project.DocumentReader
	renderer render.SlideRenderer
	steps    interface {
		MarkStep(context.Context, pipeline.JobStep) error
	}
	projects interface {
		UpdateSourceRevisionPageCount(ctx context.Context, tenantID, projectID string, revisionNo int, pageCount int) error
	}
}

// WithProjects 注入项目 store，用于在解析完成后写回 page_count。
func (h *ParseHandler) WithProjects(p interface {
	UpdateSourceRevisionPageCount(ctx context.Context, tenantID, projectID string, revisionNo int, pageCount int) error
}) *ParseHandler {
	h.projects = p
	return h
}

// NewParseHandler 创建 handler。
func NewParseHandler(objects objectstore.ObjectStore, reader project.DocumentReader) *ParseHandler {
	return &ParseHandler{objects: objects, reader: reader}
}

// WithRenderer 注入渲染器；未注入（或渲染失败）时解析仍成功，仅缺页面图。
func (h *ParseHandler) WithRenderer(r render.SlideRenderer) *ParseHandler {
	h.renderer = r
	return h
}

// WithSteps 注入步骤记录器，用于登记页面渲染结果。
func (h *ParseHandler) WithSteps(s interface {
	MarkStep(context.Context, pipeline.JobStep) error
}) *ParseHandler {
	h.steps = s
	return h
}

// Handle 实现 pipeline.HandlerFunc。
func (h *ParseHandler) Handle(ctx context.Context, job *pipeline.Job) error {
	var snap ParseSnapshot
	if err := json.Unmarshal([]byte(job.InputSnapshot), &snap); err != nil {
		return fmt.Errorf("parse: invalid input snapshot: %w", err)
	}
	key, err := objectstore.Parse(snap.ObjectKey)
	if err != nil {
		return err
	}
	rc, meta, err := h.objects.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("parse: read source object: %w", err)
	}
	defer rc.Close()

	data, err := io.ReadAll(rc)
	if err != nil {
		return err
	}
	// 解析与渲染共用同一份规范化后的包：含反斜杠目录条目的真实世界 PPTX
	// 既不挡在 OPC 校验外，也不把不合规结构原样交给渲染器。
	// 规范化预算与上传/解析共用同一个字节上限（PPTS_MAX_UPLOAD_BYTES），
	// 避免调大上传上限后文件在解压重写阶段被旧的 100 MiB 常量拒绝。
	normalized, err := project.NormalizePackage(data, UploadLimit())
	if err != nil {
		return project.ClassifyPackageError(err, UploadLimit())
	}
	if normalized != nil {
		data = normalized
	}
	var doc *project.Document
	if named, ok := h.reader.(project.NamedDocumentReader); ok {
		doc, err = named.InspectNamed(ctx, bytes.NewReader(data), int64(len(data)), snap.Filename)
	} else {
		doc, err = h.reader.Inspect(ctx, bytes.NewReader(data), int64(len(data)))
	}
	if err != nil {
		return err
	}
	docBytes, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	outKey := objectstore.DocumentKey(key.TenantID, snap.ProjectID, srcRevString(snap.RevisionNo))
	if err := h.objects.Put(ctx, outKey, bytes.NewReader(docBytes), objectstore.ObjectMeta{
		ContentType: "application/json", ContentHash: meta.ContentHash,
	}); err != nil {
		return fmt.Errorf("parse: write extracted document: %w", err)
	}
	// 先落一份不带逐柱包围盒的文档，再拿页面图补——顺序是刻意的：渲染可能不可用，
	// 那时文档仍然必须是完整的（此前就是这样）。补出来的结果再覆盖一次，只在
	// 真有图表被切开时才多这一次写。
	if pngs := h.renderPages(ctx, job, key, data, doc, snap); len(pngs) > 0 {
		added, notes := AnnotateChartBars(visiblePages(doc), pngs)
		doc.Diagnostics = append(doc.Diagnostics, notes...)
		if added > 0 {
			if b, err := json.Marshal(doc); err == nil {
				if err := h.objects.Put(ctx, outKey, bytes.NewReader(b), objectstore.ObjectMeta{
					ContentType: "application/json", ContentHash: meta.ContentHash,
				}); err != nil {
					return fmt.Errorf("parse: rewrite extracted document: %w", err)
				}
			}
		}
	}
	if h.projects != nil && doc.Features != nil && doc.Features.PageCount > 0 {
		// 快照里的 tenant 为空时退回 job 上的 tenant：任务行本身一定是带租户的，
		// 而 page_count 的更新条件含 tenant_id，空值会让更新静默影响 0 行。
		tenantID := snap.TenantID
		if tenantID == "" {
			tenantID = job.TenantID
		}
		if err := h.projects.UpdateSourceRevisionPageCount(ctx, tenantID, snap.ProjectID, snap.RevisionNo, doc.Features.PageCount); err != nil {
			// 写回失败不阻塞解析任务；后续重新解析或手动触发会补写。
			return fmt.Errorf("parse: update page count: %w", err)
		}
	}
	return nil
}

// renderPages 把源页面渲染为 PNG 并登记页序清单。页面图是可选增强：
// 渲染器缺失/不可用或渲染失败都不会让解析任务失败，仅记录失败步骤。
// 返回值与**可见页**同序（隐藏页不参与渲染，见下面的对齐说明）；渲染不可用或
// 失败时返回 nil——调用方据此跳过逐柱包围盒，而不是拿空的图去量。
func (h *ParseHandler) renderPages(ctx context.Context, job *pipeline.Job, srcKey objectstore.ObjectKey, data []byte, doc *project.Document, snap ParseSnapshot) [][]byte {
	if h.steps == nil {
		return nil
	}
	step := pipeline.JobStep{
		JobID: job.ID, TenantID: job.TenantID, StepType: "pages",
		StepKey: "pages:v1:" + srcKey.AssetID,
	}
	if h.renderer == nil {
		// 渲染器缺失（LibreOffice / poppler 未安装）。此前这里直接 return，
		// 不落任何清单，导致下游 /slides/render 返回空 slides——和"渲染失败"、
		// "尚未渲染"在前端完全同貌（都是占位缩略图），用户侧零信号。
		// 改为写 renderer="unavailable" 的空清单：结果仍是"没有图"（诚实），
		// 但把原因写进产物，接口据此返回 renderer 字段供前端给出明确提示。
		h.publishPageManifest(ctx, step, srcKey, snap, PageManifest{
			RevisionNo: snap.RevisionNo, Renderer: RendererUnavailable, Pages: []PageEntry{},
		})
		return nil
	}
	fail := func() {
		step.State = pipeline.StepFailed
		_ = h.steps.MarkStep(ctx, step)
	}
	project.FillSlideSizeFromPPTX(doc, bytes.NewReader(data), int64(len(data)))
	dpi := project.RasterDPI(doc.SlideWidthEMU, doc.SlideHeightEMU)
	tw, th := project.RasterSize(doc.SlideWidthEMU, doc.SlideHeightEMU, dpi)
	res, err := h.renderer.Render(ctx, bytes.NewReader(data), int64(len(data)), render.RenderOptions{
		DPI: dpi, TargetWidth: tw, TargetHeight: th,
	})
	if err != nil || len(res.Pages) == 0 {
		fail()
		return nil
	}
	// 渲染页与解析页的对齐必须以"可见页"为基准：LibreOffice 转 PDF 会跳过隐藏页
	// （p:sldId@show="0"），渲染结果里没有它们的位置。若用解析索引直接对齐，
	// 第一张隐藏页之后的所有页面图都会挂到错误的 slideId 上（缩略图/播放/导出全错位）。
	visible := visiblePages(doc)
	if len(res.Pages) != len(visible) {
		// 页数不匹配说明渲染结果与解析结果无法可靠对应（渲染器漏页/多页）。
		// 宁缺毋错：不落清单，标记步骤失败，避免把错位映射写进产物。
		fail()
		return nil
	}
	revision := srcRevString(snap.RevisionNo)
	entries := make([]PageEntry, 0, len(res.Pages))
	pngs := make([][]byte, 0, len(res.Pages))
	for i, page := range res.Pages {
		src := visible[i]
		key := objectstore.ObjectKey{
			TenantID: srcKey.TenantID, ProjectID: snap.ProjectID, Revision: revision,
			AssetType: "render", AssetID: fmt.Sprintf("page-%04d", page.Index+1), Ext: "png",
		}
		if err := h.objects.Put(ctx, key, bytes.NewReader(page.PNG), objectstore.ObjectMeta{
			ContentType: "image/png", ContentHash: hashBytes(page.PNG), Size: int64(len(page.PNG)),
		}); err != nil {
			fail()
			return nil
		}
		// 同步预生成同像素尺寸 JPEG Web 预览（尽力而为；失败不阻塞解析，播放端首次请求可懒兜底生成）。
		_, _ = WritePagePreview(ctx, h.objects, key, page.PNG)
		entries = append(entries, PageEntry{SlideID: src.SlideID, Index: src.Index, Key: key.String()})
		pngs = append(pngs, page.PNG)
	}
	h.publishPageManifest(ctx, step, srcKey, snap, PageManifest{RevisionNo: snap.RevisionNo, Renderer: res.Report.Renderer, Pages: entries})
	return pngs
}

// visiblePages 是「渲染器看到的页序」：隐藏页（p:sldId@show="0"）在转 PDF 时被跳过，
// 解析索引直接对齐会让第一张隐藏页之后的所有页面图挂到错误的 slideId 上。
func visiblePages(doc *project.Document) []*project.Page {
	out := make([]*project.Page, 0, len(doc.Pages))
	for _, pg := range doc.Pages {
		if pg == nil {
			continue
		}
		if pg.Hidden != nil && *pg.Hidden {
			continue
		}
		out = append(out, pg)
	}
	return out
}

// publishPageManifest 写入页序清单并记录步骤结果。
// 渲染器缺失时同样调用（renderer="unavailable" + StepFailed），确保"没有页面图"
// 这件事在产物里留痕，而不是彻底消失——留痕才能被接口透出、被用户看见。
func (h *ParseHandler) publishPageManifest(ctx context.Context, step pipeline.JobStep, srcKey objectstore.ObjectKey, snap ParseSnapshot, manifest PageManifest) {
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		step.State = pipeline.StepFailed
		_ = h.steps.MarkStep(ctx, step)
		return
	}
	manifestKey := objectstore.ObjectKey{
		TenantID: srcKey.TenantID, ProjectID: snap.ProjectID, Revision: srcRevString(snap.RevisionNo),
		AssetType: "render", AssetID: "pages", Ext: "json",
	}
	if err := h.objects.Put(ctx, manifestKey, bytes.NewReader(manifestBytes), objectstore.ObjectMeta{
		ContentType: "application/json", ContentHash: hashBytes(manifestBytes), Size: int64(len(manifestBytes)),
	}); err != nil {
		step.State = pipeline.StepFailed
		_ = h.steps.MarkStep(ctx, step)
		return
	}
	// 即使清单为空也写 ResultRef：/slides/render 只有拿到 ref 才读得到 renderer 字段。
	// 但渲染器不可用意味着确实没产出页面图，故标记为失败——不能把降级说成成功。
	step.ResultRef = manifestKey.String()
	step.State = pipeline.StepSuccess
	if manifest.Renderer == RendererUnavailable {
		step.State = pipeline.StepFailed
	}
	_ = h.steps.MarkStep(ctx, step)
}

func srcRevString(n int) string {
	return fmt.Sprintf("src-%02d", n)
}
