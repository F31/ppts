package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/F31/ppts/internal/config"
	"github.com/F31/ppts/internal/integrations/objectstore"
)

// Web 播放音频压缩：TTS 原音是 24kHz 单声道未压缩 WAV（384kbps PCM），按 <audio> 播放整段拉取很慢。
// 播放清单里的音频 URL 指向能力签名保护的 /ppts/audio-web/{webKey}：
//   - webKey 由原 WAV key 派生（AssetID+"-aac64", Ext="m4a"），复用对象 HMAC 令牌（绑定 key/op/exp）鉴权；
//   - 首次请求用 ffmpeg 转成 64kbps 单声道 AAC(.m4a) 并写入对象存储缓存，之后直接发缓存文件（带 ETag/Range/缓存头）；
//   - 原 WAV 对象完全不动，视频渲染与导出仍用原音；能力令牌鉴权不依赖登录 Cookie。
const webAudioSuffix = "-aac64"

type webAudioHandler struct {
	objects objectstore.ObjectStore
	parser  signedURLParser
	mu      sync.Mutex
	// transcode 为 nil 时使用真实 ffmpeg；单测注入桩函数以避免 CI 依赖外部进程。
	transcode func(ctx context.Context, inWav, outM4A string) error
}

func newWebAudioHandler(objects objectstore.ObjectStore, parser signedURLParser) *webAudioHandler {
	return &webAudioHandler{objects: objects, parser: parser}
}

func (h *webAudioHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	raw := (&url.URL{Scheme: "local", Host: "object", Path: "/" + r.PathValue("key"),
		RawQuery: url.Values{"token": {q.Get("token")}, "op": {q.Get("op")}}.Encode()}).String()
	k, op, err := h.parser.ParseSignedURL(raw)
	if err != nil || op != objectstore.OpRead || k.Ext != "m4a" || !strings.HasSuffix(k.AssetID, webAudioSuffix) {
		http.Error(w, "invalid or mismatched web-audio url", http.StatusBadRequest)
		return
	}
	srcKey := k
	srcKey.AssetID = strings.TrimSuffix(k.AssetID, webAudioSuffix)
	srcKey.Ext = "wav"
	if srcKey.AssetID == "" || srcKey.Validate() != nil {
		http.Error(w, "invalid source audio key", http.StatusBadRequest)
		return
	}

	if h.serveCached(w, r, k) {
		return
	}

	// 并发首次请求只转码一次（正常播放一次只请求一段，缓存命中走无锁快路径）。
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.serveCached(w, r, k) {
		return
	}

	dir, err := os.MkdirTemp("", "ppts-webaudio-*")
	if err != nil {
		http.Error(w, "temp dir failed", http.StatusInternalServerError)
		return
	}
	defer os.RemoveAll(dir)
	inPath := filepath.Join(dir, "in.wav")
	outPath := filepath.Join(dir, "out.m4a")

	inRC, _, err := h.objects.Get(r.Context(), srcKey)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	inFile, err := os.Create(inPath)
	if err == nil {
		_, err = io.Copy(inFile, io.LimitReader(inRC, 512<<20))
		closeErr := inFile.Close()
		if err == nil {
			err = closeErr
		}
	}
	_ = inRC.Close()
	if err != nil {
		http.Error(w, "read source wav failed", http.StatusInternalServerError)
		return
	}

	transcode := h.transcode
	if transcode == nil {
		transcode = runFFmpegAAC
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	err = transcode(ctx, inPath, outPath)
	cancel()
	if err != nil {
		http.Error(w, "web audio transcode failed", http.StatusBadGateway)
		return
	}
	data, err := os.ReadFile(outPath)
	if err != nil || len(data) == 0 {
		http.Error(w, "web audio output missing", http.StatusBadGateway)
		return
	}
	// 写回对象存储缓存（尽力而为；写失败仍直接把本次结果发给当前播放器，不阻塞播放）。
	_ = h.objects.Put(r.Context(), k, bytes.NewReader(data), objectstore.ObjectMeta{ContentType: "audio/mp4", Size: int64(len(data))})
	if h.serveCached(w, r, k) {
		return
	}
	w.Header().Set("Content-Type", "audio/mp4")
	w.Header().Set("Cache-Control", "private, max-age=600")
	http.ServeContent(w, r, "segment.m4a", time.Now(), bytes.NewReader(data))
}

func (h *webAudioHandler) serveCached(w http.ResponseWriter, r *http.Request, key objectstore.ObjectKey) bool {
	rc, meta, err := h.objects.Get(r.Context(), key)
	if err != nil {
		return false
	}
	defer rc.Close()
	meta.ContentType = "audio/mp4"
	serveObjectContent(w, r, rc, meta)
	return true
}

// signWebAudioResourceURL 为 WAV 音频段签发对应 64k AAC 能力 URL（仅 local 对象后端可重写时生效）。
func signWebAudioResourceURL(ctx context.Context, objects objectstore.ObjectStore, parser signedURLParser, wavKey objectstore.ObjectKey, ttl time.Duration) (string, bool) {
	if objects == nil || parser == nil || wavKey.Ext != "wav" {
		return "", false
	}
	webKey := wavKey
	webKey.AssetID += webAudioSuffix
	webKey.Ext = "m4a"
	signed, err := objects.SignedURL(ctx, webKey, objectstore.OpRead, ttl)
	if err != nil {
		return "", false
	}
	u := rewriteLocalSignedURL(parser, signed)
	if !strings.HasPrefix(u, "/ppts/object/") {
		return "", false
	}
	return strings.Replace(u, "/ppts/object/", "/ppts/audio-web/", 1), true
}

func resolveFFmpegBinary() string {
	if p := config.String("PPTS_FFMPEG", ""); p != "" {
		return p
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p
	}
	// install.sh 完整包把静态 ffmpeg 安装到 /opt/ppts/bin（systemd 默认 PATH 不含该目录）。
	const bundled = "/opt/ppts/bin/ffmpeg"
	if fi, err := os.Stat(bundled); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
		return bundled
	}
	return ""
}

func runFFmpegAAC(ctx context.Context, inWav, outM4A string) error {
	bin := resolveFFmpegBinary()
	if bin == "" {
		return errors.New("ffmpeg binary not found")
	}
	cmd := exec.CommandContext(ctx, bin, "-y", "-v", "error", "-i", inWav, "-vn", "-ac", "1", "-c:a", "aac", "-b:a", "64k", "-movflags", "+faststart", outM4A)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 400 {
			msg = msg[len(msg)-400:]
		}
		return fmt.Errorf("ffmpeg aac transcode: %w (%s)", err, msg)
	}
	return nil
}
