package app

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/integrations/render"
	"github.com/F31/ppts/internal/project"
)

// capturingReader 记录 ParseHandler 交给解析器的原始包字节。
type capturingReader struct {
	doc  *project.Document
	seen []byte
}

func (c *capturingReader) Inspect(_ context.Context, r io.ReaderAt, size int64) (*project.Document, error) {
	c.seen = make([]byte, size)
	if _, err := r.ReadAt(c.seen, 0); err != nil && err != io.EOF {
		return nil, err
	}
	return c.doc, nil
}

// capturingRenderer 记录渲染器收到的包字节。
type capturingRenderer struct {
	seen []byte
}

func (c *capturingRenderer) Render(_ context.Context, r io.ReaderAt, size int64, _ render.RenderOptions) (*render.RenderResult, error) {
	c.seen = make([]byte, size)
	if _, err := r.ReadAt(c.seen, 0); err != nil && err != io.EOF {
		return nil, err
	}
	return &render.RenderResult{
		Pages:  []render.PageImage{{Index: 0, Width: 10, Height: 10, PNG: []byte("png-0")}},
		Report: render.RenderReport{Renderer: "stub", PageCount: 1},
	}, nil
}

func hasBackslashEntry(t *testing.T, data []byte) bool {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	for _, f := range zr.File {
		if strings.Contains(f.Name, `\`) {
			return true
		}
	}
	return false
}

// TestParseHandlerNormalizesBackslashZip 锁定：含反斜杠目录条目的 PPTX 在进入解析器与渲染器
// 之前被重写为规范包，而不是把不合规结构原样下传或直接失败。
func TestParseHandlerNormalizesBackslashZip(t *testing.T) {
	ctx := context.Background()
	objects := objectstore.NewLocal(t.TempDir(), nil)
	sourceKey := objectstore.ObjectKey{
		TenantID: "tenant-1", ProjectID: "project-1", Revision: "src", AssetType: "source", AssetID: "deck", Ext: "pptx",
	}
	var dirty bytes.Buffer
	zw := zip.NewWriter(&dirty)
	if _, err := zw.CreateHeader(&zip.FileHeader{Name: `ppt\slides/`, Method: zip.Store}); err != nil {
		t.Fatal(err)
	}
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "ppt/presentation.xml", Method: zip.Deflate})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("<p:presentation/>")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := objects.Put(ctx, sourceKey, bytes.NewReader(dirty.Bytes()), objectstore.ObjectMeta{ContentType: "application/octet-stream"}); err != nil {
		t.Fatal(err)
	}

	reader := &capturingReader{doc: &project.Document{Pages: []*project.Page{{Index: 0, SlideID: "slide-1"}}}}
	renderer := &capturingRenderer{}
	steps := &stepRecorder{}
	handler := NewParseHandler(objects, reader).WithRenderer(renderer).WithSteps(steps)
	if err := handler.Handle(ctx, renderParseJob(t, sourceKey.String())); err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if hasBackslashEntry(t, reader.seen) {
		t.Fatal("parser received a package that still has backslash entries")
	}
	if hasBackslashEntry(t, renderer.seen) {
		t.Fatal("renderer received a package that still has backslash entries")
	}
}
