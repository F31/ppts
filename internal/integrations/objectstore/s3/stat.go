package s3

import (
	"context"

	"github.com/minio/minio-go/v7"

	"github.com/F31/ppts/internal/integrations/objectstore"
)

// Stat 用 S3 HEAD（minio StatObject）获取对象元数据，不发起 GetObject。
func (s *Store) Stat(ctx context.Context, key objectstore.ObjectKey) (objectstore.ObjectMeta, error) {
	info, err := s.client.StatObject(ctx, s.bucket, key.String(), minio.StatObjectOptions{})
	if err != nil {
		resp := minio.ToErrorResponse(err)
		if resp.Code == "NoSuchKey" || resp.Code == "NotFound" || resp.StatusCode == 404 {
			return objectstore.ObjectMeta{}, objectstore.ErrObjectNotFound
		}
		return objectstore.ObjectMeta{}, err
	}
	return objectstore.ObjectMeta{
		Size:        info.Size,
		ContentType: info.ContentType,
		ContentHash: info.ETag,
	}, nil
}

// Stat 经区域路由查询对象元数据。
func (r *RegionRouter) Stat(ctx context.Context, key objectstore.ObjectKey) (objectstore.ObjectMeta, error) {
	st, err := r.storeFor(ctx, key.TenantID)
	if err != nil {
		return objectstore.ObjectMeta{}, err
	}
	return st.Stat(ctx, key)
}
