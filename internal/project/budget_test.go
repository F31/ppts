package project

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
)

// TestInspectExplicitBudgetFromLimits：ppts 显式把 Limits.MaxEntries 传给
// go-pptx 预算（ADR-100）；超限归类为 too_large，提示指向配置键。
func TestInspectExplicitBudgetFromLimits(t *testing.T) {
	r := buildTestDeck(t)
	raw := make([]byte, r.Size())
	if _, err := r.ReadAt(raw, 0); err != nil {
		t.Fatalf("read deck: %v", err)
	}

	lim := Limits{MaxPages: 100, MaxBytes: 1 << 30, MaxEntries: 3}
	_, err := NewGoPPTXReader(lim).Inspect(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if err == nil {
		t.Fatal("Inspect with MaxEntries=3 succeeded, want budget error")
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("errors.Is(err, ErrTooLarge) = false; err = %v", err)
	}
	if got := ErrorCodeOf(err); got != CodeTooLarge {
		t.Errorf("ErrorCodeOf = %q, want %q", got, CodeTooLarge)
	}
	if !strings.Contains(err.Error(), "PPTS_PARSE_MAX_ENTRIES") {
		t.Errorf("message = %q, want hint to PPTS_PARSE_MAX_ENTRIES", err.Error())
	}

	// 同一份文件用默认条目预算能正常解析。
	doc, err := NewGoPPTXReader(Limits{MaxPages: 100, MaxBytes: 1 << 30}).Inspect(
		context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("Inspect with default entry budget: %v", err)
	}
	if len(doc.Pages) == 0 {
		t.Fatal("Inspect returned no pages")
	}
}

func TestDefaultParseLimitsIncludeEntries(t *testing.T) {
	if DefaultParseMaxEntries != 20000 {
		t.Fatalf("DefaultParseMaxEntries = %d, want 20000", DefaultParseMaxEntries)
	}
	if DefaultLimits.MaxEntries != DefaultParseMaxEntries {
		t.Fatalf("DefaultLimits.MaxEntries = %d, want %d", DefaultLimits.MaxEntries, DefaultParseMaxEntries)
	}
	// 全零 Limits 走默认；只给部分字段时 MaxEntries 缺省回退默认值。
	if got := NewGoPPTXReader(Limits{}).limits.MaxEntries; got != DefaultParseMaxEntries {
		t.Errorf("NewGoPPTXReader(zero).limits.MaxEntries = %d, want %d", got, DefaultParseMaxEntries)
	}
	if got := (Limits{MaxPages: 10, MaxBytes: 1 << 20}).maxEntries(); got != DefaultParseMaxEntries {
		t.Errorf("maxEntries() fallback = %d, want %d", got, DefaultParseMaxEntries)
	}
	if got := (Limits{MaxEntries: 500}).maxEntries(); got != 500 {
		t.Errorf("maxEntries() = %d, want 500", got)
	}
}
