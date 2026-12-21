package app

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/pipeline"
	"github.com/F31/ppts/internal/project"
)

func putParseSource(t *testing.T, payload []byte) (*objectstore.LocalFS, objectstore.ObjectKey) {
	t.Helper()
	objects := objectstore.NewLocal(t.TempDir(), nil)
	key := objectstore.ObjectKey{
		TenantID: "tenant-1", ProjectID: "project-1", Revision: "src", AssetType: "source", AssetID: "deck", Ext: "pptx",
	}
	if err := objects.Put(context.Background(), key, bytes.NewReader(payload), objectstore.ObjectMeta{ContentType: "application/octet-stream"}); err != nil {
		t.Fatal(err)
	}
	return objects, key
}

func parseJobWithFilename(t *testing.T, sourceKey, filename string) *pipeline.Job {
	t.Helper()
	job := renderParseJob(t, sourceKey)
	var snap ParseSnapshot
	if err := json.Unmarshal([]byte(job.InputSnapshot), &snap); err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	snap.Filename = filename
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("snapshot marshal: %v", err)
	}
	job.InputSnapshot = string(raw)
	return job
}

// TestParseHandlerReturnsClassifiedError 锁定解析失败时错误原因码能一路带到
// JobError（TryMarshalJobError），而不是被压成笼统的 "internal"。
func TestParseHandlerReturnsClassifiedError(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		payload  []byte
		wantCode string
		sentinel error
	}{
		{
			name: "not zip", filename: "demo.pptx",
			payload: []byte("this is not a pptx package"), wantCode: project.CodeNotZip, sentinel: project.ErrUnsupportedFormat,
		},
		{
			name: "lock file", filename: "~$年度汇报.pptx",
			payload: []byte("lock placeholder"), wantCode: project.CodeLockFile, sentinel: project.ErrUnsupportedFormat,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			objects, key := putParseSource(t, tc.payload)
			handler := NewParseHandler(objects, project.NewGoPPTXReader(project.Limits{}))
			err := handler.Handle(ctx, parseJobWithFilename(t, key.String(), tc.filename))
			if err == nil {
				t.Fatal("Handle succeeded, want classified error")
			}
			if !errors.Is(err, tc.sentinel) {
				t.Fatalf("errors.Is(%v, %v) = false", err, tc.sentinel)
			}
			var je pipeline.JobError
			if uerr := json.Unmarshal(pipeline.TryMarshalJobError(err), &je); uerr != nil {
				t.Fatalf("unmarshal job error: %v", uerr)
			}
			if je.Code != tc.wantCode {
				t.Fatalf("JobError.Code = %q, want %q (err=%v)", je.Code, tc.wantCode, err)
			}
		})
	}
}

func TestParseHandlerClassifiesMalformedNormalizedPackage(t *testing.T) {
	ctx := context.Background()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	// 含反斜杠的 ".." 段：规范化后仍越根，必须拒绝并给出 malformed_package 原因码。
	if _, err := zw.CreateHeader(&zip.FileHeader{Name: `ppt\..\..\evil.xml`, Method: zip.Store}); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	objects, key := putParseSource(t, buf.Bytes())
	handler := NewParseHandler(objects, project.NewGoPPTXReader(project.Limits{}))
	err := handler.Handle(ctx, parseJobWithFilename(t, key.String(), "evil.pptx"))
	if err == nil {
		t.Fatal("Handle succeeded, want malformed package error")
	}
	if got := project.ErrorCodeOf(err); got != project.CodeMalformedPackage {
		t.Fatalf("code = %q, want %q (err=%v)", got, project.CodeMalformedPackage, err)
	}
	if !errors.Is(err, project.ErrMalformedPackage) {
		t.Fatalf("errors.Is(err, ErrMalformedPackage) = false (err=%v)", err)
	}
}
