package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"connectrpc.com/connect"
	pptsv1 "github.com/F31/ppts/gen/ppts/v1"
	"github.com/F31/ppts/gen/ppts/v1/pptsv1connect"
	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/audit"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/media"
	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/pipeline"
	"github.com/F31/ppts/internal/project"
	"github.com/F31/ppts/internal/tenant"
)

type PlaybackService struct {
	pptsv1connect.UnimplementedPlaybackServiceHandler
	jobs    JobCreator
	objects objectstore.ObjectStore
	parser  signedURLParser
	acl     projectACLCfg
}

func NewPlaybackService(jobs JobCreator, objects objectstore.ObjectStore) *PlaybackService {
	parser, _ := objects.(signedURLParser)
	return &PlaybackService{jobs: jobs, objects: objects, parser: parser}
}

// WithProjectACL 注入项目级 ACL 校验。
func (s *PlaybackService) WithProjectACL(projects project.ProjectStore, members membership.Reader, recorder audit.Recorder) *PlaybackService {
	s.acl = projectACLCfg{projects: projects, members: members, recorder: recorder}
	return s
}

func (s *PlaybackService) GetNarration(ctx context.Context, req *connect.Request[pptsv1.GetNarrationRequest]) (*connect.Response[pptsv1.GetNarrationResponse], error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	projectID := strings.TrimSpace(req.Msg.GetProjectId())
	if projectID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("project_id is required"))
	}
	if _, err := s.acl.authorize(ctx, projectID); err != nil {
		return nil, err
	}
	job, err := s.jobs.LatestSucceededJob(ctx, p.TenantID, projectID, string(pipeline.KindNarration))
	if errors.Is(err, pipeline.ErrNoSucceededJob) {
		return connect.NewResponse(&pptsv1.GetNarrationResponse{Ready: false}), nil
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	timelineKey, err := s.jobs.StepResultRef(tenant.WithContext(ctx, p.TenantID), job.ID, "timeline")
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if timelineKey == "" {
		return connect.NewResponse(&pptsv1.GetNarrationResponse{Ready: false}), nil
	}
	resp := &pptsv1.GetNarrationResponse{Ready: true, TimelineKey: timelineKey}
	var snap app.NarrationSnapshot
	if err := json.Unmarshal([]byte(job.InputSnapshot), &snap); err == nil && snap.RevisionNo > 0 {
		resp.RevisionNo = int64(snap.RevisionNo)
	}
	if pages, err := resolvePagePngKeys(ctx, s.jobs, s.objects, p.TenantID, projectID, timelineKey); err == nil {
		resp.PagePngKeys = pages
	}
	return connect.NewResponse(resp), nil
}

// resolvePagePngKeys 按 timeline 页序返回页面 PNG 键；解析阶段未渲染、页数不齐或某些页
// （如隐藏页）没有渲染图时，对应位置返回空串而非整体失败 —— 页面图是可选增强，缺图时
// 导出/播放应优雅降级（沿用上一页画面 / 占位），而不是整单拦截。
// 返回列表长度恒为时间轴 slides 数：有图填键，无图填空串；调用方据此逐页降级。
// 供控制台 GetNarration、公开区匿名清单、编辑器版本配音状态、成品清单复用。
func resolvePagePngKeys(ctx context.Context, jobs JobCreator, objects objectstore.ObjectStore, tenantID, projectID, timelineKey string) ([]string, error) {
	bundle, _, err := loadBundle(ctx, objects, tenantID, timelineKey)
	if err != nil {
		return nil, err
	}
	if bundle.Timeline == nil {
		return nil, nil
	}
	supplied := pageKeysFromParseJob(ctx, jobs, objects, tenantID, projectID, bundle.Timeline.SourceRevisionNo, bundle.Timeline.Slides)
	// 任务引用缺失或对不上这一版时，用约定路径上的 pages.json 把空位补上。
	// 两边都没有图时保持 nil：调用方把「没有页图」和「有一串空串」看成同一件事。
	filled := app.AlignPagePNGKeys(ctx, objects, tenantID, projectID, bundle.Timeline.SourceRevisionNo, bundle.Timeline.Slides, supplied)
	for _, key := range filled {
		if key != "" {
			return filled, nil
		}
	}
	return nil, nil
}

// pageKeysFromParseJob 读取最近一次成功解析任务的页面清单，并按时间轴页序对齐。
// 任务或步骤已被清掉、清单版本对不上这一条时间轴时，返回 nil，由调用方改读 pages.json。
func pageKeysFromParseJob(ctx context.Context, jobs JobCreator, objects objectstore.ObjectStore, tenantID, projectID string, revisionNo int, slides []media.SlideCue) []string {
	parseJob, err := jobs.LatestSucceededJob(ctx, tenantID, projectID, string(pipeline.KindParse))
	if err != nil || parseJob == nil {
		return nil
	}
	ref, err := jobs.StepResultRef(tenant.WithContext(ctx, tenantID), parseJob.ID, "pages")
	if err != nil || ref == "" {
		return nil
	}
	manifest, err := loadPageManifest(ctx, objects, tenantID, ref)
	if err != nil || manifest == nil || manifest.Renderer == app.RendererUnavailable {
		return nil
	}
	if revisionNo > 0 && manifest.RevisionNo > 0 && manifest.RevisionNo != revisionNo {
		return nil
	}
	bySlide := make(map[string]string, len(manifest.Pages))
	for _, pg := range manifest.Pages {
		if pg.SlideID != "" {
			bySlide[pg.SlideID] = pg.Key
		}
	}
	out := make([]string, len(slides))
	for i, slide := range slides {
		out[i] = bySlide[slide.SlideID]
	}
	return out
}

// signManifestResources 为 timeline 清单生成签名资源列表（timeline 包、SRT/VTT 字幕、页面 PNG、去重音频段）。
// 控制台 GetManifest 与公开区匿名清单共用，保证前端 Player 拿到的资源结构完全一致。
func signManifestResources(ctx context.Context, objects objectstore.ObjectStore, parser signedURLParser, tenantID, timelineKey string, bundle *app.TimelineAsset, pagePngKeys []string, ttl time.Duration) ([]*pptsv1.PlaybackResource, error) {
	return buildSignedManifestResources(ctx, objects, parser, tenantID, timelineKey, bundle, pagePngKeys, ttl)
}

func loadPageManifest(ctx context.Context, objects objectstore.ObjectStore, tenantID, rawKey string) (*app.PageManifest, error) {
	key, err := objectstore.Parse(rawKey)
	if err != nil {
		return nil, err
	}
	if err := key.EnsureTenant(tenantID); err != nil {
		return nil, err
	}
	r, _, err := objects.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var manifest app.PageManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, err
	}
	return &manifest, nil
}

func (s *PlaybackService) GetManifest(ctx context.Context, req *connect.Request[pptsv1.GetPlaybackManifestRequest]) (*connect.Response[pptsv1.PlaybackManifest], error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	projectID := strings.TrimSpace(req.Msg.GetProjectId())
	if projectID == "" || req.Msg.GetTimelineKey() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("project_id and timeline_key are required"))
	}
	if _, err := s.acl.authorize(ctx, projectID); err != nil {
		return nil, err
	}
	ttl := time.Duration(req.Msg.GetTtlSeconds()) * time.Second
	if ttl <= 0 || ttl > 24*time.Hour {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("ttl_seconds must be between 1 and 86400"))
	}
	tlObjKey, err := objectstore.Parse(req.Msg.GetTimelineKey())
	if err != nil || tlObjKey.EnsureTenant(p.TenantID) != nil || tlObjKey.ProjectID != projectID {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("timeline_key does not belong to project"))
	}
	bundle, _, err := loadBundle(ctx, s.objects, p.TenantID, req.Msg.GetTimelineKey())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	pagePNGKeys := req.Msg.GetPagePngKeys()
	// 页面图为可选增强：允许缺图（空串）或整体短于 slides，仅拒绝超出；且所有非空页图键必须属于同一项目。
	if len(pagePNGKeys) > len(bundle.Timeline.Slides) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("page_png_keys count must not exceed timeline slides"))
	}
	for _, rawKey := range pagePNGKeys {
		if rawKey == "" {
			continue
		}
		k, perr := objectstore.Parse(rawKey)
		if perr != nil || k.EnsureTenant(p.TenantID) != nil || k.ProjectID != projectID {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("page_png_keys contains key outside project"))
		}
	}
	expires := time.Now().Add(ttl).Unix()
	resources, err := buildSignedManifestResources(ctx, s.objects, s.parser, p.TenantID, req.Msg.GetTimelineKey(), bundle, pagePNGKeys, ttl)
	if err != nil {
		return nil, manifestConnectError(err)
	}
	timelineJSON, err := json.Marshal(bundle.Timeline)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&pptsv1.PlaybackManifest{
		ProjectId: req.Msg.GetProjectId(), TimelineKey: req.Msg.GetTimelineKey(),
		TimelineJson: string(timelineJSON), Resources: resources, ExpiresAtUnix: expires,
	}), nil
}

func loadBundle(ctx context.Context, objects objectstore.ObjectStore, tenantID, rawKey string) (*app.TimelineAsset, objectstore.ObjectMeta, error) {
	key, meta, err := statTenantObject(ctx, objects, tenantID, rawKey)
	if err != nil {
		return nil, objectstore.ObjectMeta{}, err
	}
	r, _, err := objects.Get(ctx, key)
	if err != nil {
		return nil, objectstore.ObjectMeta{}, err
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, objectstore.ObjectMeta{}, err
	}
	var bundle app.TimelineAsset
	if err := json.Unmarshal(data, &bundle); err != nil || bundle.Timeline == nil || bundle.SRTKey == "" || bundle.VTTKey == "" {
		return nil, objectstore.ObjectMeta{}, errors.New("invalid timeline bundle")
	}
	return &bundle, meta, nil
}

func statTenantObject(ctx context.Context, objects objectstore.ObjectStore, tenantID, rawKey string) (objectstore.ObjectKey, objectstore.ObjectMeta, error) {
	key, err := objectstore.Parse(rawKey)
	if err != nil {
		return objectstore.ObjectKey{}, objectstore.ObjectMeta{}, err
	}
	if err := key.EnsureTenant(tenantID); err != nil {
		return objectstore.ObjectKey{}, objectstore.ObjectMeta{}, err
	}
	meta, err := objectstore.StatObject(ctx, objects, key)
	if err != nil {
		return objectstore.ObjectKey{}, objectstore.ObjectMeta{}, err
	}
	return key, meta, nil
}
