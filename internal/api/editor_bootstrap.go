package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	pptsv1 "github.com/F31/ppts/gen/ppts/v1"
	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/audit"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/project"
)

// 编辑器首屏聚合：把原先串行 4 跳（parse-status → GetSlides → revision-narration → GetManifest）
// 以及页图 URL 探测合并为一次请求；服务端内部并发执行页面读取与配音播放清单构建。
// 同时提供单版本 web-playback 聚合（轮询兜底/生成完成刷新由 2 跳降为 1 跳），并输出 AAC Web 音频 URL。
type editorBootstrapDeps struct {
	projectSvc  *ProjectService
	playbackSvc *PlaybackService
	jobs        JobStore
	objects     objectstore.ObjectStore
	projects    project.ProjectStore
	members     membership.Reader
	recorder    audit.Recorder
}

func registerEditorBootstrapRoutes(mux *http.ServeMux, d *editorBootstrapDeps, auth func(http.Handler) http.Handler) {
	if d == nil || d.projectSvc == nil || d.playbackSvc == nil || d.projects == nil {
		return
	}
	mux.Handle("GET /projects/{pid}/editor-bootstrap", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.handleBootstrap(w, r)
	})))
	mux.Handle("GET /projects/{pid}/revisions/{rev}/web-playback", auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.handleWebPlayback(w, r)
	})))
}

func (d *editorBootstrapDeps) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	projRow, ok := requireProject(w, r, d.projects, d.members, d.recorder)
	if !ok {
		return
	}
	pid := r.PathValue("pid")
	targetRev := projRow.CurrentRevision
	if revStr := r.URL.Query().Get("revision_no"); revStr != "" {
		if n, err := strconv.Atoi(revStr); err == nil && n > 0 {
			targetRev = n
		}
	}

	if d.jobs != nil {
		localD := *d
		localD.jobs = newRequestJobCache(d.jobs)
		d = &localD
	}
	ctx := withRequestCache(r.Context())
	var (
		wg             sync.WaitGroup
		slidesResp     *connect.Response[pptsv1.GetSlidesResponse]
		slidesErr      error
		narrationMap   map[string]any
		manifestRaw    json.RawMessage
		narErr         error
		renderSlides   = make([]editorSlideRenderItem, 0)
		renderThumbs   = make([]editorSlideRenderItem, 0)
		renderRenderer string
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		slidesResp, slidesErr = d.projectSvc.GetSlides(ctx, connect.NewRequest(&pptsv1.GetSlidesRequest{
			ProjectId: pid, RevisionNo: int64(targetRev),
		}))
	}()
	go func() {
		defer wg.Done()
		narrationMap, manifestRaw, narErr = buildWebPlaybackBundle(ctx, d, principal.TenantID, pid, targetRev)
	}()
	go func() {
		defer wg.Done()
		// 侧栏缩略图走 640px JPEG 缩略图（缓存复用封面缩略图），避免侧栏把几十张原尺寸 PNG 全拉下来抢占播放带宽。
		if m := loadSummaryPageManifest(ctx, d.jobs, d.objects, principal.TenantID, pid, targetRev); m != nil {
			renderRenderer = m.Renderer
			if m.Renderer != app.RendererUnavailable {
				renderSlides = signEditorPages(ctx, d.objects, principal.TenantID, m.Pages)
				for _, pg := range m.Pages {
					if pg.SlideID == "" || pg.Key == "" {
						continue
					}
					if u := signPageThumbnailURL(ctx, d.objects, principal.TenantID, pg.Key); u != nil {
						renderThumbs = append(renderThumbs, editorSlideRenderItem{SlideID: pg.SlideID, URL: *u})
					}
				}
			}
		}
	}()
	wg.Wait()

	if slidesErr != nil && connect.CodeOf(slidesErr) != connect.CodeNotFound {
		writeConnectError(w, slidesErr)
		return
	}

	resp := map[string]any{
		"slides":       nil,
		"revisionNo":   targetRev,
		"parseStatus":  nil,
		"narration":    narrationMap,
		"manifest":     nil,
		"narrationErr": "",
	}
	if len(manifestRaw) > 0 {
		resp["manifest"] = manifestRaw
	}
	if narErr != nil {
		resp["narrationErr"] = narErr.Error()
	}

	if slidesResp != nil && slidesErr == nil {
		raw, err := protojson.Marshal(slidesResp.Msg)
		if err != nil {
			writeConnectError(w, connect.NewError(connect.CodeInternal, err))
			return
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			writeConnectError(w, connect.NewError(connect.CodeInternal, err))
			return
		}
		slArr := fields["slides"]
		if len(slArr) == 0 {
			slArr = json.RawMessage("[]")
		}
		revOut := slidesResp.Msg.GetRevisionNo()
		if revOut <= 0 {
			revOut = int64(targetRev)
		}
		resp["slides"] = slArr
		resp["revisionNo"] = revOut
	} else {
		// 解析文档尚未产出（原前端走 HTTP 404 再调 parse-status 的良性分支）：服务端直接算状态，浏览器无 404 噪音。
		ps, err := computeProjectParseStatus(ctx, d.jobs, d.objects, d.projects, principal.TenantID, principal.UserID, pid)
		if err != nil {
			writeConnectError(w, connect.NewError(connect.CodeInternal, err))
			return
		}
		resp["parseStatus"] = ps
	}
	resp["render"] = map[string]any{"slides": renderSlides, "thumbs": renderThumbs, "renderer": renderRenderer}
	if slidesResp != nil && slidesErr == nil {
		// 页面已就绪：允许浏览器私有缓存 20s（嵌入签名 URL 有效期 ≥15min，余量充足），重复进入免打后端。
		w.Header().Set("Cache-Control", "private, max-age=20")
	} else {
		// 解析未就绪：前端 2s 自动轮询必须每次打到服务端看最新解析进度，绝不能走浏览器缓存。
		w.Header().Set("Cache-Control", "no-store")
	}
	writeJSON(w, http.StatusOK, resp)
}

func (d *editorBootstrapDeps) handleWebPlayback(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := requireRole(r.Context(), d.members, membership.RoleViewer); err != nil {
		writeConnectError(w, err)
		return
	}
	if _, ok := requireProjectAccess(w, r, d.projects, d.members, d.recorder); !ok {
		return
	}
	pid := r.PathValue("pid")
	revNo, err := strconv.Atoi(r.PathValue("rev"))
	if err != nil || revNo <= 0 {
		writeConnectError(w, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid revision_no")))
		return
	}
	statusMap, manifestRaw, err := buildWebPlaybackBundle(r.Context(), d, principal.TenantID, pid, revNo)
	if err != nil {
		writeConnectError(w, err)
		return
	}
	var manifestVal any
	if len(manifestRaw) > 0 {
		manifestVal = manifestRaw
	}
	w.Header().Set("Cache-Control", "private, max-age=10")
	writeJSON(w, http.StatusOK, map[string]any{"status": statusMap, "manifest": manifestVal})
}

func buildWebPlaybackBundle(ctx context.Context, d *editorBootstrapDeps, tenantID, pid string, revNo int) (map[string]any, json.RawMessage, error) {
	statusMap := map[string]any{"ready": false, "timelineKey": "", "pagePngKeys": []string{}, "revisionNo": revNo}
	timelineKey, jobID, err := resolveRevisionNarrationTarget(ctx, d.jobs, tenantID, pid, revNo)
	if err != nil {
		return statusMap, nil, err
	}
	if timelineKey == "" {
		return statusMap, nil, nil
	}
	pagePngKeys, _ := resolvePagePngKeys(ctx, d.jobs, d.objects, tenantID, pid, timelineKey)
	statusMap["ready"] = true
	statusMap["timelineKey"] = timelineKey
	statusMap["pagePngKeys"] = pagePngKeys
	statusMap["jobId"] = jobID
	statusMap["synthesis"] = readSynthesisStats(ctx, d.objects, tenantID, pid, jobID)

	mResp, err := d.playbackSvc.GetManifest(ctx, connect.NewRequest(&pptsv1.GetPlaybackManifestRequest{
		ProjectId: pid, TimelineKey: timelineKey, PagePngKeys: pagePngKeys, TtlSeconds: 900,
	}))
	if err != nil {
		// 状态可读但清单暂不可得：调用方按错误显式提示，不把清单置空伪装成功。
		return map[string]any{"ready": false, "timelineKey": "", "pagePngKeys": []string{}, "revisionNo": revNo}, nil, err
	}
	raw, err := protojson.Marshal(mResp.Msg)
	if err != nil {
		return statusMap, nil, err
	}
	return statusMap, json.RawMessage(raw), nil
}
