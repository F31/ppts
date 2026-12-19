package tts

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func smallWAV(t *testing.T) []byte {
	t.Helper()
	sampleRate := uint32(16000)
	dataSize := uint32(sampleRate * 2) // 1 秒
	out := make([]byte, 44+dataSize)
	copy(out[0:4], "RIFF")
	putU32(out[4:8], 36+dataSize)
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	putU32(out[16:20], 16)
	putU16(out[20:22], 1) // PCM
	putU16(out[22:24], 1) // mono
	putU32(out[24:28], sampleRate)
	putU32(out[28:32], sampleRate*2)
	putU16(out[32:34], 2)  // block align
	putU16(out[34:36], 16) // bits
	copy(out[36:40], "data")
	putU32(out[40:44], dataSize)
	return out
}

func TestSplitTTSChunks(t *testing.T) {
	short := "本地语音模型短句。"
	if got := splitTTSChunks(short, localTTSChunkRunes); len(got) != 1 || got[0] != short {
		t.Fatalf("短文本不应分块: %v", got)
	}
	long := strings.Repeat("这一页介绍本地语音模型的接入方式，讲稿会被切成若干段分别合成。", 12)
	chunks := splitTTSChunks(long, localTTSChunkRunes)
	if len(chunks) < 3 {
		t.Fatalf("长文本应切成多块，实际 %d 块", len(chunks))
	}
	var joined strings.Builder
	for i, c := range chunks {
		if n := utf8.RuneCountInString(c); n > localTTSChunkRunes {
			t.Fatalf("第 %d 块 %d 字，超过上限 %d", i, n, localTTSChunkRunes)
		}
		joined.WriteString(c)
	}
	if joined.String() != long {
		t.Fatal("分块拼接后与原文不一致（丢了字符）")
	}
	plain := strings.Repeat("啊", 350)
	chunks = splitTTSChunks(plain, localTTSChunkRunes)
	if len(chunks) != 4 {
		t.Fatalf("无标点文本应按长度硬切为 4 块，实际 %d", len(chunks))
	}
	if strings.Join(chunks, "") != plain {
		t.Fatal("无标点文本分块丢了字符")
	}
}

func TestConcatWAV16(t *testing.T) {
	out, err := concatWAV16([][]byte{smallWAV(t), smallWAV(t)})
	if err != nil {
		t.Fatalf("concatWAV16: %v", err)
	}
	samples, sr, ch, ok := wavPCM16(out)
	if !ok {
		t.Fatal("拼接结果不是可解析的 PCM16 WAV")
	}
	if sr != 16000 || ch != 1 || len(samples) != 32000 {
		t.Fatalf("拼接结果 = %d samples / %dHz / %dch，期望 32000 / 16000 / 1", len(samples), sr, ch)
	}
	if _, err := concatWAV16(nil); err == nil {
		t.Fatal("空片段必须报错")
	}
}

func TestIsLoopbackBaseURL(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"http://127.0.0.1:8000", true},
		{"http://127.0.0.1:8000/v1", true},
		{"http://localhost:8000", true},
		{"http://[::1]:8000", true},
		{"http://192.168.1.10:8000", false},
		{"https://127.0.0.1:8000", false},
		{"https://api.siliconflow.cn", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsLoopbackBaseURL(tc.url); got != tc.want {
			t.Errorf("IsLoopbackBaseURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}
