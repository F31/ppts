package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"connectrpc.com/connect"

	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/audit"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/pipeline"
	"github.com/F31/ppts/internal/project"
	"github.com/F31/ppts/internal/tenant"
)

type editorSlideRenderItem struct {
	SlideID    string `json:"slideId"`
	URL        string `json:"url"`
	PreviewURL string `json:"previewUrl,omitempty"`
}

// fallbackPageManifest 在 job_steps 没有成功步骤引用时，按约定对象键直读页面清单。
// 读不到返回 false，调用方维持空列表。
func fallbackPageManifest(ctx context.Context, r *http.Request, objects objectstore.ObjectStore, projects project.ProjectStore, tenantID, userID, projectID string) (*app.PageManifest, bool) {
	revNo := 0
	if revStr := r.URL.Query().Get("revision_no"); revStr != "" {
		n, err := strconv.Atoi(revStr)
		if err != nil || n <= 0 {
			return nil, false
		}
		revNo = n
	} else {
		row, err := projects.GetProject(ctx, tenantID, userID, projectID)
		if err != nil || row == nil {
			return nil, false
		}
		revNo = int(row.CurrentRevision)
	}
	if revNo <= 0 {
		return nil, false
	}
	key := objectstore.ObjectKey{
		TenantID: tenantID, ProjectID: projectID, Revision: srcRevString(revNo),
		AssetType: "render", AssetID: "pages", Ext: "json",
	}
	manifest, err := loadPageManifest(ctx, objects, tenantID, key.String())
	if err != nil || manifest == nil {
		return nil, false
	}
	return manifest, true
}

// signEditorPages 为清单里的页面签发短期可读 URL：URL 为原 PNG，PreviewURL 为舞台展示用同尺寸 JPEG 预览图。
// 键无法解析、跨租户或签发失败的页跳过；预览图缺失时 PreviewURL 留空由前端回退。
func signEditorPages(ctx context.Context, objects objectstore.ObjectStore, tenantID string, pages []app.PageEntry) []editorSlideRenderItem {
	parser, _ := objects.(signedURLParser)
	ttl := 15 * time.Minute
	out := make([]editorSlideRenderItem, 0, len(pages))
	for _, pg := range pages {
		if pg.SlideID == "" || pg.Key == "" {
			continue
		}
		key, perr := objectstore.Parse(pg.Key)
		if perr != nil {
			continue
		}
		if perr = key.EnsureTenant(tenantID); perr != nil {
			continue
		}
		signed, serr := objects.SignedURL(ctx, key, objectstore.OpRead, ttl)
		if serr != nil {
			continue
		}
		item := editorSlideRenderItem{SlideID: pg.SlideID, URL: rewriteLocalSignedURL(parser, signed)}
		if pk, perr := app.EnsurePagePreview(ctx, objects, key); perr == nil {
			if ps, serr := objects.SignedURL(ctx, pk, objectstore.OpRead, ttl); serr == nil {
				item.PreviewURL = rewriteLocalSignedURL(parser, ps)
			}
		}
		out = append(out, item)
	}
	return out
}

// writePageRenderFallback 在拿不到成功步骤引用时直读约定路径上的页面清单。
// 渲染器缺失时只透出 renderer，不签发空图。任务保留会删掉已终态的 parse 任务，
// 页面 PNG 和 pages.json 仍在对象存储里，这时按清单签发，预览才不会变成「还没有渲染图」。
// 返回 false 表示清单不存在，调用方维持原来的空列表响应。
func writePageRenderFallback(w http.ResponseWriter, r *http.Request, objects objectstore.ObjectStore, projects project.ProjectStore, tenantID, userID, projectID string) bool {
	manifest, ok := fallbackPageManifest(r.Context(), r, objects, projects, tenantID, userID, projectID)
	if !ok {
		return false
	}
	slides := []editorSlideRenderItem{}
	if manifest.Renderer != app.RendererUnavailable {
		slides = signEditorPages(r.Context(), objects, tenantID, manifest.Pages)
	}
	writeJSON(w, http.StatusOK, map[string]any{"slides": slides, "renderer": manifest.Renderer})
	return true
}

// editorSlideRender 读取页面清单（PageManifest），为每页渲染 PNG 签发短期匿名可读 URL。
// 优先用最近一次成功解析任务的步骤引用；任务行或成功步骤被保留清掉时，改读约定路径上的 pages.json。
// 解析未完成、页面清单缺失或某页渲染图不存在时，对应项跳过；整体缺失时返回空列表，前端优雅降级为序号/标题缩略图。
func editorSlideRender(w http.ResponseWriter, r *http.Request, jobs JobStore, objects objectstore.ObjectStore, projects project.ProjectStore, members membership.Reader, recorder audit.Recorder) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	projectID := r.PathValue("pid")
	if _, ok := requireProjectAccess(w, r, projects, members, recorder); !ok {
		return
	}
	ctx := r.Context()
	job, err := jobs.LatestSucceededJob(ctx, principal.TenantID, projectID, string(pipeline.KindParse))
	if errors.Is(err, pipeline.ErrNoSucceededJob) {
		if !writePageRenderFallback(w, r, objects, projects, principal.TenantID, principal.UserID, projectID) {
			writeJSON(w, http.StatusOK, map[string]any{"slides": []editorSlideRenderItem{}})
		}
		return
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if revStr := r.URL.Query().Get("revision_no"); revStr != "" {
		revNo, perr := strconv.Atoi(revStr)
		if perr != nil {
			writeConnectError(w, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid revision_no")))
			return
		}
		matched, merr := parseJobForRevision(ctx, jobs, principal.TenantID, projectID, revNo)
		if errors.Is(merr, pipeline.ErrNoSucceededJob) {
			if !writePageRenderFallback(w, r, objects, projects, principal.TenantID, principal.UserID, projectID) {
				writeJSON(w, http.StatusOK, map[string]any{"slides": []editorSlideRenderItem{}})
			}
			return
		}
		if merr != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		job = matched
	}
	ref, err := jobs.StepResultRef(tenant.WithContext(ctx, principal.TenantID), job.ID, "pages")
	if err != nil || ref == "" {
		// 渲染器缺失时 app.publishPageManifest 会写一份 renderer="unavailable" 的清单，
		// 但把 pages 步骤标为 failed；StepResultRef 只查 state='success'，于是这里拿不到 ref，
		// 接口退化成 {"slides":[]}，前端无法区分「能力缺失」与「尚未渲染」，主区域还会
		// 显示「就绪后展示」误导用户继续等。回退按约定键直读清单，把原因透出去。
		if !writePageRenderFallback(w, r, objects, projects, principal.TenantID, principal.UserID, projectID) {
			writeJSON(w, http.StatusOK, map[string]any{"slides": []editorSlideRenderItem{}})
		}
		return
	}
	manifest, err := loadPageManifest(ctx, objects, principal.TenantID, ref)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	out := signEditorPages(ctx, objects, principal.TenantID, manifest.Pages)
	// renderer 为空串=正常（有页面图）；"unavailable"=渲染器缺失，此时 slides 必为空。
	// 不把它隐含在"slides 为空"里：那样前端无法区分"能力缺失"与"暂未渲染"。
	writeJSON(w, http.StatusOK, map[string]any{"slides": out, "renderer": manifest.Renderer})
}

// projectParseStatus 暴露项目当前版本的解析状态，供前端决定能否拉取页面列表，并区分
// 「解析中」与「解析失败」。前端先探测本端点，只有 ready 时才调用 GetSlides：后端用
// CodeNotFound（HTTP 404）表达「当前版本解析文档缺失」，未就绪时反复调用会在浏览器控制台
// 刷出并无实际故障的 404，也会把正常业务态误读成接口故障。
//
// 状态语义：
//
//	ready   —— 当前版本的解析文档对象已存在，GetSlides 可正常返回页面。
//	none    —— 该项目没有任何 parse 任务（从未导入，或导入未触发解析）。
//	running —— 最近一次 parse 任务仍在进行，或虽有成功记录但当前版本产物缺失且可能有新导入在进行。
//	failed  —— 最近一次 parse 任务终态失败（failed/cancel*/unknown），或成功记录存在但当前版本产物缺失（数据不一致，提示重新导入）。
//	stalled —— 排队任务从未被 worker 领取且已超时，典型成因是只启动了 server、没启动 worker。
//
// parseQueueStallAfter 是「从未被领取」的排队判定阈值。本地只起 server 不起 worker 时，
// parse 任务会永远停在 queued、attempt=0、lease_owner 为空，界面却一直显示「文档解析中」——
// 这既不是解析慢，也不是解析失败。只对这类任务快速判定，已领取（有 attempt/lease）或正在
// 执行的任务不受影响，避免把大文件正常解析误报成故障。
const parseQueueStallAfter = 2 * time.Minute

func projectParseStatus(w http.ResponseWriter, r *http.Request, jobs JobStore, objects objectstore.ObjectStore, projects project.ProjectStore, members membership.Reader, recorder audit.Recorder) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	projectID := r.PathValue("pid")
	if _, ok := requireProjectAccess(w, r, projects, members, recorder); !ok {
		return
	}
	resp, err := computeProjectParseStatus(r.Context(), jobs, objects, projects, principal.TenantID, principal.UserID, projectID)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// computeProjectParseStatus 是解析状态探测的纯计算实现（不写 HTTP 响应），供独立端点与编辑器聚合端点共用。
func computeProjectParseStatus(ctx context.Context, jobs JobStore, objects objectstore.ObjectStore, projects project.ProjectStore, tenantID, userID, projectID string) (map[string]any, error) {
	// 与 GetSlides 用同一个 docKey 判定产物是否就绪：就绪时前端才会去调 GetSlides，
	// 因此不会出现「探测说 ready、实际却 404」的竞态。objects 为 nil 时（部分单测夹具）
	// 跳过该判定，退回按任务状态推断的旧路径。
	if objects != nil {
		if projectRow, err := projects.GetProject(ctx, tenantID, userID, projectID); err == nil && projectRow != nil {
			docKey := objectstore.DocumentKey(tenantID, projectID, srcRevString(projectRow.CurrentRevision))
			if rc, _, err := objects.Get(ctx, docKey); err == nil {
				rc.Close()
				return map[string]any{"status": "ready", "message": "解析完成"}, nil
			}
		}
	}
	// 取该项目最近的若干任务，筛选 parse 类，按创建时间取最新（List 返回已按 created_at DESC，这里再防御性排序）。
	rows, _, err := jobs.List(ctx, tenantID, projectID, "", "", 50)
	if err != nil {
		return nil, err
	}
	var latest *pipeline.Job
	for _, j := range rows {
		if j.Kind != pipeline.KindParse {
			continue
		}
		if latest == nil || j.CreatedAt.After(latest.CreatedAt) {
			latest = j
		}
	}
	if latest == nil {
		return map[string]any{"status": "none", "message": "尚未导入文档或解析尚未开始"}, nil
	}
	if latest.State == pipeline.StateQueued && latest.Attempt == 0 && latest.LeaseOwner == "" &&
		time.Since(latest.CreatedAt) > parseQueueStallAfter {
		return map[string]any{
			"status":        "stalled",
			"message":       "解析任务长时间未被处理，请确认任务执行器（worker）已启动后重新导入",
			"updatedAtUnix": latest.UpdatedAt.Unix(),
		}, nil
	}
	resp := map[string]any{"updatedAtUnix": latest.UpdatedAt.Unix()}
	switch latest.State {
	case pipeline.StateQueued, pipeline.StateRunning, pipeline.StateRetryWait, pipeline.StateWaitingReview:
		resp["status"] = "running"
		resp["message"] = "文档解析中，请稍候"
	case pipeline.StateSucceeded:
		// 已有成功解析记录却取不到当前版本页面：通常是一次新导入正在解析，乐观视为 running 继续等待；
		// 若确属数据不一致（成功记录存在但产物丢失），不会再出现活跃任务，前端重试上限后停在空态，这里也给可操作提示。
		resp["status"] = "running"
		resp["message"] = "文档解析中，请稍候"
	default: // failed / cancel_requested / canceled / unknown_provider_result
		resp["status"] = "failed"
		if latest.LastError != nil && latest.LastError.Message != "" {
			resp["message"] = latest.LastError.Message
		} else {
			resp["message"] = "文档解析失败，请重新导入"
		}
	}
	return resp, nil
}

func parseJobForRevision(ctx context.Context, jobs JobStore, tenantID, projectID string, revisionNo int) (*pipeline.Job, error) {
	parseJobs, err := jobs.ListSucceededByKind(ctx, tenantID, projectID, pipeline.KindParse)
	if err != nil {
		return nil, err
	}
	for _, job := range parseJobs {
		var snap app.ParseSnapshot
		if err := json.Unmarshal([]byte(job.InputSnapshot), &snap); err == nil && snap.RevisionNo == revisionNo {
			return job, nil
		}
	}
	return nil, pipeline.ErrNoSucceededJob
}
