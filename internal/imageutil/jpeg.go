// Package imageutil 提供纯标准库的图片缩放与 JPEG 编码工具（无外部进程/第三方库依赖）。
package imageutil

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"image/jpeg"
)

// EncodeJPEG 用双线性插值把图片缩到最大宽度 maxWidth（不放大），编码为 JPEG。
// maxWidth 大于等于原图宽度时保持原始像素尺寸，调用方若依赖像素坐标（焦点/裁切）不会偏移。
func EncodeJPEG(src image.Image, maxWidth, quality int) ([]byte, error) {
	if src == nil || maxWidth <= 0 || quality <= 0 || quality > 100 {
		return nil, errors.New("invalid jpeg encode parameters")
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("empty source image")
	}
	dstW, dstH := w, h
	if w > maxWidth {
		dstW = maxWidth
		dstH = (h*maxWidth + w/2) / w
		if dstH < 1 {
			dstH = 1
		}
	}

	rgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(rgba, rgba.Bounds(), src, b.Min, draw.Src)
	out := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	for y := 0; y < dstH; y++ {
		sy := (float64(y)+0.5)*float64(h)/float64(dstH) - 0.5
		y0 := int(sy)
		if sy < 0 {
			y0 = 0
		}
		fy := sy - float64(y0)
		y1 := y0 + 1
		if y1 >= h {
			y1 = h - 1
		}
		for x := 0; x < dstW; x++ {
			sx := (float64(x)+0.5)*float64(w)/float64(dstW) - 0.5
			x0 := int(sx)
			if sx < 0 {
				x0 = 0
			}
			fx := sx - float64(x0)
			x1 := x0 + 1
			if x1 >= w {
				x1 = w - 1
			}
			o00 := rgba.PixOffset(x0, y0)
			o10 := rgba.PixOffset(x1, y0)
			o01 := rgba.PixOffset(x0, y1)
			o11 := rgba.PixOffset(x1, y1)
			oo := out.PixOffset(x, y)
			for c := 0; c < 4; c++ {
				top := (1-fx)*float64(rgba.Pix[o00+c]) + fx*float64(rgba.Pix[o10+c])
				bot := (1-fx)*float64(rgba.Pix[o01+c]) + fx*float64(rgba.Pix[o11+c])
				v := int((1-fy)*top + fy*bot + 0.5)
				if v > 255 {
					v = 255
				}
				out.Pix[oo+c] = uint8(v)
			}
		}
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, out, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
