package project

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	pptx "github.com/F31/go-pptx/v2/pptx"
)

// readTestDeck 返回 buildTestDeck 生成的干净 PPTX 字节。
func readTestDeck(t *testing.T) []byte {
	t.Helper()
	r := buildTestDeck(t)
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read deck: %v", err)
	}
	return data
}

// addZipEntries 在原包基础上追加条目（可为目录条目，名字按原文写入，不规范化）。
func addZipEntries(t *testing.T, base []byte, names ...string) []byte {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(base), int64(len(base)))
	if err != nil {
		t.Fatalf("open base zip: %v", err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range zr.File {
		hdr := &zip.FileHeader{Name: f.Name, Method: f.Method, Modified: f.Modified}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatalf("copy header %q: %v", f.Name, err)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %q: %v", f.Name, err)
		}
		if _, err := io.Copy(w, rc); err != nil {
			t.Fatalf("copy %q: %v", f.Name, err)
		}
		_ = rc.Close()
	}
	for _, name := range names {
		if _, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store}); err != nil {
			t.Fatalf("add %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return out.Bytes()
}

func TestGoPPTXReaderAcceptsBackslashDirectoryEntries(t *testing.T) {
	ctx := context.Background()
	clean := readTestDeck(t)
	baseDoc, err := NewGoPPTXReader(DefaultLimits).Inspect(ctx, bytes.NewReader(clean), int64(len(clean)))
	if err != nil {
		t.Fatalf("baseline Inspect: %v", err)
	}

	// 复现线上样本：文件条目全为正斜杠，目录条目写成 `ppt\slides/` 这类反斜杠形式。
	dirty := addZipEntries(t, clean, `ppt\slides/`, `ppt\slides\media/`, `ppt\_rels/`)
	if p, err := pptx.OpenReader(bytes.NewReader(dirty), int64(len(dirty))); err == nil {
		p.Close()
		t.Fatal("strict OPC reader should reject the dirty deck")
	} else if !strings.Contains(err.Error(), "backslash") {
		t.Fatalf("unexpected strict reader error: %v", err)
	}

	fixed, err := NormalizePackage(dirty, 0)
	if err != nil {
		t.Fatalf("NormalizePackage: %v", err)
	}
	if fixed == nil {
		t.Fatal("dirty deck should be rewritten")
	}
	doc, err := NewGoPPTXReader(DefaultLimits).Inspect(ctx, bytes.NewReader(fixed), int64(len(fixed)))
	if err != nil {
		t.Fatalf("fixed Inspect: %v", err)
	}
	if len(doc.Pages) != len(baseDoc.Pages) {
		t.Fatalf("pages = %d, want %d", len(doc.Pages), len(baseDoc.Pages))
	}

	zr, err := zip.NewReader(bytes.NewReader(fixed), int64(len(fixed)))
	if err != nil {
		t.Fatalf("read fixed zip: %v", err)
	}
	for _, f := range zr.File {
		if strings.Contains(f.Name, `\`) {
			t.Errorf("fixed zip still has backslash entry %q", f.Name)
		}
		if strings.HasSuffix(f.Name, "/") {
			t.Errorf("fixed zip should drop directory entry %q", f.Name)
		}
		// data descriptor（0x8）会让 LibreOffice 拒绝整个包：解析成功但页面渲染全失败。
		if f.Flags&0x8 != 0 {
			t.Errorf("fixed entry %q uses a data descriptor; LibreOffice rejects such packages", f.Name)
		}
	}
}

func TestNormalizePackageLeavesCleanDeckUntouched(t *testing.T) {
	clean := readTestDeck(t)
	fixed, err := NormalizePackage(clean, 0)
	if err != nil {
		t.Fatalf("NormalizePackage: %v", err)
	}
	if fixed != nil {
		t.Fatal("clean deck should not be rewritten")
	}
}

func TestNormalizePackagePreservesFileContents(t *testing.T) {
	clean := readTestDeck(t)
	// 把一个真实文件条目也改成反斜杠名，验证文件条目会被规范化而不是丢弃。
	dirty := addZipEntries(t, clean, `ppt\slides\media/`)
	// 找到原始 zip 中第一个文件条目，用反斜杠名重写一份。
	zr, err := zip.NewReader(bytes.NewReader(clean), int64(len(clean)))
	if err != nil {
		t.Fatal(err)
	}
	orig := make(map[string][]byte, len(zr.File))
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		orig[f.Name] = b
	}
	fixed, err := NormalizePackage(dirty, 0)
	if err != nil || fixed == nil {
		t.Fatalf("NormalizePackage: fixed=%v err=%v", fixed != nil, err)
	}
	fzr, err := zip.NewReader(bytes.NewReader(fixed), int64(len(fixed)))
	if err != nil {
		t.Fatal(err)
	}
	if len(fzr.File) != len(orig) {
		t.Fatalf("file entries = %d, want %d", len(fzr.File), len(orig))
	}
	for _, f := range fzr.File {
		want, ok := orig[f.Name]
		if !ok {
			t.Errorf("unexpected entry %q", f.Name)
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("entry %q content changed", f.Name)
		}
		delete(orig, f.Name)
	}
}

func buildEntryZip(t *testing.T, entries map[string][]byte, order []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range order {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
		if err != nil {
			t.Fatalf("create %q: %v", name, err)
		}
		if _, err := w.Write(entries[name]); err != nil {
			t.Fatalf("write %q: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	return buf.Bytes()
}

func TestNormalizePackageRejectsUnsafeEntries(t *testing.T) {
	cases := []struct {
		name    string
		entries map[string][]byte
		order   []string
	}{
		{"parent traversal", map[string][]byte{`..\evil.xml`: []byte("x")}, []string{`..\evil.xml`}},
		{"absolute after replace", map[string][]byte{`\abs.xml`: []byte("x")}, []string{`\abs.xml`}},
		{"drive segment", map[string][]byte{`C:\temp\x.xml`: []byte("x")}, []string{`C:\temp\x.xml`}},
		{"empty segment", map[string][]byte{`ppt\a\\b.xml`: []byte("x")}, []string{`ppt\a\\b.xml`}},
		{
			"duplicate after normalization",
			map[string][]byte{`ppt\a.xml`: []byte("1"), "ppt/a.xml": []byte("2")},
			[]string{`ppt\a.xml`, "ppt/a.xml"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := buildEntryZip(t, tc.entries, tc.order)
			if _, err := NormalizePackage(data, 0); !errors.Is(err, ErrMalformedPackage) {
				t.Fatalf("err = %v, want ErrMalformedPackage", err)
			}
		})
	}
}

func TestNormalizePackageRejectsOversizedRewrite(t *testing.T) {
	data := buildEntryZip(t, map[string][]byte{`ppt\a.xml`: bytes.Repeat([]byte("a"), 1024)}, []string{`ppt\a.xml`})
	if _, err := NormalizePackage(data, 100); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}
