package app

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/F31/ppts/internal/integrations/objectstore"
)

func TestEnsurePagePreviewGeneratesSameSizeJPEGAndReusesCache(t *testing.T) {
	ctx := context.Background()
	objects := objectstore.NewLocal(t.TempDir(), []byte("preview-test-secret-0123"))
	pngKey := objectstore.ObjectKey{TenantID: "t1", ProjectID: "p1", Revision: "src-01", AssetType: "render", AssetID: "page-0001", Ext: "png"}
	img := image.NewRGBA(image.Rect(0, 0, 2000, 1125))
	img.Set(10, 10, color.RGBA{R: 200, G: 30, B: 40, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := objects.Put(ctx, pngKey, bytes.NewReader(buf.Bytes()), objectstore.ObjectMeta{ContentType: "image/png"}); err != nil {
		t.Fatal(err)
	}

	pk, err := EnsurePagePreview(ctx, objects, pngKey)
	if err != nil {
		t.Fatal(err)
	}
	if pk.Ext != "jpg" || pk.AssetID != pngKey.AssetID+pagePreviewSuffix {
		t.Fatalf("unexpected preview key: %v", pk)
	}
	rc, meta, err := objects.Get(ctx, pk)
	if err != nil {
		t.Fatal(err)
	}
	cfg, derr := jpeg.DecodeConfig(rc)
	_ = rc.Close()
	if derr != nil || meta.ContentType != "image/jpeg" {
		t.Fatalf("preview is not valid JPEG: err=%v ct=%q", derr, meta.ContentType)
	}
	if cfg.Width != 2000 || cfg.Height != 1125 {
		t.Fatalf("preview dimensions changed (%dx%d): pixel coordinates must not shift", cfg.Width, cfg.Height)
	}
	// 缓存已就绪时，即使源 PNG 被删也能直接返回缓存预览键。
	if err := objects.Delete(ctx, pngKey); err != nil {
		t.Fatal(err)
	}
	again, err := EnsurePagePreview(ctx, objects, pngKey)
	if err != nil || again != pk {
		t.Fatalf("cached preview must be reused: key=%v err=%v", again, err)
	}
}
