package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	pptsv1 "github.com/F31/ppts/gen/ppts/v1"
	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/media"
	"github.com/F31/ppts/internal/pipeline"
	"github.com/F31/ppts/internal/project"
)

type bootstrapJobsStub struct {
	summaryJobsStub
	listRows []*pipeline.Job
}

func (s *bootstrapJobsStub) List(_ context.Context, _, _, _, _ string, _ int) ([]*pipeline.Job, string, error) {
	return s.listRows, "", nil
}

func (s *bootstrapJobsStub) LatestSucceededJob(_ context.Context, _, _ string, kind string) (*pipeline.Job, error) {
	for _, j := range s.jobs {
		if string(j.Kind) == kind {
			return j, nil
		}
	}
	return nil, pipeline.ErrNoSucceededJob
}

type bootstrapFixture struct {
	tid, pid    string
	objects     *objectstore.LocalFS
	jobs        *bootstrapJobsStub
	projects    *summaryProjectStoreStub
	projectSvc  *ProjectService
	playbackSvc *PlaybackService
	audioWebURL string
	wavKey      objectstore.ObjectKey
}

func newBootstrapFixture(t *testing.T, withDocument bool) *bootstrapFixture {
	t.Helper()
	const (
		tid = "tenant-eb"
		pid = "project-eb-1"
	)
	ctx := context.Background()
	objects := objectstore.NewLocal(t.TempDir(), []byte("eb-sign-secret-0123456789"))
	put := func(key objectstore.ObjectKey, data []byte, contentType string) {
		t.Helper()
		if err := objects.Put(ctx, key, strings.NewReader(string(data)), objectstore.ObjectMeta{ContentType: contentType, Size: int64(len(data))}); err != nil {
			t.Fatalf("put %s: %v", key.String(), err)
		}
	}

	wavKey := objectstore.ObjectKey{TenantID: tid, ProjectID: pid, Revision: "src-01", AssetType: "audio", AssetID: "seg-1", Ext: "wav"}
	put(wavKey, []byte("fake-wav-pcm"), "audio/wav")
	srtKey := objectstore.ObjectKey{TenantID: tid, ProjectID: pid, Revision: "src-01", AssetType: "subtitle", AssetID: "sub", Ext: "srt"}
	vttKey := objectstore.ObjectKey{TenantID: tid, ProjectID: pid, Revision: "src-01", AssetType: "subtitle", AssetID: "sub", Ext: "vtt"}
	put(srtKey, []byte("1\n00:00:00,000 --> 00:00:01,000\nhi\n"), "text/plain")
	put(vttKey, []byte("WEBVTT\n\n00:00:00.000 --> 00:00:01.000\nhi\n"), "text/vtt")

	timelineKey := objectstore.ObjectKey{TenantID: tid, ProjectID: pid, Revision: "src-01", AssetType: "work", AssetID: "timeline", Ext: "json"}
	tl := &media.Timeline{
		SchemaVersion: "1", DurationUS: 1_000_000,
		Slides: []media.SlideCue{{
			SlideID: "s1", StartUS: 0, EndUS: 1_000_000,
			Segments: []media.SegmentCue{{SegmentID: "seg1", AudioKey: wavKey.String(), StartUS: 0, EndUS: 1_000_000}},
		}},
	}
	bundleJSON, _ := json.Marshal(app.TimelineAsset{Timeline: tl, SRTKey: srtKey.String(), VTTKey: vttKey.String()})
	put(timelineKey, bundleJSON, "application/json")

	pngKey := objectstore.ObjectKey{TenantID: tid, ProjectID: pid, Revision: "src-01", AssetType: "render", AssetID: "page-0001", Ext: "png"}
	put(pngKey, []byte("fake-png-bytes"), "image/png")
	pagesManifestKey := objectstore.ObjectKey{TenantID: tid, ProjectID: pid, Revision: "src-01", AssetType: "render", AssetID: "pages-eb", Ext: "json"}
	pagesManifest, _ := json.Marshal(app.PageManifest{RevisionNo: 1, Pages: []app.PageEntry{{SlideID: "s1", Index: 0, Key: pngKey.String()}}})
	put(pagesManifestKey, pagesManifest, "application/json")
	if withDocument {
		docKey := objectstore.DocumentKey(tid, pid, "src-01")
		put(docKey, []byte(`{"pages":[{"index":0,"slideId":"s1","name":"First","notesText":"hello"}]}`), "application/json")
	}

	parseSnap, _ := json.Marshal(app.ParseSnapshot{RevisionNo: 1})
	narSnap, _ := json.Marshal(app.NarrationSnapshot{RevisionNo: 1})
	jobs := &bootstrapJobsStub{
		summaryJobsStub: summaryJobsStub{
			jobs: []*pipeline.Job{
				{ID: "jp-eb", Kind: pipeline.KindParse, InputSnapshot: string(parseSnap)},
				{ID: "jn-eb", Kind: pipeline.KindNarration, InputSnapshot: string(narSnap)},
			},
			refs: map[string]string{"jp-eb": pagesManifestKey.String(), "jn-eb": timelineKey.String()},
		},
	}
	projects := &summaryProjectStoreStub{
		byID: map[string]*project.Project{pid: {ID: pid, TenantID: tid, OwnerUser: "u-eb", CurrentRevision: 1}},
	}
	return &bootstrapFixture{
		tid: tid, pid: pid, objects: objects, jobs: jobs, projects: projects,
		projectSvc:  NewProjectService(projects, objects, nil, nil, nil),
		playbackSvc: NewPlaybackService(jobs, objects).WithProjectACL(projects, nil, nil),
		wavKey:      wavKey,
	}
}

func TestEditorBootstrapAggregatesSlidesRenderAndAACManifest(t *testing.T) {
	f := newBootstrapFixture(t, true)
	deps := &editorBootstrapDeps{
		projectSvc: f.projectSvc, playbackSvc: f.playbackSvc, jobs: f.jobs, objects: f.objects,
		projects: f.projects,
	}
	mux := http.NewServeMux()
	registerEditorBootstrapRoutes(mux, deps, func(h http.Handler) http.Handler { return h })

	req := httptest.NewRequest(http.MethodGet, "/projects/"+f.pid+"/editor-bootstrap", nil).WithContext(
		context.WithValue(context.Background(), principalKey{}, Principal{TenantID: f.tid, UserID: "u-eb"}),
	)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrap status=%d body=%s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=20" {
		t.Fatalf("ready bootstrap Cache-Control = %q, want private, max-age=20", cc)
	}
	var body struct {
		Slides []struct {
			SlideID string `json:"slideId"`
			Title   string `json:"title"`
		} `json:"slides"`
		RevisionNo  int64 `json:"revisionNo"`
		ParseStatus any   `json:"parseStatus"`
		Render      struct {
			Slides []editorSlideRenderItem `json:"slides"`
		} `json:"render"`
		Narration map[string]any  `json:"narration"`
		Manifest  json.RawMessage `json:"manifest"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Slides) != 1 || body.Slides[0].SlideID != "s1" || body.Slides[0].Title != "First" || body.RevisionNo != 1 || body.ParseStatus != nil {
		t.Fatalf("unexpected slides payload: %+v", body)
	}
	if len(body.Render.Slides) != 1 || body.Render.Slides[0].SlideID != "s1" {
		t.Fatalf("unexpected render payload: %+v", body.Render)
	}
	if body.Narration["ready"] != true || len(body.Manifest) == 0 {
		t.Fatalf("expected ready narration manifest, got narration=%v manifestLen=%d", body.Narration, len(body.Manifest))
	}
	var pm pptsv1.PlaybackManifest
	if err := protojson.Unmarshal(body.Manifest, &pm); err != nil {
		t.Fatalf("manifest protojson decode: %v", err)
	}
	for _, r := range pm.Resources {
		if r.Type == pptsv1.PlaybackResourceType_PLAYBACK_RESOURCE_TYPE_AUDIO {
			if !strings.HasPrefix(r.SignedUrl, "/ppts/audio-web/") || r.ContentType != "audio/mp4" {
				t.Fatalf("audio resource not rewritten to AAC URL: %+v", r)
			}
			f.audioWebURL = r.SignedUrl
		}
	}
	if f.audioWebURL == "" {
		t.Fatalf("no audio resource in manifest: %s", string(body.Manifest))
	}

	// 同一清单里的 AAC 能力 URL 直接交给 webAudioHandler 路由：首次转码、二次命中缓存、删源 WAV 仍可播。
	var calls atomic.Int32
	h := newWebAudioHandler(f.objects, f.objects)
	h.transcode = func(_ context.Context, inWav, outM4A string) error {
		calls.Add(1)
		if _, err := os.Stat(inWav); err != nil {
			return err
		}
		return os.WriteFile(outM4A, []byte("AAC-M4A-BYTES"), 0o644)
	}
	amux := http.NewServeMux()
	amux.Handle("GET /ppts/audio-web/{key...}", h)

	getAudio := func(u string) *httptest.ResponseRecorder {
		r := httptest.NewRecorder()
		amux.ServeHTTP(r, httptest.NewRequest(http.MethodGet, u, nil))
		return r
	}
	r1 := getAudio(f.audioWebURL)
	if r1.Code != http.StatusOK || r1.Body.String() != "AAC-M4A-BYTES" || !strings.Contains(r1.Header().Get("Content-Type"), "audio/mp4") {
		t.Fatalf("first audio play status=%d ct=%q body=%q", r1.Code, r1.Header().Get("Content-Type"), r1.Body.String())
	}
	r2 := getAudio(f.audioWebURL)
	if r2.Code != http.StatusOK || calls.Load() != 1 {
		t.Fatalf("second audio play should hit cache: status=%d transcodeCalls=%d", r2.Code, calls.Load())
	}
	if err := f.objects.Delete(context.Background(), f.wavKey); err != nil {
		t.Fatal(err)
	}
	r3 := getAudio(f.audioWebURL)
	if r3.Code != http.StatusOK || r3.Body.String() != "AAC-M4A-BYTES" || calls.Load() != 1 {
		t.Fatalf("cached AAC must play after source WAV deleted: status=%d calls=%d", r3.Code, calls.Load())
	}

	// 坏令牌与非 -aac96 键一律拒绝（不暴露任意对象代理能力）。
	uParsed, err := url.Parse(f.audioWebURL)
	if err != nil {
		t.Fatal(err)
	}
	tokVal := uParsed.Query().Get("token")
	mid := len(tokVal) / 2
	rep := byte('a')
	if tokVal[mid] == 'a' {
		rep = 'b'
	}
	tamperedTok := tokVal[:mid] + string(rep) + tokVal[mid+1:]
	qVals := uParsed.Query()
	qVals.Set("token", tamperedTok)
	uParsed.RawQuery = qVals.Encode()
	if r := getAudio(uParsed.String()); r.Code != http.StatusBadRequest {
		t.Fatalf("tampered token must be 400, got %d", r.Code)
	}
	otherKey := objectstore.ObjectKey{TenantID: f.tid, ProjectID: f.pid, Revision: "src-01", AssetType: "audio", AssetID: "arbitrary", Ext: "m4a"}
	signedOther, _ := f.objects.SignedURL(context.Background(), otherKey, objectstore.OpRead, time.Minute)
	httpOther := strings.Replace(rewriteLocalSignedURL(f.objects, signedOther), "/ppts/object/", "/ppts/audio-web/", 1)
	if r := getAudio(httpOther); r.Code != http.StatusBadRequest {
		t.Fatalf("non-derived m4a key must be 400, got %d", r.Code)
	}
}

func TestEditorBootstrapUnparsedReturnsParseStatusWithout404(t *testing.T) {
	f := newBootstrapFixture(t, false)
	f.jobs.jobs = []*pipeline.Job{} // 无任何 parse 任务 → status "none"
	f.jobs.listRows = nil
	deps := &editorBootstrapDeps{
		projectSvc: f.projectSvc, playbackSvc: f.playbackSvc, jobs: f.jobs, objects: f.objects,
		projects: f.projects,
	}
	mux := http.NewServeMux()
	registerEditorBootstrapRoutes(mux, deps, func(h http.Handler) http.Handler { return h })

	req := httptest.NewRequest(http.MethodGet, "/projects/"+f.pid+"/editor-bootstrap", nil).WithContext(
		context.WithValue(context.Background(), principalKey{}, Principal{TenantID: f.tid, UserID: "u-eb"}),
	)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("unparsed bootstrap must be 200 (no HTTP 404 noise), got %d body=%s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("unparsed bootstrap Cache-Control = %q, want no-store (polling must not hit browser cache)", cc)
	}
	var body struct {
		Slides      any            `json:"slides"`
		ParseStatus map[string]any `json:"parseStatus"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Slides != nil || body.ParseStatus["status"] != "none" {
		t.Fatalf("expected slides=null and parseStatus=none, got %+v", body)
	}
}
