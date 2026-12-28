package objectstore

import (
	"bytes"
	"context"
	"testing"
)

func TestLocalStatReturnsMetadataWithoutOpeningStream(t *testing.T) {
	l := NewLocal(t.TempDir(), []byte("01234567890123456789"))
	key := ObjectKey{TenantID: "t", ProjectID: "p", Revision: "r", AssetType: "render", AssetID: "s1", Ext: "png"}
	if err := l.Put(context.Background(), key, bytes.NewReader([]byte("pngbytes")), ObjectMeta{ContentType: "image/png"}); err != nil {
		t.Fatal(err)
	}
	meta, err := StatObject(context.Background(), l, key)
	if err != nil {
		t.Fatalf("StatObject: %v", err)
	}
	if meta.Size != 8 || meta.ContentType != "image/png" {
		t.Fatalf("stat meta = %+v", meta)
	}
	if _, err := l.Stat(context.Background(), ObjectKey{TenantID: "t", ProjectID: "p", Revision: "r", AssetType: "render", AssetID: "missing", Ext: "png"}); err != ErrObjectNotFound {
		t.Fatalf("missing object stat err = %v, want ErrObjectNotFound", err)
	}
}
