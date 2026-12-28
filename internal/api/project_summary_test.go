package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/artifact"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/narration"
	"github.com/F31/ppts/internal/pipeline"
	"github.com/F31/ppts/internal/project"
)

type summaryProjectStoreStub struct {
	project.ProjectStore
	byID map[string]*project.Project
	revs map[string]*project.SourceRevision
}

func (s *summaryProjectStoreStub) GetProject(_ context.Context, tenantID, _, id string) (*project.Project, error) {
	if p := s.byID[id]; p != nil && p.TenantID == tenantID {
		return p, nil
	}
	return nil, project.ErrProjectNotFound
}

func (s *summaryProjectStoreStub) GetSourceRevision(_ context.Context, _, id string, rev int) (*project.SourceRevision, error) {
	if r := s.revs[id]; r != nil && r.RevisionNo == rev {
		return r, nil
	}
	return nil, project.ErrProjectNotFound
}

type summaryJobsStub struct {
	JobStore
	jobs []*pipeline.Job
	refs map[string]string
}

func (s *summaryJobsStub) ListSucceededByKind(_ context.Context, _, _ string, kind pipeline.JobKind) ([]*pipeline.Job, error) {
	out := []*pipeline.Job{}
	for _, j := range s.jobs {
		if j != nil && j.Kind == kind {
			out = append(out, j)
		}
	}
	return out, nil
}

func (s *summaryJobsStub) StepResultRef(_ context.Context, jobID, _ string) (string, error) {
	return s.refs[jobID], nil
}

type summaryScriptsStub struct {
	narration.Store
	list     []*narration.Revision
	drafts   int
	listRevs []int
}

func (s *summaryScriptsStub) ListByProject(_ context.Context, _, _ string, rev int, _ string) ([]*narration.Revision, error) {
	s.listRevs = append(s.listRevs, rev)
	return s.list, nil
}

func (s *summaryScriptsStub) CountDraftSegments(_ context.Context, _, _ string) (int, error) {
	return s.drafts, nil
}

type summaryArtifactsStub struct {
	artifact.Store
	items []*artifact.Artifact
}

func (s *summaryArtifactsStub) ListByProject(_ context.Context, _, _ string) ([]*artifact.Artifact, error) {
	return s.items, nil
}

type summaryRoleReader struct{ role membership.Role }

func (m summaryRoleReader) GetRole(_ context.Context, _, _ string) (membership.Role, error) {
	return m.role, nil
}
func (m summaryRoleReader) List(_ context.Context, _ string) ([]membership.Member, error) {
	return nil, nil
}

func TestProjectSummaryBatchComputesFieldsAndCachesThumbnail(t *testing.T) {
	const (
		tid = "tenant-summary"
		uid = "user-summary"
		pid = "project-summary-1"
		rev = 2
	)
	ctx := context.Background()
	objects := objectstore.NewLocal(t.TempDir(), []byte("summary-sign-secret-0123456789"))

	pngKey := objectstore.ObjectKey{TenantID: tid, ProjectID: pid, Revision: "src-02", AssetType: "render", AssetID: "page-0001", Ext: "png"}
	img := image.NewRGBA(image.Rect(0, 0, 1200, 675))
	for y := 0; y < 675; y++ {
		for x := 0; x < 1200; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: uint8((x + y) % 256), A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	if err := objects.Put(ctx, pngKey, bytes.NewReader(pngBuf.Bytes()), objectstore.ObjectMeta{ContentType: "image/png", Size: int64(pngBuf.Len())}); err != nil {
		t.Fatal(err)
	}

	manifestKey := objectstore.ObjectKey{TenantID: tid, ProjectID: pid, Revision: "src-02", AssetType: "render", AssetID: "pages-job", Ext: "json"}
	manifestJSON, _ := json.Marshal(app.PageManifest{RevisionNo: rev, Pages: []app.PageEntry{
		{SlideID: "s1", Index: 0, Key: pngKey.String()},
		{SlideID: "s2", Index: 1, Key: ""},
	}})
	if err := objects.Put(ctx, manifestKey, bytes.NewReader(manifestJSON), objectstore.ObjectMeta{ContentType: "application/json"}); err != nil {
		t.Fatal(err)
	}

	parseSnap, _ := json.Marshal(app.ParseSnapshot{RevisionNo: rev})
	narSnap, _ := json.Marshal(app.NarrationSnapshot{RevisionNo: rev, Slides: []app.NarrationSlideSnapshot{
		{SlideID: "s1", ScriptRevision: 1}, {SlideID: "s2", ScriptRevision: 1},
	}})
	jobs := &summaryJobsStub{
		jobs: []*pipeline.Job{
			{ID: "jp1", Kind: pipeline.KindParse, InputSnapshot: string(parseSnap)},
			{ID: "jn1", Kind: pipeline.KindNarration, InputSnapshot: string(narSnap)},
		},
		refs: map[string]string{"jp1": manifestKey.String()},
	}
	scripts := &summaryScriptsStub{
		drafts: 3,
		list: []*narration.Revision{
			{SlideID: "s1", Revision: 2, AudioRevision: 1, Segments: []*narration.Segment{{SegmentID: "a"}}},
			{SlideID: "s2", Revision: 1, AudioRevision: 1, Segments: []*narration.Segment{{SegmentID: "b"}}},
		},
	}
	artifacts := &summaryArtifactsStub{items: []*artifact.Artifact{
		{ID: "art-1", Format: artifact.Format("mp4"), ObjectKey: "obj-key"},
	}}
	projects := &summaryProjectStoreStub{
		byID: map[string]*project.Project{
			pid:         {ID: pid, TenantID: tid, OwnerUser: uid, CurrentRevision: rev},
			"other-prj": {ID: "other-prj", TenantID: "other-tenant", CurrentRevision: 1},
		},
		revs: map[string]*project.SourceRevision{
			pid: {ProjectID: pid, RevisionNo: rev, PageCount: 2},
		},
	}
	deps := &projectSummaryDeps{
		jobs: jobs, objects: objects, scripts: scripts, artifacts: artifacts,
		projects: projects, members: nil,
		auth: func(h http.Handler) http.Handler { return h },
	}
	mux := http.NewServeMux()
	registerProjectSummaryRoutes(mux, deps)

	call := func() map[string]projectSummaryDTO {
		t.Helper()
		ctxReq := context.WithValue(context.Background(), principalKey{}, Principal{TenantID: tid, UserID: uid})
		req := httptest.NewRequest(http.MethodPost, "/projects/summary", strings.NewReader(`{"projectIds":["`+pid+`","other-prj","`+pid+`"],"includeTodos":true}`)).WithContext(ctxReq)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
		}
		var body struct {
			Summaries map[string]projectSummaryDTO `json:"summaries"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body.Summaries
	}

	summaries := call()
	got, ok := summaries[pid]
	if !ok || len(summaries) != 1 {
		t.Fatalf("unexpected summaries map (other-tenant project must be filtered): %+v", summaries)
	}
	if got.VoiceStatus != "stale" || got.VoicedPages == nil || *got.VoicedPages != 2 || got.SlideCount == nil || *got.SlideCount != 2 {
		t.Fatalf("voice summary mismatch: %+v", got)
	}
	if got.ScriptSlides == nil || *got.ScriptSlides != 2 || got.DraftSegments == nil || *got.DraftSegments != 3 || got.StaleSegments == nil || *got.StaleSegments != 1 {
		t.Fatalf("script/todo summary mismatch: %+v", got)
	}
	if !got.HasExport || !got.HasMP4 || got.Downloadable == nil || got.Downloadable.ID != "art-1" {
		t.Fatalf("artifact summary mismatch: %+v", got)
	}
	if got.CoverURL == nil || !strings.Contains(*got.CoverURL, "-thumb640.jpg") {
		t.Fatalf("cover must point to cached JPEG thumbnail, got %v", got.CoverURL)
	}
	for _, r := range scripts.listRevs {
		if r != rev {
			t.Fatalf("scripts queried with revision %d, want only current rev %d", r, rev)
		}
	}
	if len(scripts.listRevs) != 1 {
		t.Fatalf("ListByProject called %d times, want 1", len(scripts.listRevs))
	}

	// 源 PNG 删除后第二次请求仍成功出封面：证明走的是已缓存缩略图；且同时间桶内 URL 稳定一致。
	if err := objects.Delete(ctx, pngKey); err != nil {
		t.Fatal(err)
	}
	second := call()
	if second[pid].CoverURL == nil || *second[pid].CoverURL != *got.CoverURL {
		t.Fatalf("cached thumbnail URL not stable: first=%v second=%v", got.CoverURL, second[pid].CoverURL)
	}

	thumbObjKey, err := objectstore.Parse(pngKey.TenantID + "/" + pid + "/src-02/render/page-0001-thumb640.jpg")
	if err != nil {
		t.Fatal(err)
	}
	trc, _, err := objects.Get(ctx, thumbObjKey)
	if err != nil {
		t.Fatalf("thumbnail object missing: %v", err)
	}
	defer trc.Close()
	timg, err := jpeg.Decode(trc)
	if err != nil {
		t.Fatalf("cached cover is not valid JPEG: %v", err)
	}
	if timg.Bounds().Dx() != 640 || timg.Bounds().Dy() != 360 {
		t.Fatalf("thumbnail dimensions = %v, want 640x360", timg.Bounds())
	}

	// viewer 角色：与旧 draft-count / stale 端点一致不返回待办计数。
	deps.members = summaryRoleReader{role: membership.RoleViewer}
	viewerGot := call()[pid]
	if viewerGot.DraftSegments != nil || viewerGot.StaleSegments != nil {
		t.Fatalf("viewer must not receive draft/stale todos: %+v", viewerGot)
	}
}

func TestClassifyVoiceStatus(t *testing.T) {
	two := 2
	zero := 0
	cases := []struct {
		count         *int
		voiced, stale int
		want          string
	}{
		{&two, 0, 0, "not_voiced"},
		{&two, 1, 0, "partial"},
		{&two, 2, 1, "stale"},
		{&two, 2, 0, "complete"},
		{&zero, 1, 0, "partial"},
		{nil, 1, 0, "partial"},
	}
	for _, tc := range cases {
		if got := classifyVoiceStatus(tc.count, tc.voiced, tc.stale); got != tc.want {
			t.Fatalf("classifyVoiceStatus(%v, %d, %d) = %q, want %q", tc.count, tc.voiced, tc.stale, got, tc.want)
		}
	}
}

func TestSignedObjectReadCacheHeadersAndETag(t *testing.T) {
	ctx := context.Background()
	l := objectstore.NewLocal(t.TempDir(), []byte("object-cache-secret-012345"))
	key := objectstore.ObjectKey{TenantID: "t1", ProjectID: "p1", Revision: "src-01", AssetType: "render", AssetID: "page-0001", Ext: "png"}
	if err := l.Put(ctx, key, strings.NewReader("png-bytes"), objectstore.ObjectMeta{ContentType: "image/png"}); err != nil {
		t.Fatal(err)
	}
	h := &signedObjectHandler{objects: l, parser: l}
	signed, err := l.SignedURL(ctx, key, objectstore.OpRead, 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	httpURL := rewriteLocalSignedURL(l, signed)
	u, err := url.Parse(httpURL)
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, httpURL, nil)
	req.URL.RawQuery = u.RawQuery
	req.SetPathValue("key", key.String())
	h.serve(objectstore.OpRead, rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first read status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "private, max-age=600" || rec.Header().Get("ETag") == "" {
		t.Fatalf("missing cache headers: cache=%q etag=%q", rec.Header().Get("Cache-Control"), rec.Header().Get("ETag"))
	}
	if rec.Body.String() != "png-bytes" {
		t.Fatalf("body=%q", rec.Body.String())
	}

	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, httpURL, nil)
	req2.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	req2.SetPathValue("key", key.String())
	h.serve(objectstore.OpRead, rec2, req2)
	if rec2.Code != http.StatusNotModified {
		t.Fatalf("If-None-Match status=%d, want 304", rec2.Code)
	}
}
