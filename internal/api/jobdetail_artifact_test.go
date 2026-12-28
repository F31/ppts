package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/F31/ppts/internal/pipeline"
)

type jobDetailExportStub struct {
	*aclJobStoreStub
	steps []pipeline.JobStep
}

func (s *jobDetailExportStub) ListSteps(context.Context, string, string) ([]pipeline.JobStep, error) {
	return s.steps, nil
}
func (s *jobDetailExportStub) GetMany(context.Context, string, []string) ([]*pipeline.Job, error) {
	return nil, nil
}

func TestPublicJobDetailExposesSucceededExportArtifactID(t *testing.T) {
	jobs := newACLJobStoreStub()
	jobs.jobs[aclJobInB].Kind = pipeline.KindExport
	jobs.jobs[aclJobInB].State = pipeline.StateSucceeded
	jobs.jobs[aclJobInB].CreatedAt = time.Unix(100, 0)
	stub := &jobDetailExportStub{aclJobStoreStub: jobs, steps: []pipeline.JobStep{
		{StepType: "export", State: pipeline.StepSuccess, ResultRef: "artifact-xyz-1"},
	}}
	mux := http.NewServeMux()
	registerJobDetailRoutes(mux, stub, nil, identityAuth)
	req := httptest.NewRequest(http.MethodGet, "/jobs/"+aclJobInB+"/detail", nil).WithContext(aclPrincipalCtx(context.Background(), aclOwner2))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["artifactId"] != "artifact-xyz-1" || body["state"] != "JOB_STATE_SUCCEEDED" {
		t.Fatalf("body artifactId/state = %v / %v", body["artifactId"], body["state"])
	}
}
