package api

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/integrations/objectstore"
)

func TestSignEditorPagesIssuesPreviewJPEGAndSkipsForeignTenant(t *testing.T) {
	ctx := context.Background()
	objects := objectstore.NewLocal(t.TempDir(), []byte("editor-render-preview-secret-012345"))
	tenantID := "t-editor"
	pngKey := objectstore.ObjectKey{TenantID: tenantID, ProjectID: "p1", Revision: "src-01", AssetType: "render", AssetID: "page-0001", Ext: "png"}

	img := image.NewRGBA(image.Rect(0, 0, 320, 180))
	img.Set(10, 10, color.RGBA{R: 30, G: 120, B: 90, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := objects.Put(ctx, pngKey, bytes.NewReader(buf.Bytes()), objectstore.ObjectMeta{ContentType: "image/png"}); err != nil {
		t.Fatal(err)
	}

	foreignKey := objectstore.ObjectKey{TenantID: "other-tenant", ProjectID: "p1", Revision: "src-01", AssetType: "render", AssetID: "page-0002", Ext: "png"}
	pages := []app.PageEntry{
		{SlideID: "s1", Index: 0, Key: pngKey.String()},
		{SlideID: "s2", Index: 1, Key: foreignKey.String()},
		{SlideID: "s3", Index: 2, Key: "not-a-valid-key"},
	}

	items := signEditorPages(ctx, objects, tenantID, pages)
	if len(items) != 1 || items[0].SlideID != "s1" {
		t.Fatalf("unexpected items: %+v", items)
	}
	item := items[0]
	if item.URL == "" || item.PreviewURL == "" {
		t.Fatalf("expected both URL and PreviewURL: %+v", item)
	}
	if !strings.Contains(item.PreviewURL, "page-0001-preview") || strings.Contains(item.URL, "page-0001-preview") {
		t.Fatalf("preview URL should point at preview key while URL keeps PNG key: %+v", item)
	}

	previewKey := app.PagePreviewKeyForPNG(pngKey)
	rc, _, err := objects.Get(ctx, previewKey)
	if err != nil {
		t.Fatalf("preview object missing in store: %v", err)
	}
	defer rc.Close()
	jpgImg, err := jpeg.Decode(rc)
	if err != nil {
		t.Fatalf("preview object is not valid JPEG: %v", err)
	}
	if jpgImg.Bounds().Dx() != 320 || jpgImg.Bounds().Dy() != 180 {
		t.Fatalf("preview dimensions = %v, want 320x180", jpgImg.Bounds())
	}
}
