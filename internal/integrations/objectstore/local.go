package objectstore

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// localScheme 是本地适配器的签名链接协议。开发档 API 可将该链接映射为
// "校验令牌 → 读取 root 下对象"的本地下载/上传端点；不支持 HTTP 直连。
const localScheme = "local"

// LocalFS 是单机开发/测试用的本地文件系统适配器（V4.0 §12.4"本地文件系统"）。
// 不用于多节点生产部署。文件路径完全由 ObjectKey 段拼接，配合 keys.go 的
// 字符白名单天然阻断路径穿越；这里再做一次 root 边界校验兜底。
type LocalFS struct {
	root   string
	signer *Signer
	// renameHook 只给测试用：模拟 rename 失败（跨盘 EXDEV、目标被独占句柄占用），
	// 验证拷贝回退。nil 时用 os.Rename。
	renameHook func(oldname, newname string) error
}

// NewLocal 创建本地适配器。secret 为空时 SignedURL 显式返回不支持。
func NewLocal(root string, secret []byte) *LocalFS {
	return &LocalFS{root: root, signer: NewSigner(secret)}
}

// Ping 探测本地对象根目录是否可用，供健康检查调用（见 api.DependencyPinger）。
//
// 只 Stat 是不够的：根目录存在但只读/ACL 变更时 Put 会全部失败，而 Stat 仍然成功，
// 探活会报"健康"。因此额外做一次"建临时文件再删除"的写入往返——本地文件系统上
// 这个开销可以忽略，换来的是探活结论与真实写入能力一致。
//
// 临时文件名带 pid 与纳秒时间戳：多进程同时探活时互不干扰，也不会误删他人文件。
func (l *LocalFS) Ping(_ context.Context) error {
	info, err := os.Stat(l.root)
	if err != nil {
		return fmt.Errorf("objectstore: local root %q: %w", l.root, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("objectstore: local root %q is not a directory", l.root)
	}
	probe := filepath.Join(l.root, fmt.Sprintf(".healthz-%d-%d", os.Getpid(), time.Now().UnixNano()))
	f, err := os.Create(probe)
	if err != nil {
		return fmt.Errorf("objectstore: local root %q not writable: %w", l.root, err)
	}
	// 关闭失败同样要当作探测失败（可能是磁盘满导致的 flush 错误），但它不能掩盖已有的 err。
	if cerr := f.Close(); cerr != nil && err == nil {
		err = cerr
	}
	if rerr := os.Remove(probe); rerr != nil && err == nil {
		err = rerr
	}
	if err != nil {
		return fmt.Errorf("objectstore: local root %q write probe failed: %w", l.root, err)
	}
	return nil
}

// pathFor 将 ObjectKey 映射为 root 内文件路径；解析后强制落在 root 之内。
func (l *LocalFS) pathFor(key ObjectKey) (string, error) {
	if err := key.Validate(); err != nil {
		return "", err
	}
	full := filepath.Join(l.root, filepath.FromSlash(key.String()))
	rel, err := filepath.Rel(l.root, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("%w: path escapes root", ErrKeyInvalid)
	}
	return full, nil
}

// Put 写对象（覆盖同键旧对象）。调用方保证 key 的租户/项目前缀已获授权。
// 采用「临时文件 + rename」原子替换：并发读（如导出读取共享音频缓存）不会读到半截文件，
// 避免因读到截断对象导致下游（ffprobe 校验等）间歇性失败。
func (l *LocalFS) Put(_ context.Context, key ObjectKey, r io.Reader, meta ObjectMeta) error {
	full, err := l.pathFor(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".ppts-put-*")
	if err != nil {
		return err
	}
	if _, err := io.Copy(tmp, r); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	// rename 同目录内原子替换；保留 mode 权限。
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), full); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}

// PutFile 从本地文件路径发布对象（可选能力 FilePublisher）：同盘直接
// rename 发布；跨盘或 rename 被拒时退回与 Put 相同的拷贝路径。
//
// 同一盘上 rename 只动目录项：发布一个大成品从「读一遍 + 写一遍」变成零字节搬运。
// rename 失败的典型原因是跨盘（EXDEV / ERROR_NOT_SAME_DEVICE——产物临时目录与
// 对象根不在一个卷）或目标被无 share-delete 的句柄占用；这两种情况拷贝都仍然可行，
// 所以统一退回 Put，语义（临时文件 + rename 原子替换、0644 权限）不变。
//
// 成功走 rename 时调用方磁盘上的原路径已不存在；调用方对 path 的清理（os.Remove）
// 依接口约定是幂等的，无需感知走了哪条路。
func (l *LocalFS) PutFile(_ context.Context, key ObjectKey, path string, meta ObjectMeta) error {
	full, err := l.pathFor(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	// 权限对齐 Put：产物临时文件是 0600，直接 rename 会把这个权限带进对象根。
	if err := os.Chmod(path, 0o644); err != nil {
		return err
	}
	rename := os.Rename
	if l.renameHook != nil {
		rename = l.renameHook
	}
	if err := rename(path, full); err == nil {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return l.Put(context.Background(), key, f, meta)
}

// Get 读对象。对象不存在返回 ErrObjectNotFound。
func (l *LocalFS) Get(_ context.Context, key ObjectKey) (io.ReadCloser, ObjectMeta, error) {
	full, err := l.pathFor(key)
	if err != nil {
		return nil, ObjectMeta{}, err
	}
	f, err := os.Open(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ObjectMeta{}, ErrObjectNotFound
		}
		return nil, ObjectMeta{}, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, ObjectMeta{}, err
	}
	return f, ObjectMeta{Size: st.Size(), ContentType: localContentType(full)}, nil
}

// Delete 删对象；对象不存在时按幂等处理（不报错）。
func (l *LocalFS) Delete(_ context.Context, key ObjectKey) error {
	full, err := l.pathFor(key)
	if err != nil {
		return err
	}
	err = os.Remove(full)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// SignedURL 生成 local:// 协议链接，内嵌绑定 (key, op, ttl) 的令牌。
// 使用方式：解析链接 → Verify 令牌 → 校验 op → 按 key 读写对象。
func (l *LocalFS) SignedURL(_ context.Context, key ObjectKey, op Operation, ttl time.Duration) (string, error) {
	if l.signer == nil || len(l.signer.secret) == 0 {
		return "", fmt.Errorf("%w: local backend requires a signer secret for signed URLs", ErrOperationNotSupported)
	}
	token, err := l.signer.Sign(key.TenantID, key, op, ttl)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	q.Set("token", token)
	q.Set("op", string(op))
	return (&url.URL{Scheme: localScheme, Host: "object", Path: key.String(), RawQuery: q.Encode()}).String(), nil
}

// ParseSignedURL 解析本地签名链接并校验，返回其绑定的键与操作。
// 供开发档 API 的本地直连端点使用；生产后端由 S3 原生预签名替代。
func (l *LocalFS) ParseSignedURL(raw string) (ObjectKey, Operation, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != localScheme {
		return ObjectKey{}, "", ErrSignatureInvalid
	}
	token := u.Query().Get("token")
	if token == "" {
		return ObjectKey{}, "", ErrSignatureInvalid
	}
	key, op, err := l.signer.Verify(token)
	if err != nil {
		return ObjectKey{}, "", err
	}
	// 链接路径与令牌绑定键必须一致，防止换键。url.Parse 会给 path 加前导 "/"。
	if strings.TrimPrefix(u.Path, "/") != key.String() {
		return ObjectKey{}, "", ErrSignatureInvalid
	}
	return key, op, nil
}

// ApplyLifecyclePolicy 本地适配器不支持生命周期分层，显式返回不支持。
func (l *LocalFS) ApplyLifecyclePolicy(context.Context, string, LifecyclePolicy) error {
	return ErrOperationNotSupported
}
