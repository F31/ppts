package objectstore

import (
	"fmt"
	"io"

	"github.com/F31/ppts/internal/config"
)

// envelopeMaxPlaintextBytes 限制单次信封加解密在内存中缓冲的明文上限（默认 256 MiB），
// 防止超大文件并发 Put/Get 时全量 io.ReadAll 把进程内存打爆。
func envelopeMaxPlaintextBytes() int64 {
	n := config.Int64("PPTS_ENVELOPE_MAX_BYTES", 256<<20)
	if n <= 0 {
		n = 256 << 20
	}
	return n
}

func readEnvelopePlaintext(r io.Reader) ([]byte, error) {
	limit := envelopeMaxPlaintextBytes()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("objectstore: envelope object exceeds in-memory limit %d bytes", limit)
	}
	return data, nil
}
