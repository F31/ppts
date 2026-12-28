package app

import (
	"strings"
	"testing"
)

func TestEstimateSpeechSeconds(t *testing.T) {
	if got := estimateSpeechSeconds(""); got != 0 {
		t.Fatalf("empty = %v, want 0", got)
	}
	// 40 个中文字 = 10 秒。
	zh := strings.Repeat("这是一段用于测试口播时长估算的中文讲稿内容", 2)
	if got := estimateSpeechSeconds(zh); got < 9 || got > 11 {
		t.Fatalf("zh estimate = %v, want ~10", got)
	}
	// 10 个英文词 = 4 秒。
	en := "one two three four five six seven eight nine ten"
	if got := estimateSpeechSeconds(en); got < 3.5 || got > 4.5 {
		t.Fatalf("en estimate = %v, want ~4", got)
	}
}

func TestLengthTimingNoteToleranceAndDirection(t *testing.T) {
	// 80 个中文字约 20 秒；目标 20 秒在 ±25% 内 → 不提示。
	okText := strings.Repeat("这是一段长度合适的目标时长讲稿文字", 5)
	if note := lengthTimingNote(okText, 20); note != "" {
		t.Fatalf("in-tolerance should be empty, got %q", note)
	}
	// 同文本目标 60 秒 → 偏短提示。
	short := lengthTimingNote(okText, 60)
	if !strings.Contains(short, "偏短") || !strings.Contains(short, "目标 60 秒") {
		t.Fatalf("short note = %q", short)
	}
	// 目标 8 秒 → 偏长提示。
	long := lengthTimingNote(okText, 8)
	if !strings.Contains(long, "偏长") || !strings.Contains(long, "目标 8 秒") {
		t.Fatalf("long note = %q", long)
	}
	// 未设置目标时长不提示。
	if note := lengthTimingNote(okText, 0); note != "" {
		t.Fatalf("zero target should be empty, got %q", note)
	}
}
