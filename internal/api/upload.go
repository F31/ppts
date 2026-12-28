package api

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	pptsv1 "github.com/F31/ppts/gen/ppts/v1"
	"github.com/F31/ppts/gen/ppts/v1/pptsv1connect"
	"github.com/F31/ppts/internal/app"
	"github.com/F31/ppts/internal/audit"
	"github.com/F31/ppts/internal/integrations/objectstore"
	"github.com/F31/ppts/internal/membership"
	"github.com/F31/ppts/internal/project"
	"github.com/F31/ppts/internal/upload"
)

// signedURLParser 是本地签名链接解析能力；S3 后端的预签名链接走原生 HTTP，不实现。
type signedURLParser interface {
	ParseSignedURL(raw string) (objectstore.ObjectKey, objectstore.Operation, error)
}

// UploadService 是 UploadService RPC transport，持有 app 用例并映射错误码。
type UploadService struct {
	pptsv1connect.UnimplementedUploadServiceHandler
	svc     *app.UploadService
	parser  signedURLParser
	members membership.Reader
	audit   audit.Recorder
	acl     projectACLCfg
}

// NewUploadService 创建 transport。objects 为本地后端时用于把 local:// 链接重写为 HTTP 相对路径。
func NewUploadService(svc *app.UploadService, objects objectstore.ObjectStore, members membership.Reader, recorder audit.Recorder) *UploadService {
	parser, _ := objects.(signedURLParser)
	return &UploadService{svc: svc, parser: parser, members: members, audit: recorder}
}

// WithProjectACL 注入项目级 ACL（上传会写入项目源版本，必须校验项目访问权）。
func (s *UploadService) WithProjectACL(projects project.ProjectStore) *UploadService {
	s.acl = projectACLCfg{projects: projects, members: s.members, recorder: s.audit}
	return s
}

func (s *UploadService) CreateUpload(ctx context.Context, req *connect.Request[pptsv1.CreateUploadRequest]) (*connect.Response[pptsv1.CreateUploadResponse], error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	if err := requireRole(ctx, s.members, membership.RoleEditor); err != nil {
		return nil, err
	}
	if _, err := s.acl.authorize(ctx, strings.TrimSpace(req.Msg.GetProjectId())); err != nil {
		return nil, err
	}
	res, err := s.svc.CreateUpload(ctx, p.TenantID, app.UploadRequest{
		ProjectID: req.Msg.GetProjectId(), Filename: req.Msg.GetFilename(),
		SizeBytes: req.Msg.GetSizeBytes(), ContentType: req.Msg.GetContentType(),
		DeleteSourceAfter: req.Msg.GetDeleteSourceAfter(),
	})
	if err != nil {
		return nil, uploadError(err)
	}
	if s.audit != nil {
		_ = s.audit.Record(ctx, audit.Event{TenantID: p.TenantID, ActorUser: p.UserID, Action: "upload.create", ResourceType: "upload", ResourceID: res.Session.ID, Metadata: map[string]any{"project_id": req.Msg.GetProjectId(), "filename": req.Msg.GetFilename(), "size_bytes": req.Msg.GetSizeBytes(), "content_type": req.Msg.GetContentType()}})
	}
	urls := make([]string, 0, len(res.SignedURLs))
	for _, u := range res.SignedURLs {
		urls = append(urls, s.rewriteURL(u))
	}
	// 单段直传：chunk_size_bytes=0 表示无需分片。
	return connect.NewResponse(&pptsv1.CreateUploadResponse{
		UploadId: res.Session.ID, SignedUploadUrls: urls,
		ChunkSizeBytes: 0, ObjectKey: res.ObjectKey,
	}), nil
}

func (s *UploadService) CompleteUpload(ctx context.Context, req *connect.Request[pptsv1.CompleteUploadRequest]) (*connect.Response[pptsv1.CompleteUploadResponse], error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	if err := requireRole(ctx, s.members, membership.RoleEditor); err != nil {
		return nil, err
	}
	if !s.authorizeUploadSession(ctx, req.Msg.GetUploadId()) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("upload not found"))
	}
	srcRevID, jobID, err := s.svc.CompleteUpload(ctx, p.TenantID, req.Msg.GetUploadId(), req.Msg.GetExpectedHash(), req.Msg.GetSizeBytes())
	if err != nil {
		return nil, uploadError(err)
	}
	if s.audit != nil {
		_ = s.audit.Record(ctx, audit.Event{TenantID: p.TenantID, ActorUser: p.UserID, Action: "upload.complete", ResourceType: "upload", ResourceID: req.Msg.GetUploadId(), Metadata: map[string]any{"source_revision_id": srcRevID, "job_id": jobID, "size_bytes": req.Msg.GetSizeBytes()}})
	}
	return connect.NewResponse(&pptsv1.CompleteUploadResponse{
		SourceRevisionId: srcRevID, JobId: jobID, Warnings: []string{},
	}), nil
}

func (s *UploadService) AbortUpload(ctx context.Context, req *connect.Request[pptsv1.AbortUploadRequest]) (*connect.Response[pptsv1.AbortUploadResponse], error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	if err := requireRole(ctx, s.members, membership.RoleEditor); err != nil {
		return nil, err
	}
	if !s.authorizeUploadSession(ctx, req.Msg.GetUploadId()) {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("upload not found"))
	}
	if err := s.svc.AbortUpload(ctx, p.TenantID, req.Msg.GetUploadId()); err != nil {
		return nil, uploadError(err)
	}
	return connect.NewResponse(&pptsv1.AbortUploadResponse{}), nil
}

// rewriteURL 把 local:// 签名链接重写为同源 HTTP 相对路径（供浏览器直接 PUT/GET）。
// http(s) 预签名链接（S3 等）原样返回。
func (s *UploadService) rewriteURL(signed string) string {
	return rewriteLocalSignedURL(s.parser, signed)
}

// rewriteLocalSignedURL 是各 transport 共用的本地签名链接重写：
// local:// → /ppts/object/{key}?token&op。S3 等原生预签名链接原样返回。
func rewriteLocalSignedURL(parser signedURLParser, signed string) string {
	if parser == nil || !strings.HasPrefix(signed, "local://") {
		return signed
	}
	u, err := url.Parse(signed)
	if err != nil {
		return signed
	}
	key := strings.TrimPrefix(u.Path, "/")
	q := u.Query()
	return "/ppts/object/" + key + "?" + q.Encode()
}

func (s *UploadService) authorizeUploadSession(ctx context.Context, uploadID string) bool {
	if !s.acl.enabled() {
		return true
	}
	p, err := requirePrincipal(ctx)
	if err != nil {
		return false
	}
	ses, err := s.svc.GetUploadSession(ctx, p.TenantID, uploadID)
	if err != nil || ses == nil {
		return false
	}
	_, err = s.acl.authorize(ctx, ses.ProjectID)
	return err == nil
}

func uploadError(err error) error {
	switch {
	case errors.Is(err, app.ErrUploadInvalid):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, app.ErrUploadTooLarge):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, app.ErrUploadUnsupportedFormat):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, app.ErrUploadSizeMismatch):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, app.ErrUploadHashMismatch):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, app.ErrUploadNotReceived):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, app.ErrUploadAborted):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, upload.ErrAlreadyCompleted):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, upload.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	default:
		return connect.NewError(connect.CodeInternal, err)
	}
}

// signedObjectHandler 提供本地后端的签名对象端点：URL 形如
// /ppts/object/{key}?token=...&op=write|read|delete。
// 令牌即授权（绑定键与操作，短期有效），与 S3 预签名直传语义一致。
type signedObjectHandler struct {
	objects objectstore.ObjectStore
	parser  signedURLParser
}

// serveObjectContent 统一输出私有对象读响应：Content-Type、10 分钟私有缓存、ETag 与 Range/304 协商。
func serveObjectContent(w http.ResponseWriter, r *http.Request, rc io.ReadCloser, meta objectstore.ObjectMeta) {
	if meta.ContentType != "" {
		w.Header().Set("Content-Type", meta.ContentType)
	}
	// 私有缓存 10 分钟（小于读签名最短 15 分钟 TTL，缓存期内 URL 令牌必定仍有效）+ ETag 协商缓存。
	w.Header().Set("Cache-Control", "private, max-age=600")
	var modTime time.Time
	if st, ok := rc.(interface{ Stat() (fs.FileInfo, error) }); ok {
		if fi, serr := st.Stat(); serr == nil {
			modTime = fi.ModTime()
		}
	}
	etag := meta.ETag
	if etag == "" {
		etag = meta.ContentHash
	}
	if etag == "" && modTime != (time.Time{}) {
		etag = strconv.FormatInt(meta.Size, 16) + "-" + strconv.FormatInt(modTime.UnixNano(), 16)
	}
	if etag == "" {
		etag = "size-" + strconv.FormatInt(meta.Size, 16)
	}
	w.Header().Set("ETag", `"`+strings.Trim(etag, `"`)+`"`)
	if rs, ok := rc.(io.ReadSeeker); ok {
		http.ServeContent(w, r, "", modTime, rs)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(meta.Size, 10))
	_, _ = io.Copy(w, rc)
}

func (h *signedObjectHandler) serve(methodOp objectstore.Operation, w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	q := r.URL.Query()
	raw := (&url.URL{Scheme: "local", Host: "object", Path: "/" + key,
		RawQuery: url.Values{"token": {q.Get("token")}, "op": {q.Get("op")}}.Encode()}).String()
	k, op, err := h.parser.ParseSignedURL(raw)
	if err != nil || op != methodOp {
		http.Error(w, "invalid or mismatched signed url", http.StatusBadRequest)
		return
	}
	switch op {
	case objectstore.OpWrite:
		body := http.MaxBytesReader(w, r.Body, app.UploadLimit()+1<<20)
		if err := h.objects.Put(r.Context(), k, body, objectstore.ObjectMeta{
			ContentType: r.Header.Get("Content-Type"),
		}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	case objectstore.OpRead:
		rc, meta, err := h.objects.Get(r.Context(), k)
		if err != nil {
			if errors.Is(err, objectstore.ErrObjectNotFound) {
				http.NotFound(w, r)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer rc.Close()
		serveObjectContent(w, r, rc, meta)
	case objectstore.OpDelete:
		if err := h.objects.Delete(r.Context(), k); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
