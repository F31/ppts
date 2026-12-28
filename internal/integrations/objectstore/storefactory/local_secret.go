package storefactory

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// resolveLocalSecret 解析本地对象签名密钥：
//   - 显式设置时拒绝 CHANGE_ME 与弱密钥（<16 字符），防模板照搬；
//   - 未设置时在本机数据目录持久化一个随机生成的 32 字节密钥（0600），
//     保证默认 SQLite/local 部署开箱即可完成上传/下载签名且密钥不公开。
func resolveLocalSecret(localRoot, configured string) (string, error) {
	configured = strings.TrimSpace(configured)
	if configured != "" {
		if configured == "CHANGE_ME" || len(configured) < 16 {
			return "", errors.New("PPTS_OBJECT_SECRET is too weak or left as CHANGE_ME (require >= 16 characters)")
		}
		return configured, nil
	}
	if strings.TrimSpace(localRoot) == "" {
		return "", errors.New("objectstore: local root is required to store a generated signing secret")
	}
	abs, err := filepath.Abs(localRoot)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(abs, ".ppts-signing-secret")
	if raw, err := os.ReadFile(path); err == nil {
		s := strings.TrimSpace(string(raw))
		if len(s) >= 32 {
			_ = os.Chmod(path, 0o600)
			return s, nil
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	secret := hex.EncodeToString(buf)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		// 并发启动时另一进程已写入：读回同一个密钥。
		if raw, rerr := os.ReadFile(path); rerr == nil && len(strings.TrimSpace(string(raw))) >= 32 {
			return strings.TrimSpace(string(raw)), nil
		}
		return "", err
	}
	if err != nil {
		return "", err
	}
	_, werr := fmt.Fprint(f, secret)
	cerr := f.Close()
	_ = os.Chmod(path, 0o600)
	if werr != nil {
		return "", werr
	}
	if cerr != nil {
		return "", cerr
	}
	return secret, nil
}
