package app

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/F31/ppts/internal/integrations/llm"
	"github.com/F31/ppts/internal/integrations/objectstore"
)

type cropVision struct {
	reqs []llm.VisualExtractRequest
}

func (c *cropVision) ExtractVisual(_ context.Context, req llm.VisualExtractRequest) ([]llm.VisualAnchor, error) {
	c.reqs = append(c.reqs, req)
	if strings.TrimSpace(req.Region) != "" {
		return []llm.VisualAnchor{{Kind: "visual_text", Raw: "局部架构文字 42%", Confidence: 0.8}}, nil
	}
	return []llm.VisualAnchor{{Kind: "visual_scene", Raw: "整页场景", Confidence: 0.7}}, nil
}

func TestVisualAnchorsCropsPictureShapes(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 400, 225))
	for y := 0; y < 225; y++ {
		for x := 0; x < 400; x++ {
			img.Set(x, y, color.RGBA{R: 30, G: 90, B: 70, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	objects := objectstore.NewLocal(t.TempDir(), nil)
	key := objectstore.ObjectKey{
		TenantID: "tenant-1", ProjectID: "project-1", Revision: "src-01",
		AssetType: "render", AssetID: "page-0001", Ext: "png",
	}
	if err := objects.Put(context.Background(), key, bytes.NewReader(buf.Bytes()), objectstore.ObjectMeta{ContentType: "image/png"}); err != nil {
		t.Fatal(err)
	}
	pg := parsedPage{
		SlideID:        "slide-1",
		SlideWidthEMU:  400,
		SlideHeightEMU: 225,
		Shapes: []parsedShape{
			{ID: "shape-pic", Kind: "picture", Name: "产品架构图", Bounds: &parsedBox{X: 20, Y: 20, Width: 160, Height: 100}},
			{ID: "shape-full", Kind: "picture", Bounds: &parsedBox{X: 0, Y: 0, Width: 400, Height: 225}},
			{ID: "shape-chart", Kind: "chart", Bounds: &parsedBox{X: 10, Y: 10, Width: 120, Height: 80}},
		},
	}
	vision := &cropVision{}
	h := NewScriptDraftHandler(nil, objects).WithVisualExtractor(vision)
	anchors := h.visualAnchors(context.Background(), vision, "tenant-1", "project-1", "zh-CN", pg, map[string]string{"slide-1": key.String()})

	if len(vision.reqs) != 2 {
		t.Fatalf("vision calls = %d, want 2 (full page + one crop)", len(vision.reqs))
	}
	if strings.TrimSpace(vision.reqs[0].Region) != "" {
		t.Fatalf("first call should be full page, got region %q", vision.reqs[0].Region)
	}
	if !strings.Contains(vision.reqs[1].Region, "产品架构图") {
		t.Fatalf("crop region label = %q", vision.reqs[1].Region)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(vision.reqs[1].ImagePNG))
	if err != nil {
		t.Fatalf("crop is not valid png: %v", err)
	}
	if cfg.Width > 200 || cfg.Height > 150 {
		t.Fatalf("crop decoded %dx%d, expected cropped region", cfg.Width, cfg.Height)
	}
	if len(anchors) != 2 || anchors[1].Raw != "局部架构文字 42%" {
		t.Fatalf("anchors = %+v", anchors)
	}
}
