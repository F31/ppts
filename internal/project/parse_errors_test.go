package project

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	pptx "github.com/F31/go-pptx/v2/pptx"
)

// TestInspectClassifiesContainerErrors 钉住入口嗅探的原因码与可读提示：
// 截断包、锁文件、加密 OOXML、旧版 .ppt 与未知内容不再统一压成"处理失败"。
func TestInspectClassifiesContainerErrors(t *testing.T) {
	ctx := context.Background()
	deck := readTestDeck(t)

	t.Run("truncated", func(t *testing.T) {
		cut := deck[:len(deck)/2]
		_, err := NewGoPPTXReader(Limits{}).Inspect(ctx, bytes.NewReader(cut), int64(len(cut)))
		assertParseCode(t, err, CodeIncomplete, ErrMalformedPackage)
	})

	t.Run("not_zip", func(t *testing.T) {
		raw := []byte("this is not a pptx zip")
		_, err := NewGoPPTXReader(Limits{}).Inspect(ctx, bytes.NewReader(raw), int64(len(raw)))
		assertParseCode(t, err, CodeNotZip, ErrUnsupportedFormat)
	})

	t.Run("lock_file", func(t *testing.T) {
		raw := []byte("~$ lock placeholder, not a zip")
		_, err := NewGoPPTXReader(Limits{}).InspectNamed(ctx, bytes.NewReader(raw), int64(len(raw)), "~$年度汇报.pptx")
		assertParseCode(t, err, CodeLockFile, ErrUnsupportedFormat)
	})

	t.Run("encrypted", func(t *testing.T) {
		raw := cfbBytes("EncryptedPackage")
		_, err := NewGoPPTXReader(Limits{}).Inspect(ctx, bytes.NewReader(raw), int64(len(raw)))
		assertParseCode(t, err, CodeEncrypted, ErrUnsupportedFormat)
	})

	t.Run("legacy_ppt", func(t *testing.T) {
		raw := cfbBytes("PowerPoint Document")
		_, err := NewGoPPTXReader(Limits{}).Inspect(ctx, bytes.NewReader(raw), int64(len(raw)))
		assertParseCode(t, err, CodeLegacyPPT, ErrUnsupportedFormat)
	})
}

func TestInspectClassifiesLimits(t *testing.T) {
	ctx := context.Background()
	deck := readTestDeck(t)

	// 字节超限：原因码 too_large，提示里带实际值与上限。
	_, err := NewGoPPTXReader(Limits{MaxPages: 100, MaxBytes: 10}).Inspect(ctx, bytes.NewReader(deck), int64(len(deck)))
	assertParseCode(t, err, CodeTooLarge, ErrTooLarge)
	if !strings.Contains(err.Error(), "10 B") {
		t.Fatalf("too_large message should carry the limit, got %q", err.Error())
	}

	// 页数超限：原因码 too_many_pages，提示里带实际页数与上限。
	_, err = NewGoPPTXReader(Limits{MaxPages: 0, MaxBytes: 1 << 30}).Inspect(ctx, bytes.NewReader(deck), int64(len(deck)))
	assertParseCode(t, err, CodeTooManyPages, ErrTooLarge)
	if !strings.Contains(err.Error(), "共 1 页") || !strings.Contains(err.Error(), "上限 0 页") {
		t.Fatalf("too_many_pages message should carry actual and limit, got %q", err.Error())
	}
}

// TestClassifyEncryptedZipEntry：v2.6.1 起 ZIP 加密条目由 Open 直接以
// ErrUnsupportedFormat 报出（可读提示含 encrypted），这里归类为 encrypted
// 原因码而非泛化的 unsupported_format。
func TestClassifyEncryptedZipEntry(t *testing.T) {
	raw := fmt.Errorf("%w: zip entry %q is encrypted; password-protected zip packages are not supported",
		pptx.ErrUnsupportedFormat, "ppt/presentation.xml")
	err := classifyOpenError(raw)
	assertParseCode(t, err, CodeEncrypted, ErrUnsupportedFormat)
	if !strings.Contains(err.Error(), "ZIP 密码保护") {
		t.Fatalf("message = %q, want readable encrypted hint", err.Error())
	}
}

func TestClassifyPackageError(t *testing.T) {
	if err := ClassifyPackageError(ErrTooLarge, 123<<20); ErrorCodeOf(err) != CodeTooLarge || !errors.Is(err, ErrTooLarge) {
		t.Fatalf("ErrTooLarge classified as %v (code %q)", err, ErrorCodeOf(err))
	}
	if !strings.Contains(ClassifyPackageError(ErrTooLarge, 123<<20).Error(), "123.0 MiB") {
		t.Fatalf("too_large message should carry the limit: %v", ClassifyPackageError(ErrTooLarge, 123<<20))
	}
	dup := errors.Join(ErrMalformedPackage, errors.New("duplicate entry after normalization"))
	if err := ClassifyPackageError(dup, 0); ErrorCodeOf(err) != CodeDupEntry || !errors.Is(err, ErrMalformedPackage) {
		t.Fatalf("duplicate classified as %v (code %q)", err, ErrorCodeOf(err))
	}
	if err := ClassifyPackageError(ErrMalformedPackage, 0); ErrorCodeOf(err) != CodeMalformedPackage {
		t.Fatalf("generic malformed classified as %v", err)
	}
	if got := ErrorCodeOf(errors.New("plain")); got != "" {
		t.Fatalf("plain error code = %q, want empty", got)
	}
}

func assertParseCode(t *testing.T, err error, wantCode string, wantSentinel error) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error with code %q, got nil", wantCode)
	}
	if got := ErrorCodeOf(err); got != wantCode {
		t.Fatalf("code = %q, want %q (err=%v)", got, wantCode, err)
	}
	if !errors.Is(err, wantSentinel) {
		t.Fatalf("errors.Is(%v, %v) = false", err, wantSentinel)
	}
}

// cfbBytes 构造一个带 OLE2 文件头与指定目录流名（UTF-16LE）的最小样本。
func cfbBytes(streamName string) []byte {
	head := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	buf := make([]byte, 1024)
	copy(buf, head)
	off := 512
	for _, r := range streamName {
		buf[off] = byte(r)
		buf[off+1] = 0
		off += 2
	}
	return buf
}
