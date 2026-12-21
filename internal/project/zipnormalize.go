package project

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrMalformedPackage 表示 PPTX 包结构本身不可信（路径穿越、重名条目等），
// 与"文件不是 PPTX"区分：不改写、不猜测，直接拒绝。
var ErrMalformedPackage = errors.New("project: malformed package")

// maxNormalizedEntries 限制重写时的条目总数，避免异常包把重写放大成资源消耗。
const maxNormalizedEntries = 20000

// NormalizePackage 把不符合严格 OPC 条目名规则的真实世界 PPTX 重写为规范包。
//
// 背景：Windows 侧工具生成的 PPTX 偶尔会在 ZIP 目录条目里写入反斜杠
// （例如 `ppt\slides/`、`ppt\slides\media/`）。OPC 规范要求条目名用 "/"，
// go-pptx 的 OPC 校验会因单个反斜杠条目拒绝整包（backslash in entry name），
// 即使这些目录条目并不承载任何 Part 数据、PowerPoint 与 LibreOffice 都能正常打开。
//
// 触发条件：存在含反斜杠的条目名。无需重写时返回 (nil, nil)，调用方沿用原字节；
// 需要重写时返回一份新包：
//   - 条目名中的 "\" 替换为 "/"；
//   - 目录条目（以 "/" 结尾）丢弃——目录条目不是 Part，不承载数据；
//   - 规范化后出现绝对路径、空段、"."/".." 段、盘符或重名条目时拒绝（返回错误），
//     不静默覆盖或丢弃可能有意义的数据。
//
// maxBytes <= 0 时使用 DefaultLimits.MaxBytes。重写按实际解压字节计数，超过即停，
// 防止在 OPC 读取器自身的读取预算之前先被解压炸弹放大。
func NormalizePackage(data []byte, maxBytes int64) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}
	return normalizePackageReader(bytes.NewReader(data), int64(len(data)), maxBytes)
}

// normalizePackageReader 与 NormalizePackage 同语义，供只持有 ReaderAt 的调用方使用。
// ZIP 自身打不开时返回 (nil, nil)：不是本层该报的错，交给 OPC 读取器给出原始诊断。
func normalizePackageReader(r io.ReaderAt, size int64, maxBytes int64) ([]byte, error) {
	if r == nil || size <= 0 {
		return nil, nil
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, nil
	}
	return rewriteZipIfNeeded(zr, maxBytes)
}

func rewriteZipIfNeeded(zr *zip.Reader, maxBytes int64) ([]byte, error) {
	needsRewrite := false
	for _, f := range zr.File {
		if strings.Contains(f.Name, `\`) {
			needsRewrite = true
			break
		}
	}
	if !needsRewrite {
		return nil, nil
	}
	if len(zr.File) > maxNormalizedEntries {
		return nil, fmt.Errorf("%w: too many zip entries (%d)", ErrMalformedPackage, len(zr.File))
	}
	if maxBytes <= 0 {
		maxBytes = DefaultLimits.MaxBytes
	}

	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	seen := make(map[string]struct{}, len(zr.File))
	remaining := maxBytes
	for _, f := range zr.File {
		name, err := normalizeEntryName(f.Name)
		if err != nil {
			_ = zw.Close()
			return nil, err
		}
		if strings.HasSuffix(name, "/") {
			continue // 目录条目不是 Part，重写时直接丢弃
		}
		if _, dup := seen[name]; dup {
			_ = zw.Close()
			return nil, fmt.Errorf("%w: duplicate entry after normalization %q", ErrMalformedPackage, name)
		}
		seen[name] = struct{}{}
		if f.UncompressedSize64 > uint64(remaining) {
			_ = zw.Close()
			return nil, ErrTooLarge
		}
		rc, err := f.Open()
		if err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("%w: open %q: %v", ErrMalformedPackage, f.Name, err)
		}
		hdr := &zip.FileHeader{Name: name, Method: f.Method, Modified: f.Modified}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			_ = rc.Close()
			_ = zw.Close()
			return nil, fmt.Errorf("%w: write %q: %v", ErrMalformedPackage, name, err)
		}
		// 头部声明的大小可能撒谎，复制时按实际字节再计一次。
		lr := &io.LimitedReader{R: rc, N: remaining + 1}
		n, copyErr := io.Copy(w, lr)
		_ = rc.Close()
		if n > remaining {
			_ = zw.Close()
			return nil, ErrTooLarge
		}
		if copyErr != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("%w: copy %q: %v", ErrMalformedPackage, name, copyErr)
		}
		remaining -= n
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("%w: close normalized zip: %v", ErrMalformedPackage, err)
	}
	return out.Bytes(), nil
}

// normalizeEntryName 规范化单个条目名：反斜杠转 "/" 后按 OPC 的保守子集校验。
// 只做分隔符替换，不折叠 "."/".."、不补前导斜杠——这些形态要么可疑要么有歧义。
func normalizeEntryName(name string) (string, error) {
	normalized := strings.ReplaceAll(name, `\`, "/")
	if normalized == "" {
		return "", fmt.Errorf("%w: empty entry name", ErrMalformedPackage)
	}
	if strings.HasPrefix(normalized, "/") {
		return "", fmt.Errorf("%w: absolute entry name %q", ErrMalformedPackage, name)
	}
	trimmed := strings.TrimSuffix(normalized, "/")
	if trimmed == "" {
		return "", fmt.Errorf("%w: invalid entry name %q", ErrMalformedPackage, name)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		switch {
		case seg == "":
			return "", fmt.Errorf("%w: empty segment in entry name %q", ErrMalformedPackage, name)
		case seg == "." || seg == "..":
			return "", fmt.Errorf("%w: dot segment in entry name %q", ErrMalformedPackage, name)
		case strings.Contains(seg, ":"):
			return "", fmt.Errorf("%w: drive/colon segment in entry name %q", ErrMalformedPackage, name)
		}
	}
	return normalized, nil
}
