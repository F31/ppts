package api

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"
	pptsv1 "github.com/F31/ppts/gen/ppts/v1"
	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/integrations/objectstore"
)

type manifestTarget struct {
	rawKey    string
	typ       pptsv1.PlaybackResourceType
	slideID   string
	segmentID string
}

// buildSignedManifestResources 按清单顺序并发（上限 8）做元数据 Stat 与签名，再按原索引写回。
// 结果顺序与串行实现完全一致；任一失败返回结构化错误且不返回半份签名清单。
func buildSignedManifestResources(ctx context.Context, objects objectstore.ObjectStore, parser signedURLParser, tenantID, timelineKey string, bundle *app.TimelineAsset, pagePNGKeys []string, ttl time.Duration) ([]*pptsv1.PlaybackResource, error) {
	if len(pagePNGKeys) > len(bundle.Timeline.Slides) {
		return nil, manifestSignError(errors.New("page_png_keys count exceeds slides"))
	}
	specs := make([]manifestTarget, 0, 2+len(pagePNGKeys)+len(bundle.Timeline.Slides))
	specs = append(specs,
		manifestTarget{rawKey: timelineKey, typ: pptsv1.PlaybackResourceType_PLAYBACK_RESOURCE_TYPE_TIMELINE},
		manifestTarget{rawKey: bundle.SRTKey, typ: pptsv1.PlaybackResourceType_PLAYBACK_RESOURCE_TYPE_SUBTITLE_SRT},
		manifestTarget{rawKey: bundle.VTTKey, typ: pptsv1.PlaybackResourceType_PLAYBACK_RESOURCE_TYPE_SUBTITLE_VTT},
	)
	for i, rawKey := range pagePNGKeys {
		if rawKey == "" {
			continue
		}
		specs = append(specs, manifestTarget{rawKey: rawKey, typ: pptsv1.PlaybackResourceType_PLAYBACK_RESOURCE_TYPE_PAGE_PNG, slideID: bundle.Timeline.Slides[i].SlideID})
	}
	seenAudio := map[string]struct{}{}
	for _, slide := range bundle.Timeline.Slides {
		for _, segment := range slide.Segments {
			if _, ok := seenAudio[segment.AudioKey]; ok {
				continue
			}
			seenAudio[segment.AudioKey] = struct{}{}
			specs = append(specs, manifestTarget{rawKey: segment.AudioKey, typ: pptsv1.PlaybackResourceType_PLAYBACK_RESOURCE_TYPE_AUDIO, slideID: slide.SlideID, segmentID: segment.SegmentID})
		}
	}
	if len(specs) == 0 {
		return []*pptsv1.PlaybackResource{}, nil
	}
	out := make([]*pptsv1.PlaybackResource, len(specs))
	errs := make([]error, len(specs))
	workers := 8
	if len(specs) < workers {
		workers = len(specs)
	}
	jobs := make(chan int, len(specs))
	for i := range specs {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := range jobs {
				sp := specs[i]
				key, meta, err := statTenantObject(ctx, objects, tenantID, sp.rawKey)
				if err != nil {
					errs[i] = err
					continue
				}
				// 浏览器 <audio> 播放优先下发 64k AAC 能力 URL（原 WAV key 保留给导出）；失败回退原 WAV。
				if sp.typ == pptsv1.PlaybackResourceType_PLAYBACK_RESOURCE_TYPE_AUDIO {
					if webURL, ok := signWebAudioResourceURL(ctx, objects, parser, key, ttl); ok {
						out[i] = &pptsv1.PlaybackResource{
							Type: sp.typ, Key: key.String(), SignedUrl: webURL,
							ContentType: "audio/mp4", SizeBytes: meta.Size, ContentHash: meta.ContentHash,
							SlideId: sp.slideID, SegmentId: sp.segmentID,
						}
						continue
					}
				}
				// 浏览器 <img> 页图优先下发同像素尺寸 JPEG 预览（worker 预生成，缺失懒生成），Key 仍为原 PNG 键。
				signKey := key
				contentType := meta.ContentType
				sizeBytes := meta.Size
				if sp.typ == pptsv1.PlaybackResourceType_PLAYBACK_RESOURCE_TYPE_PAGE_PNG {
					if pk, perr := app.EnsurePagePreview(ctx, objects, key); perr == nil {
						signKey = pk
						contentType = "image/jpeg"
						if pm, serr := objectstore.StatObject(ctx, objects, pk); serr == nil {
							sizeBytes = pm.Size
						}
					}
				}
				signed, err := objects.SignedURL(ctx, signKey, objectstore.OpRead, ttl)
				if err != nil {
					errs[i] = err
					continue
				}
				out[i] = &pptsv1.PlaybackResource{
					Type: sp.typ, Key: key.String(), SignedUrl: rewriteLocalSignedURL(parser, signed),
					ContentType: contentType, SizeBytes: sizeBytes, ContentHash: meta.ContentHash,
					SlideId: sp.slideID, SegmentId: sp.segmentID,
				}
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, manifestConnectError(manifestSignError(err))
		}
	}
	return out, nil
}

func manifestConnectError(err error) error {
	var ce *connect.Error
	if errors.As(err, &ce) {
		return ce
	}
	return connect.NewError(connect.CodeInternal, errors.New("manifest is unavailable"))
}
