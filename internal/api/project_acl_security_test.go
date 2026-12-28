package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	pptsv1 "github.com/F31/ppts/gen/ppts/v1"
	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/artifact"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/media"
	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/pipeline"
)

const (
	aclTenant = "00000000-0000-0000-0000-0000000000aa"
	aclOwner1 = "user-owner-1"
	aclOwner2 = "user-owner-2"
	aclProjA  = "11111111-1111-1111-1111-111111111111"
	aclProjB  = "22222222-2222-2222-2222-222222222222"
	aclJobInA = "job-in-a"
	aclJobInB = "job-in-b"
)

type aclEditorRoleReader struct{}

func (aclEditorRoleReader) GetRole(context.Context, string, string) (membership.Role, error) {
	return membership.RoleEditor, nil
}
func (aclEditorRoleReader) List(context.Context, string) ([]membership.Member, error) {
	return nil, nil
}

type aclJobStoreStub struct {
	jobs map[string]*pipeline.Job
}

func newACLJobStoreStub() *aclJobStoreStub {
	return &aclJobStoreStub{jobs: map[string]*pipeline.Job{
		aclJobInA: {ID: aclJobInA, TenantID: aclTenant, ProjectID: aclProjA, Kind: pipeline.KindNarration, State: pipeline.StateFailed, InputSnapshot: `{"customSources":{"s1":"secret-A"}}`, CreatedAt: time.Unix(100, 0)},
		aclJobInB: {ID: aclJobInB, TenantID: aclTenant, ProjectID: aclProjB, Kind: pipeline.KindNarration, State: pipeline.StateFailed, InputSnapshot: `{"customSources":{"s1":"mine-B"}}`, CreatedAt: time.Unix(200, 0)},
	}}
}

func (s *aclJobStoreStub) Create(_ context.Context, _, projectID, kind, _, snap string, _ time.Time) (*pipeline.Job, error) {
	return &pipeline.Job{ID: "new-job", ProjectID: projectID, Kind: pipeline.JobKind(kind), InputSnapshot: snap, State: pipeline.StateQueued}, nil
}
func (s *aclJobStoreStub) Get(_ context.Context, id, tenantID string) (*pipeline.Job, error) {
	if j, ok := s.jobs[id]; ok && j.TenantID == tenantID {
		return j, nil
	}
	return nil, pipeline.ErrJobNotFound
}
func (s *aclJobStoreStub) List(_ context.Context, tenantID, projectID, _, _ string, _ int) ([]*pipeline.Job, string, error) {
	var out []*pipeline.Job
	for _, j := range s.jobs {
		if j.TenantID == tenantID && (projectID == "" || j.ProjectID == projectID) {
			out = append(out, j)
		}
	}
	return out, "", nil
}
func (s *aclJobStoreStub) ListSucceededByKind(context.Context, string, string, pipeline.JobKind) ([]*pipeline.Job, error) {
	return nil, nil
}
func (s *aclJobStoreStub) LatestSucceededJob(context.Context, string, string, string) (*pipeline.Job, error) {
	return nil, pipeline.ErrNoSucceededJob
}
func (s *aclJobStoreStub) StepResultRef(context.Context, string, string) (string, error) {
	return "", nil
}
func (s *aclJobStoreStub) Cancel(_ context.Context, id, tenantID string) (*pipeline.Job, error) {
	j, err := s.Get(context.Background(), id, tenantID)
	if err != nil {
		return nil, err
	}
	j.State = pipeline.StateCanceled
	return j, nil
}
func (s *aclJobStoreStub) RetryFailed(_ context.Context, id, tenantID string) (*pipeline.Job, error) {
	j, err := s.Get(context.Background(), id, tenantID)
	if err != nil {
		return nil, err
	}
	j.State = pipeline.StateQueued
	return j, nil
}
func (s *aclJobStoreStub) ListPage(ctx context.Context, tenantID string, f pipeline.JobFilter, _ string, _ int) ([]pipeline.JobPageRow, string, error) {
	list, _, err := s.List(ctx, tenantID, f.ProjectID, "", "", 20)
	if err != nil {
		return nil, "", err
	}
	out := make([]pipeline.JobPageRow, 0, len(list))
	for _, j := range list {
		out = append(out, pipeline.JobPageRow{Job: j})
	}
	return out, "", nil
}
func (s *aclJobStoreStub) PhaseCounts(context.Context, string, string) (map[string]int, error) {
	return map[string]int{}, nil
}

func aclPrincipalCtx(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, principalKey{}, Principal{TenantID: aclTenant, UserID: userID})
}

func aclTestProjects() *fakeACLProjectStore {
	ps := newFakeACLProjectStore()
	ps.addProject(aclTenant, aclOwner1, aclProjA, "A 的私有项目")
	ps.addProject(aclTenant, aclOwner2, aclProjB, "B 的项目")
	return ps
}

func TestProjectACLBlocksCrossProjectJobRPCAndREST(t *testing.T) {
	projects := aclTestProjects()
	jobs := newACLJobStoreStub()
	svc := NewJobService(jobs, nil, nil, aclEditorRoleReader{}).WithProjectACL(projects, aclEditorRoleReader{}, nil)
	ctx := aclPrincipalCtx(context.Background(), aclOwner2)

	if _, err := svc.Get(ctx, connect.NewRequest(&pptsv1.GetJobRequest{JobId: aclJobInA})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("cross-project Get code = %v, want NotFound (%v)", connect.CodeOf(err), err)
	}
	if _, err := svc.Get(ctx, connect.NewRequest(&pptsv1.GetJobRequest{JobId: aclJobInB})); err != nil {
		t.Fatalf("own project Get failed: %v", err)
	}
	listResp, err := svc.List(ctx, connect.NewRequest(&pptsv1.ListJobsRequest{}))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	for _, j := range listResp.Msg.Jobs {
		if j.ProjectId == aclProjA {
			t.Fatalf("List leaked private project job: %+v", j)
		}
	}
	if _, err := svc.Cancel(ctx, connect.NewRequest(&pptsv1.CancelJobRequest{JobId: aclJobInA})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("cross-project Cancel code = %v, want NotFound", connect.CodeOf(err))
	}
	if jobs.jobs[aclJobInA].State != pipeline.StateFailed {
		t.Fatalf("cross-project Cancel mutated job state to %v", jobs.jobs[aclJobInA].State)
	}
	if _, err := svc.RetryFailed(ctx, connect.NewRequest(&pptsv1.RetryFailedRequest{JobId: aclJobInA})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("cross-project Retry code = %v, want NotFound", connect.CodeOf(err))
	}

	acl := projectACLCfg{projects: projects, members: aclEditorRoleReader{}}
	mux := http.NewServeMux()
	registerJobDetailRoutes(mux, jobs, nil, identityAuth, acl)
	registerJobListRoutes(mux, jobs, identityAuth, acl)
	for _, path := range []string{"/jobs/" + aclJobInA + "/detail", "/jobs/page?projectId=" + aclProjA} {
		req := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want 404 (%s)", path, rec.Code, rec.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/jobs/page", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var pageBody struct {
		Jobs []map[string]any `json:"jobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &pageBody); err != nil {
		t.Fatalf("decode jobs/page: %v (%s)", err, rec.Body.String())
	}
	for _, item := range pageBody.Jobs {
		if item["projectId"] == aclProjA {
			t.Fatalf("/jobs/page leaked private project: %v", item)
		}
	}
	req = httptest.NewRequest(http.MethodGet, "/jobs/summary?ids="+aclJobInA+","+aclJobInB, nil).WithContext(ctx)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	var sumBody struct {
		Jobs map[string]any `json:"jobs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sumBody); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if _, ok := sumBody.Jobs[aclJobInA]; ok {
		t.Fatalf("summary leaked job from private project A: %v", sumBody.Jobs)
	}
}

func TestProjectACLBlocksCrossProjectManifestAndExport(t *testing.T) {
	projects := aclTestProjects()
	ctx := aclPrincipalCtx(context.Background(), aclOwner2)
	objects := objectstore.NewLocal(t.TempDir(), []byte("acl-test-secret"))

	mkBundle := func(proj, slide string) (tl, srt, vtt, page, audio string) {
		timeline, err := media.BuildTimeline([]media.SlideInput{{
			SlideID: slide, Segments: []media.SegmentInput{{SegmentID: "seg-1", DisplayText: "x", AudioKey: objectstore.ObjectKey{TenantID: aclTenant, ProjectID: proj, Revision: "r", AssetType: "audio", AssetID: "a", Ext: "wav"}.String(), DurationMS: 100}},
		}}, media.Timing{})
		if err != nil {
			t.Fatal(err)
		}
		audio = timeline.Slides[0].Segments[0].AudioKey
		key := func(assetType, id, ext string) string {
			return objectstore.ObjectKey{TenantID: aclTenant, ProjectID: proj, Revision: "n", AssetType: assetType, AssetID: id, Ext: ext}.String()
		}
		tl, srt, vtt, page = key("timeline", "tl", "json"), key("subtitle", "s", "srt"), key("subtitle", "v", "vtt"), key("render", slide, "png")
		for k, body := range map[string][]byte{srt: []byte("srt"), vtt: []byte("vtt"), page: []byte("png"), audio: []byte("wav")} {
			ok, _ := objectstore.Parse(k)
			if err := objects.Put(context.Background(), ok, bytes.NewReader(body), objectstore.ObjectMeta{ContentType: "application/octet-stream"}); err != nil {
				t.Fatal(err)
			}
		}
		b, _ := json.Marshal(app.TimelineAsset{Timeline: timeline, SRTKey: srt, VTTKey: vtt})
		ok, _ := objectstore.Parse(tl)
		if err := objects.Put(context.Background(), ok, bytes.NewReader(b), objectstore.ObjectMeta{ContentType: "application/json"}); err != nil {
			t.Fatal(err)
		}
		return
	}
	tlA, _, _, _, _ := mkBundle(aclProjA, "s1")
	tlB, _, _, _, _ := mkBundle(aclProjB, "s1")
	pageB := objectstore.ObjectKey{TenantID: aclTenant, ProjectID: aclProjB, Revision: "n", AssetType: "render", AssetID: "s1", Ext: "png"}.String()

	playback := NewPlaybackService(nil, objects).WithProjectACL(projects, aclEditorRoleReader{}, nil)
	if _, err := playback.GetManifest(ctx, connect.NewRequest(&pptsv1.GetPlaybackManifestRequest{ProjectId: aclProjB, TimelineKey: tlB, TtlSeconds: 60})); err != nil {
		t.Fatalf("owner GetManifest on own project failed: %v", err)
	}
	if _, err := playback.GetManifest(ctx, connect.NewRequest(&pptsv1.GetPlaybackManifestRequest{ProjectId: aclProjA, TimelineKey: tlA, TtlSeconds: 60})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("GetManifest on A code = %v, want NotFound", connect.CodeOf(err))
	}
	if _, err := playback.GetManifest(ctx, connect.NewRequest(&pptsv1.GetPlaybackManifestRequest{ProjectId: aclProjB, TimelineKey: tlA, TtlSeconds: 60})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("mismatched timeline_key code = %v, want InvalidArgument", connect.CodeOf(err))
	}
	if _, err := playback.GetManifest(ctx, connect.NewRequest(&pptsv1.GetPlaybackManifestRequest{ProjectId: aclProjB, TimelineKey: tlB, PagePngKeys: []string{pageB}, TtlSeconds: 60})); err != nil {
		t.Fatalf("page key belonging to B should pass: %v", err)
	}
	pageAKey := objectstore.ObjectKey{TenantID: aclTenant, ProjectID: aclProjA, Revision: "render", AssetType: "render", AssetID: "s1", Ext: "png"}.String()
	mkPageInA(objects, pageAKey)
	if _, err := playback.GetManifest(ctx, connect.NewRequest(&pptsv1.GetPlaybackManifestRequest{ProjectId: aclProjB, TimelineKey: tlB, PagePngKeys: []string{pageAKey}, TtlSeconds: 60})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("cross-project page_png_keys code = %v, want InvalidArgument", connect.CodeOf(err))
	}

	artKey := objectstore.ObjectKey{TenantID: aclTenant, ProjectID: aclProjA, Revision: "exp", AssetType: "artifact", AssetID: "art-a", Ext: "mp4"}.String()
	artStore := &fakeArtifactStore{artifact: &artifact.Artifact{ID: "art-a", ProjectID: aclProjA, TenantID: aclTenant, ObjectKey: artKey}}
	expSvc := NewExportService(nil, artStore, objects, aclEditorRoleReader{}, nil, nil).WithProjectACL(projects)
	if _, err := expSvc.GetArtifact(ctx, connect.NewRequest(&pptsv1.GetArtifactRequest{ArtifactId: "art-a"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("cross-project GetArtifact code = %v, want NotFound", connect.CodeOf(err))
	}
	if _, err := expSvc.CreateDownload(ctx, connect.NewRequest(&pptsv1.CreateDownloadRequest{ArtifactId: "art-a", TtlSeconds: 60})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("cross-project CreateDownload code = %v, want NotFound", connect.CodeOf(err))
	}
}

func mkPageInA(objects objectstore.ObjectStore, raw string) {
	k, _ := objectstore.Parse(raw)
	_ = objects.Put(context.Background(), k, bytes.NewReader([]byte("png")), objectstore.ObjectMeta{ContentType: "image/png"})
}
