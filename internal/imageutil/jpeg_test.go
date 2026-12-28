package imageutil

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

func TestEncodeJPEGPreservesDimensionsWhenWithinCapAndShrinksWhenLarger(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2000, 1125))
	for y := 0; y < 1125; y += 3 {
		for x := 0; x < 2000; x += 3 {
			img.Set(x, y, color.RGBA{R: uint8(x % 256), G: uint8(y % 256), B: 180, A: 255})
		}
	}
	same, err := EncodeJPEG(img, 2000, 88)
	if err != nil {
		t.Fatal(err)
	}
	sameImg, err := jpeg.Decode(bytes.NewReader(same))
	if err != nil {
		t.Fatal(err)
	}
	if sameImg.Bounds().Dx() != 2000 || sameImg.Bounds().Dy() != 1125 {
		t.Fatalf("expected exact dimensions 2000x1125, got %v", sameImg.Bounds())
	}

	small, err := EncodeJPEG(img, 640, 80)
	if err != nil {
		t.Fatal(err)
	}
	smallImg, _ := jpeg.Decode(bytes.NewReader(small))
	if smallImg.Bounds().Dx() != 640 || smallImg.Bounds().Dy() != 360 {
		t.Fatalf("expected 640x360, got %v", smallImg.Bounds())
	}
	if len(small) >= len(same) {
		t.Fatalf("smaller thumbnail should be smaller bytes: small=%d same=%d", len(small), len(same))
	}
}
