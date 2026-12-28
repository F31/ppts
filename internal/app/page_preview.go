package app

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"io"

	"github.com/F31/ppts/internal/imageutil"
	"github.com/F31/ppts/internal/integrations/objectstore"
)

// 页图 Web 预览：与原 PNG 相同的像素尺寸（线上页图宽 2000px，maxWidth 取 2000 不缩放），
// 编码为 JPEG q88——保留原像素坐标系（focus / lookcrop 零偏移），同时把体积压到原 PNG 的约 10%~20%。
// 键名由原 PNG 键确定性派生，新解析由 worker 预生成，历史版本首次播放时懒生成并落对象缓存。
const (
	pagePreviewMaxWidth = 2000
	pagePreviewQuality  = 88
	pagePreviewSuffix   = "-preview"
)

// PagePreviewKeyForPNG 由原页图 PNG 键派生预览 JPEG 键（同目录同 AssetID 加 -preview 后缀）。
func PagePreviewKeyForPNG(pngKey objectstore.ObjectKey) objectstore.ObjectKey {
	k := pngKey
	k.AssetID += pagePreviewSuffix
	k.Ext = "jpg"
	return k
}

// WritePagePreview 从 PNG 字节编码预览 JPEG 并写入对象存储缓存。
func WritePagePreview(ctx context.Context, objects objectstore.ObjectStore, pngKey objectstore.ObjectKey, pngBytes []byte) (objectstore.ObjectKey, error) {
	if objects == nil || len(pngBytes) == 0 {
		return objectstore.ObjectKey{}, errors.New("empty page png for preview")
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return objectstore.ObjectKey{}, err
	}
	jpg, err := imageutil.EncodeJPEG(img, pagePreviewMaxWidth, pagePreviewQuality)
	if err != nil {
		return objectstore.ObjectKey{}, err
	}
	previewKey := PagePreviewKeyForPNG(pngKey)
	if err := objects.Put(ctx, previewKey, bytes.NewReader(jpg), objectstore.ObjectMeta{
		ContentType: "image/jpeg", ContentHash: hashBytes(jpg), Size: int64(len(jpg)),
	}); err != nil {
		return objectstore.ObjectKey{}, err
	}
	return previewKey, nil
}

// EnsurePagePreview 返回已缓存的预览图键；缺失时从源 PNG 懒生成并缓存（写失败返回错误由调用方回退原图）。
func EnsurePagePreview(ctx context.Context, objects objectstore.ObjectStore, pngKey objectstore.ObjectKey) (objectstore.ObjectKey, error) {
	if objects == nil {
		return objectstore.ObjectKey{}, errors.New("objects store is nil")
	}
	previewKey := PagePreviewKeyForPNG(pngKey)
	if _, err := objectstore.StatObject(ctx, objects, previewKey); err == nil {
		return previewKey, nil
	}
	rc, _, err := objects.Get(ctx, pngKey)
	if err != nil {
		return objectstore.ObjectKey{}, err
	}
	raw, rerr := io.ReadAll(io.LimitReader(rc, 64<<20))
	_ = rc.Close()
	if rerr != nil {
		return objectstore.ObjectKey{}, rerr
	}
	return WritePagePreview(ctx, objects, pngKey, raw)
}
