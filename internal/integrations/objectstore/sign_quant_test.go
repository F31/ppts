package objectstore

import (
	"testing"
	"time"
)

func TestQuantizedExpiryStableWithinBucket(t *testing.T) {
	ttl := 15 * time.Minute
	step := int64((ttl / 4) / time.Second) // 225s
	base := time.Unix(1_700_000_000, 0)
	// 选在一个桶内部偏移 10s 的起点，避免起点本身压在桶边界上。
	aligned := (base.Unix()/step)*step - base.Unix()
	t0 := base.Add(time.Duration(aligned+10) * time.Second)
	t1 := t0.Add(30 * time.Second) // 仍在同一 225s 时间桶内（桶内偏移 10~40s）

	e0 := quantizedExpiry(t0, ttl)
	e1 := quantizedExpiry(t1, ttl)
	if e0 != e1 {
		t.Fatalf("expiry changed inside same bucket: %d != %d", e0, e1)
	}
	if e0 < t0.Add(ttl).Unix() {
		t.Fatalf("quantized expiry shorter than ttl: got %d, min %d", e0, t0.Add(ttl).Unix())
	}
	if e0 > t0.Add(ttl).Unix()+step {
		t.Fatalf("quantized expiry exceeds ttl+step bound: got %d, max %d", e0, t0.Add(ttl).Unix()+step)
	}
	if next := quantizedExpiry(t0.Add(time.Duration(step)*time.Second), ttl); next <= e0 {
		t.Fatalf("expiry did not advance after bucket boundary: %d <= %d", next, e0)
	}
	if got := quantizedExpiry(t0, -time.Minute); got >= t0.Unix() {
		t.Fatalf("negative ttl must stay expired: got %d, now %d", got, t0.Unix())
	}
}
