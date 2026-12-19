package observability

import (
	"expvar"
	"testing"
	"time"
)

func TestCustomHTTPMetricsRecordBoundedKeys(t *testing.T) {
	CustomHTTPChunks(1)
	CustomHTTPChunks(2)
	CustomHTTPChunks(4)
	CustomHTTPChunks(12)
	CustomHTTPUpstream("tts", 200, 120*time.Millisecond)
	CustomHTTPUpstream("clone", 0, 30*time.Millisecond)
	VoiceClone("ok_remote")

	chunks, ok := expvar.Get("ppts_tts_custom_http_chunks_total").(*expvar.Map)
	if !ok {
		t.Fatal("missing ppts_tts_custom_http_chunks_total")
	}
	for key, want := range map[string]string{"chunks=1": "1", "chunks=2-3": "1", "chunks=4-8": "1", "chunks=9+": "1"} {
		if v := chunks.Get(key); v == nil || v.String() != want {
			t.Fatalf("chunk metric %s = %v, want %s", key, v, want)
		}
	}
	upstream, ok := expvar.Get("ppts_custom_http_upstream_total").(*expvar.Map)
	if !ok {
		t.Fatal("missing ppts_custom_http_upstream_total")
	}
	if v := upstream.Get("op=tts,status=200"); v == nil || v.String() != "1" {
		t.Fatalf("upstream tts 200 = %v", v)
	}
	if v := upstream.Get("op=clone,status=transport"); v == nil || v.String() != "1" {
		t.Fatalf("upstream clone transport = %v", v)
	}
	millis, ok := expvar.Get("ppts_custom_http_upstream_duration_ms_total").(*expvar.Map)
	if !ok || millis.Get("op=tts,status=200") == nil {
		t.Fatal("missing upstream duration counter")
	}
	clones, ok := expvar.Get("ppts_voice_clone_total").(*expvar.Map)
	if !ok || clones.Get("result=ok_remote") == nil {
		t.Fatal("missing voice clone counter")
	}
}
