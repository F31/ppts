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
// 只读取页清单 PageManifest（而非逐版本完整解析文档 loadProjectDocuments），讲稿只查当前源版本一次，
// 封面按需生成并缓存 640px JPEG 缩略图，避免卡片直接下载 MB 级整页 PNG。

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
	if err := requireRole(r.Context(), d.members, membership.RoleViewer); err != nil {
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
	editorOK := requireRole(r.Context(), d.members, membership.RoleEditor) == nil
	includeTodos := body.IncludeTodos && editorOK
	language := requestLanguage(r.Header)

	seen := make(map[string]struct{}, len(body.ProjectIDs))
	summaries := make(map[string]projectSummaryDTO, len(body.ProjectIDs))
	for _, rawID := range body.ProjectIDs {
		pid := strings.TrimSpace(rawID)
		if pid == "" {
			continue
		}
		if _, dup := seen[pid]; dup {
			continue
		}
		seen[pid] = struct{}{}
		p, override, err := resolveProject(r.Context(), d.projects, d.members, principal.TenantID, principal.UserID, pid)
		if err != nil || p == nil {
			// 不可访问的项目不出现在摘要结果中（与原逐接口 404 后前端降级为空摘要一致，且不泄露存在性）。
			continue
		}
		if override {
			recordAdminOverride(r.Context(), d.recorder, "project.admin_override_access", pid, map[string]any{"surface": "project_summary"})
		}
		summaries[pid] = summarizeProjectForCard(r.Context(), d, principal.TenantID, p, language, includeTodos)
	}
	writeJSON(w, http.StatusOK, map[string]any{"summaries": summaries})
}

func summarizeProjectForCard(ctx context.Context, d *projectSummaryDeps, tenantID string, p *project.Project, language string, includeTodos bool) projectSummaryDTO {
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
	if d.scripts != nil && revNo > 0 {
		if list, err := d.scripts.ListByProject(ctx, tenantID, pid, revNo, language); err == nil {
			for _, s := range list {
				if s == nil {
					continue
				}
				scriptBySlide[s.SlideID] = s
			}
			count := 0
			for _, s := range list {
				if s != nil && len(s.Segments) > 0 {
					count++
				}
			}
			dto.ScriptSlides = &count
			if includeTodos {
				staleCount := 0
				for _, s := range list {
					if s != nil && s.AudioRevision < s.Revision {
						staleCount++
					}
				}
				dto.StaleSegments = &staleCount
				if drafts, derr := d.scripts.CountDraftSegments(ctx, tenantID, pid); derr == nil {
					dto.DraftSegments = &drafts
				}
			}
		}
	}

	if d.jobs != nil {
		if narrationJobs, err := d.jobs.ListSucceededByKind(ctx, tenantID, pid, pipeline.KindNarration); err == nil {
			dto.VoiceKnown = true
			voiced := map[string]int64{}
			for _, job := range narrationJobs {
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
	}

	if d.artifacts != nil {
		if arts, err := d.artifacts.ListByProject(ctx, tenantID, pid); err == nil {
			dto.HasExport = len(arts) > 0
			var firstAny, firstMP4 *artifact.Artifact
			for _, a := range arts {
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
