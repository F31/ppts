package observability

import (
	"expvar"
	"strconv"
	"time"
)

var (
	// customHTTPChunksTotal 记录 custom_http TTS 单次合成的分块数分布。
	// 键：chunks=1 / 2-3 / 4-8 / 9+（分桶，避免长文本带来高基数）。
	customHTTPChunksTotal = expvar.NewMap("ppts_tts_custom_http_chunks_total")
	// customHTTPUpstreamTotal / Millis 按 op × status 记录 custom_http 适配器的上游请求。
	// op：tts / clone / asr；status：HTTP 状态码或 transport（网络层失败/超时）。
	// 不带 URL、文本或租户：这些只进调用方错误与请求日志。
	customHTTPUpstreamTotal       = expvar.NewMap("ppts_custom_http_upstream_total")
	customHTTPUpstreamMillisTotal = expvar.NewMap("ppts_custom_http_upstream_duration_ms_total")
	// voiceCloneTotal 按结果记录声音克隆创建：ok_remote / ok_local / upload_failed / unsupported。
	voiceCloneTotal = expvar.NewMap("ppts_voice_clone_total")
)

// CustomHTTPChunks 记录一次 custom_http TTS 合成分块数（桶化标签）。
func CustomHTTPChunks(chunks int) {
	customHTTPChunksTotal.Add("chunks="+chunkBucket(chunks), 1)
}

func chunkBucket(n int) string {
	switch {
	case n <= 1:
		return "1"
	case n <= 3:
		return "2-3"
	case n <= 8:
		return "4-8"
	default:
		return "9+"
	}
}

// CustomHTTPUpstream 记录一次 custom_http 上游 HTTP 调用。
// status 为 0 表示网络层失败（连接拒绝/超时等）；其余为上游 HTTP 状态码。
// op 只接受调用方固定的枚举值，禁止传入动态字符串。
func CustomHTTPUpstream(op string, status int, duration time.Duration) {
	result := "transport"
	if status > 0 {
		result = strconv.Itoa(status)
	}
	key := "op=" + clean(op) + ",status=" + clean(result)
	customHTTPUpstreamTotal.Add(key, 1)
	customHTTPUpstreamMillisTotal.Add(key, duration.Milliseconds())
}

// VoiceClone 记录一次声音克隆创建结果（ok_remote / ok_local / upload_failed / unsupported）。
func VoiceClone(result string) {
	voiceCloneTotal.Add("result="+clean(result), 1)
}
