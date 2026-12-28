package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/artifact"
	"github.com/F31/ppts/internal/audit"
	"github.com/F31/ppts/internal/imageutil"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/narration"
	"github.com/F31/ppts/internal/pipeline"
	"github.com/F31/ppts/internal/project"
	"github.com/F31/ppts/internal/tenant"
)

// 批量项目摘要：一次请求替代原先前端逐项目 4~6 个 REST 接口的扇出（首页/项目列表 6N 请求）。
// 后端侧先做批量预取（讲稿/草稿数/成品/成功任务优先走集合 SQL，不支持批量接口的存储回退逐项目查询），
// 再用纯函数组装各项目 DTO；任务与页清单经请求级缓存复用，避免循环里重复打 SQL。

type projectSummaryDeps struct {
	jobs      JobStore
	objects   objectstore.ObjectStore
	scripts   narration.Store
	artifacts artifact.Store
	projects  project.ProjectStore
	members   membership.Reader
	recorder  audit.Recorder
	auth      func(http.Handler) http.Handler
}

type projectSummaryDownloadable struct {
	ID     string `json:"id"`
	Format string `json:"format"`
}

type projectSummaryDTO struct {
	VoiceKnown    bool                        `json:"voiceKnown"`
	VoiceStatus   string                      `json:"voiceStatus"`
	SlideCount    *int                        `json:"slideCount"`
	VoicedPages   *int                        `json:"voicedPages"`
	CoverURL      *string                     `json:"coverUrl"`
	ScriptSlides  *int                        `json:"scriptSlides"`
	HasExport     bool                        `json:"hasExport"`
	HasMP4        bool                        `json:"hasMp4"`
	Downloadable  *projectSummaryDownloadable `json:"downloadable"`
	DraftSegments *int                        `json:"draftSegments"`
	StaleSegments *int                        `json:"staleSegments"`
	AnimSpecs     *int                        `json:"animSpecs"`
}

func registerProjectSummaryRoutes(mux *http.ServeMux, d *projectSummaryDeps) {
	if d == nil || d.projects == nil {
		return
	}
	mux.Handle("POST /projects/summary", d.auth(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handleProjectSummaryBatch(w, r, d)
	})))
}

func handleProjectSummaryBatch(w http.ResponseWriter, r *http.Request, d *projectSummaryDeps) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	ctx := withRequestCache(r.Context())
	if err := requireRole(ctx, d.members, membership.RoleViewer); err != nil {
		writeConnectError(w, err)
		return
	}
	var body struct {
		ProjectIDs   []string `json:"projectIds"`
		IncludeTodos bool     `json:"includeTodos"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeConnectError(w, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid JSON body")))
		return
	}
	if len(body.ProjectIDs) > 24 {
		writeConnectError(w, connect.NewError(connect.CodeInvalidArgument, errors.New("at most 24 projectIds per batch")))
		return
	}
	if len(body.ProjectIDs) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"summaries": map[string]projectSummaryDTO{}})
		return
	}
	// 与原 draft-count / stale 端点的 RoleEditor 门禁一致：viewer 不计算 draft/stale 待办。
	editorOK := requireRole(ctx, d.members, membership.RoleEditor) == nil
	includeTodos := body.IncludeTodos && editorOK
	language := requestLanguage(r.Header)

	seen := make(map[string]struct{}, len(body.ProjectIDs))
	allowed := make([]*project.Project, 0, len(body.ProjectIDs))
	for _, rawID := range body.ProjectIDs {
		pid := strings.TrimSpace(rawID)
		if pid == "" {
			continue
		}
		if _, dup := seen[pid]; dup {
			continue
		}
		seen[pid] = struct{}{}
		p, override, err := resolveProject(ctx, d.projects, d.members, principal.TenantID, principal.UserID, pid)
		if err != nil || p == nil {
			// 不可访问的项目不出现在摘要结果中（与原逐接口 404 后前端降级为空摘要一致，且不泄露存在性）。
			continue
		}
		if override {
			recordAdminOverride(ctx, d.recorder, "project.admin_override_access", pid, map[string]any{"surface": "project_summary"})
		}
		allowed = append(allowed, p)
	}

	localDeps := *d
	if d.jobs != nil {
		localDeps.jobs = newRequestJobCache(d.jobs)
	}
	inputs := prefetchProjectSummaryInputs(ctx, &localDeps, principal.TenantID, allowed, language, includeTodos)
	summaries := make(map[string]projectSummaryDTO, len(allowed))
	for _, p := range allowed {
		summaries[p.ID] = buildProjectSummaryDTO(ctx, &localDeps, principal.TenantID, p, inputs[p.ID], includeTodos)
	}
	writeJSON(w, http.StatusOK, map[string]any{"summaries": summaries})
}

type summaryProjectInputs struct {
	jobsOK    bool
	narJobs   []*pipeline.Job
	scriptsOK bool
	scripts   []*narration.Revision
	drafts    *int
	artsOK    bool
	arts      []*artifact.Artifact
}

type scriptsBatchLister interface {
	ListSummaryByProjects(ctx context.Context, tenantID string, revisionsByProject map[string]int, language string) (map[string][]*narration.Revision, error)
}

type draftsBatchCounter interface {
	CountDraftSegmentsByProjectIDs(ctx context.Context, tenantID string, projectIDs []string) (map[string]int, error)
}

type artifactsBatchLister interface {
	ListByProjectIDs(ctx context.Context, tenantID string, projectIDs []string) ([]*artifact.Artifact, error)
}

func prefetchProjectSummaryInputs(ctx context.Context, d *projectSummaryDeps, tenantID string, projects []*project.Project, language string, includeTodos bool) map[string]summaryProjectInputs {
	pids := make([]string, 0, len(projects))
	revByPID := make(map[string]int, len(projects))
	inputs := make(map[string]summaryProjectInputs, len(projects))
	for _, p := range projects {
		pids = append(pids, p.ID)
		revByPID[p.ID] = int(p.CurrentRevision)
		inputs[p.ID] = summaryProjectInputs{}
	}

	// 1. 成功任务：批量预热并回填缓存（parse + narration 两类），再逐项目从缓存取 narration 列表（命中零 SQL）。
	if d.jobs != nil {
		jc, _ := d.jobs.(*requestJobCache)
		if jc != nil {
			_, _ = jc.listSucceededByKinds(ctx, tenantID, pids, []pipeline.JobKind{pipeline.KindNarration, pipeline.KindParse})
		}
		for pid, in := range inputs {
			nar, err := d.jobs.ListSucceededByKind(ctx, tenantID, pid, pipeline.KindNarration)
			in.jobsOK = err == nil
			if err == nil {
				in.narJobs = nar
			}
			inputs[pid] = in
		}
	}

	// 2. 讲稿列表：优先集合 SQL 一次查全部项目（含分段），失败或不支持时回退逐项目查询。
	if d.scripts != nil {
		loadedBatch := false
		if b, ok := d.scripts.(scriptsBatchLister); ok {
			if m, err := b.ListSummaryByProjects(ctx, tenantID, revByPID, language); err == nil {
				loadedBatch = true
				for pid, in := range inputs {
					list := m[pid]
					if list == nil {
						list = []*narration.Revision{}
					}
					in.scriptsOK = true
					in.scripts = list
					inputs[pid] = in
				}
			}
		}
		if !loadedBatch {
			for _, p := range projects {
				list, err := d.scripts.ListByProject(ctx, tenantID, p.ID, int(p.CurrentRevision), language)
				in := inputs[p.ID]
				in.scriptsOK = err == nil
				if err == nil {
					in.scripts = list
				}
				inputs[p.ID] = in
			}
		}
	}

	// 3. draft 计数（仅 includeTodos）。
	if includeTodos && d.scripts != nil {
		loadedBatch := false
		if b, ok := d.scripts.(draftsBatchCounter); ok {
			if m, err := b.CountDraftSegmentsByProjectIDs(ctx, tenantID, pids); err == nil {
				loadedBatch = true
				for pid, in := range inputs {
					n := m[pid]
					in.drafts = &n
					inputs[pid] = in
				}
			}
		}
		if !loadedBatch {
			for pid, in := range inputs {
				if n, err := d.scripts.CountDraftSegments(ctx, tenantID, pid); err == nil {
					nCopy := n
					in.drafts = &nCopy
					inputs[pid] = in
				}
			}
		}
	}

	// 4. 成品列表：优先一次集合查询后按项目分组（保留倒序），回退逐项目查询。
	if d.artifacts != nil {
		loadedBatch := false
		if b, ok := d.artifacts.(artifactsBatchLister); ok {
			if all, err := b.ListByProjectIDs(ctx, tenantID, pids); err == nil {
				loadedBatch = true
				byPID := make(map[string][]*artifact.Artifact, len(projects))
				for _, pid := range pids {
					byPID[pid] = []*artifact.Artifact{}
				}
				for _, a := range all {
					if a == nil {
						continue
					}
					if _, ok := byPID[a.ProjectID]; ok {
						byPID[a.ProjectID] = append(byPID[a.ProjectID], a)
					}
				}
				for pid, in := range inputs {
					in.artsOK = true
					in.arts = byPID[pid]
					inputs[pid] = in
				}
			}
		}
		if !loadedBatch {
			for pid, in := range inputs {
				arts, err := d.artifacts.ListByProject(ctx, tenantID, pid)
				in.artsOK = err == nil
				if err == nil {
					in.arts = arts
				}
				inputs[pid] = in
			}
		}
	}
	return inputs
}

func buildProjectSummaryDTO(ctx context.Context, d *projectSummaryDeps, tenantID string, p *project.Project, in summaryProjectInputs, includeTodos bool) projectSummaryDTO {
	pid := p.ID
	revNo := int(p.CurrentRevision)
	dto := projectSummaryDTO{VoiceStatus: "unknown"}

	manifest := loadSummaryPageManifest(ctx, d.jobs, d.objects, tenantID, pid, revNo)
	pageIDs := map[string]struct{}{}
	if manifest != nil && manifest.Renderer != app.RendererUnavailable {
		for _, pg := range manifest.Pages {
			if pg.SlideID != "" {
				pageIDs[pg.SlideID] = struct{}{}
			}
		}
		if len(manifest.Pages) > 0 {
			n := len(manifest.Pages)
			dto.SlideCount = &n
		}
		for _, pg := range manifest.Pages {
			if pg.Key == "" {
				continue
			}
			dto.CoverURL = signPageThumbnailURL(ctx, d.objects, tenantID, pg.Key)
			break
		}
	}
	if dto.SlideCount == nil && revNo > 0 {
		if rv, err := d.projects.GetSourceRevision(ctx, tenantID, pid, revNo); err == nil && rv != nil && rv.PageCount > 0 {
			n := rv.PageCount
			dto.SlideCount = &n
		}
	}

	scriptBySlide := map[string]*narration.Revision{}
	if in.scriptsOK {
		for _, s := range in.scripts {
			if s == nil {
				continue
			}
			scriptBySlide[s.SlideID] = s
		}
		count := 0
		for _, s := range in.scripts {
			if s != nil && len(s.Segments) > 0 {
				count++
			}
		}
		dto.ScriptSlides = &count
		if includeTodos {
			staleCount := 0
			for _, s := range in.scripts {
				if s != nil && s.AudioRevision < s.Revision {
					staleCount++
				}
			}
			dto.StaleSegments = &staleCount
			if in.drafts != nil {
				d := *in.drafts
				dto.DraftSegments = &d
			}
		}
	}

	if d.jobs != nil && in.jobsOK {
		dto.VoiceKnown = true
		voiced := map[string]int64{}
		for _, job := range in.narJobs {
			if job == nil {
				continue
			}
			var snap app.NarrationSnapshot
			if err := json.Unmarshal([]byte(job.InputSnapshot), &snap); err != nil {
				continue
			}
			if snap.RevisionNo != revNo {
				continue
			}
			for _, slide := range snap.Slides {
				if slide.SlideID == "" {
					continue
				}
				if slide.ScriptRevision > voiced[slide.SlideID] {
					voiced[slide.SlideID] = slide.ScriptRevision
				}
			}
		}
		voicedPages, stalePages := 0, 0
		for slideID := range pageIDs {
			scriptRev, ok := voiced[slideID]
			if !ok {
				continue
			}
			voicedPages++
			if cur := scriptBySlide[slideID]; cur != nil && cur.Revision > scriptRev {
				stalePages++
			}
		}
		dto.VoicedPages = &voicedPages
		dto.VoiceStatus = classifyVoiceStatus(dto.SlideCount, voicedPages, stalePages)
	}

	if d.artifacts != nil && in.artsOK {
		dto.HasExport = len(in.arts) > 0
		var firstAny, firstMP4 *artifact.Artifact
		for _, a := range in.arts {
			if a == nil {
				continue
			}
			if string(a.Format) == "mp4" {
				dto.HasMP4 = true
			}
			if a.ObjectKey == "" {
				continue
			}
			if firstAny == nil {
				firstAny = a
			}
			if string(a.Format) == "mp4" && firstMP4 == nil {
				firstMP4 = a
			}
		}
		pick := firstMP4
		if pick == nil {
			pick = firstAny
		}
		if pick != nil {
			dto.Downloadable = &projectSummaryDownloadable{ID: pick.ID, Format: string(pick.Format)}
		}
	}
	return dto
}

// classifyVoiceStatus 与 editorRevisionVoiceStatus 的判定分支保持同一口径。
func classifyVoiceStatus(slideCount *int, voicedPages, stalePages int) string {
	switch {
	case voicedPages == 0:
		return "not_voiced"
	case slideCount == nil || *slideCount == 0 || voicedPages < *slideCount:
		return "partial"
	case stalePages > 0:
		return "stale"
	default:
		return "complete"
	}
}

func loadSummaryPageManifest(ctx context.Context, jobs JobStore, objects objectstore.ObjectStore, tenantID, pid string, revNo int) *app.PageManifest {
	if objects == nil || revNo <= 0 {
		return nil
	}
	if jobs != nil {
		if job, err := parseJobForRevision(ctx, jobs, tenantID, pid, revNo); err == nil && job != nil {
			if ref, rerr := jobs.StepResultRef(tenant.WithContext(ctx, tenantID), job.ID, "pages"); rerr == nil && ref != "" {
				if m, err := loadPageManifest(ctx, objects, tenantID, ref); err == nil && m != nil {
					return m
				}
			}
		}
	}
	// 任务行或步骤被保留清理后，回退约定路径上的 pages.json（与 editorSlideRender 回退同键）。
	key := objectstore.ObjectKey{
		TenantID: tenantID, ProjectID: pid, Revision: srcRevString(revNo),
		AssetType: "render", AssetID: "pages", Ext: "json",
	}
	if m, err := loadPageManifest(ctx, objects, tenantID, key.String()); err == nil {
		return m
	}
	return nil
}

func signPageThumbnailURL(ctx context.Context, objects objectstore.ObjectStore, tenantID, rawPNGKey string) *string {
	if objects == nil {
		return nil
	}
	pngKey, err := objectstore.Parse(rawPNGKey)
	if err != nil || pngKey.EnsureTenant(tenantID) != nil {
		return nil
	}
	thumbKey := pngKey
	thumbKey.AssetID = pngKey.AssetID + "-thumb640"
	thumbKey.Ext = "jpg"

	if rc, _, gerr := objects.Get(ctx, thumbKey); gerr == nil {
		_ = rc.Close()
		return signSummaryObjectURL(ctx, objects, thumbKey)
	}
	if rawRC, _, gerr := objects.Get(ctx, pngKey); gerr == nil {
		raw, rerr := io.ReadAll(io.LimitReader(rawRC, 64<<20))
		_ = rawRC.Close()
		if rerr == nil {
			if img, _, derr := image.Decode(bytes.NewReader(raw)); derr == nil {
				if jpg, eerr := imageutil.EncodeJPEG(img, 640, 80); eerr == nil {
					if perr := objects.Put(ctx, thumbKey, bytes.NewReader(jpg), objectstore.ObjectMeta{ContentType: "image/jpeg", Size: int64(len(jpg))}); perr == nil {
						if u := signSummaryObjectURL(ctx, objects, thumbKey); u != nil {
							return u
						}
					}
				}
			}
		}
	}
	// 缩略图生成失败时回退原页图签名 URL，封面仍可显示。
	return signSummaryObjectURL(ctx, objects, pngKey)
}

func signSummaryObjectURL(ctx context.Context, objects objectstore.ObjectStore, key objectstore.ObjectKey) *string {
	signed, err := objects.SignedURL(ctx, key, objectstore.OpRead, 15*time.Minute)
	if err != nil {
		return nil
	}
	u := signed
	if parser, ok := objects.(signedURLParser); ok && parser != nil {
		u = rewriteLocalSignedURL(parser, signed)
	}
	return &u
}
