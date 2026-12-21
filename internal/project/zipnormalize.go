package project

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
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
// 触发条件：存在含反斜杠的条目名，或条目名不是合法 UTF-8（中文 Windows
// 打包工具写出的 GBK/GB18030 字节，golang.org/x/text 解码回退）。无需重写时返回 (nil, nil)，调用方沿用原字节；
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
		if strings.Contains(f.Name, `\`) || !utf8.ValidString(f.Name) {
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
		rawName := f.Name
		if !utf8.ValidString(rawName) {
			// 非 UTF-8 条目名（GBK/GB18030）：解码为 UTF-8 后再规范化，使
			// LibreOffice 能按关系里的 UTF-8 目标名找到部件（往返校验拒绝乱码）。
			decoded, ok := decodeGBKEntryName(rawName)
			if !ok {
				_ = zw.Close()
				return nil, fmt.Errorf("%w: entry name is not valid UTF-8 and not decodable as GBK/GB18030 (%q)", ErrMalformedPackage, rawName)
			}
			rawName = decoded
		}
		name, err := normalizeEntryName(rawName)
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
		// 头部声明的大小可能撒谎，按实际解压字节再计一次。
		lr := &io.LimitedReader{R: rc, N: remaining + 1}
		raw, readErr := io.ReadAll(lr)
		_ = rc.Close()
		if int64(len(raw)) > remaining {
			_ = zw.Close()
			return nil, ErrTooLarge
		}
		if readErr != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("%w: read %q: %v", ErrMalformedPackage, f.Name, readErr)
		}
		remaining -= int64(len(raw))

		// 必须用 CreateRaw 预填大小与 CRC：CreateHeader 一律给非目录条目加 data descriptor
		// （标志位 0x8），而 LibreOffice 的 ZIP 读取器不接受这种包（source file could not be loaded），
		// 解析能过、页面渲染却全失败。这里自行压缩并写确定的头部，与常见 ZIP 工具产出一致。
		method := f.Method
		if method != zip.Store && method != zip.Deflate {
			method = zip.Deflate
		}
		payload := raw
		if method == zip.Deflate {
			var cb bytes.Buffer
			fw, err := flate.NewWriter(&cb, flate.DefaultCompression)
			if err != nil {
				_ = zw.Close()
				return nil, fmt.Errorf("%w: init compressor for %q: %v", ErrMalformedPackage, name, err)
			}
			if _, err := fw.Write(raw); err != nil {
				_ = zw.Close()
				return nil, fmt.Errorf("%w: compress %q: %v", ErrMalformedPackage, name, err)
			}
			if err := fw.Close(); err != nil {
				_ = zw.Close()
				return nil, fmt.Errorf("%w: compress %q: %v", ErrMalformedPackage, name, err)
			}
			payload = cb.Bytes()
		}
		flags := f.Flags &^ 0x8 // 清除 data descriptor 位；其余（如 UTF-8 位）沿用
		if !isASCII(name) {
			flags |= 0x800 // 解码后的非 ASCII 名是 UTF-8，需显式置 UTF-8 标志位
		}
		hdr := &zip.FileHeader{
			Name:               name,
			Method:             method,
			Flags:              flags,
			CRC32:              crc32.ChecksumIEEE(raw),
			CompressedSize64:   uint64(len(payload)),
			UncompressedSize64: uint64(len(raw)),
			CreatorVersion:     20,
			ReaderVersion:      20,
		}
		if !f.Modified.IsZero() {
			hdr.SetModTime(f.Modified)
		}
		w, err := zw.CreateRaw(hdr)
		if err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("%w: write header %q: %v", ErrMalformedPackage, name, err)
		}
		if _, err := w.Write(payload); err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("%w: write %q: %v", ErrMalformedPackage, name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("%w: close normalized zip: %v", ErrMalformedPackage, err)
	}
	return out.Bytes(), nil
}

// decodeGBKEntryName 对非法 UTF-8 条目名按 GB18030（覆盖 GBK/GB2312/CP936）
// 解码，要求能无损回编码为原字节；失败返回 false。
func decodeGBKEntryName(name string) (string, bool) {
	out, err := simplifiedchinese.GB18030.NewDecoder().Bytes([]byte(name))
	if err != nil || len(out) == 0 || !utf8.Valid(out) {
		return "", false
	}
	back, err := simplifiedchinese.GB18030.NewEncoder().Bytes(out)
	if err != nil || !bytes.Equal(back, []byte(name)) {
		return "", false
	}
	return string(out), true
}

// isASCII 报告字符串是否全部为 ASCII 字节。
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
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
