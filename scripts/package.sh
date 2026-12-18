#!/usr/bin/env bash
# 构建单机二进制发行包（两种形态）：
#   dist/ppts-<version>-linux-amd64.tar.gz      完整包：自带静态 ffmpeg/ffprobe（带 libass），开箱即用
#   dist/ppts-<version>-linux-amd64-core.tar.gz 核心包：仅 ppts + 安装脚本，ffmpeg 由安装脚本装系统依赖
# 两者均附 .sha256。
#
# 正式发布流程：
#   git tag v2.0.1            # 语义化版本 tag（打在已提交的 HEAD 上）
#   scripts/package.sh        # 默认 both，一次产出两个包
# 未打 tag 时版本号退化为提交哈希（如 ppts-775563a-linux-amd64.tar.gz），仅用于测试包。
#
# 用法：
#   scripts/package.sh [version]      # version 缺省取 git describe，再缺省 dev
# 开关：
#   PACKAGE_VARIANT=core|full|both    # 默认 both；core 不下载/不打包 ffmpeg
#   SKIP_WEB=1     跳过前端构建（要求 web/dist/index.html 已存在）
#   SKIP_GO=1      跳过 Go 构建（要求 dist/.ppts-bin-<version> 已存在；跨平台打包用）
#   SKIP_FFMPEG=1  跳过 ffmpeg 下载（要求 build/ffmpeg/ffmpeg 与 ffprobe 已存在）；core 形态下自动忽略
set -euo pipefail

# 环境里的 http_proxy 可能指向已失效的代理（本机 docker 配置会注入），下载一律直连
unset http_proxy https_proxy HTTP_PROXY HTTPS_PROXY no_proxy NO_PROXY || true

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

VERSION="${1:-${VERSION:-}}"
if [[ -z "$VERSION" ]]; then
  VERSION="$(git describe --tags --always --dirty 2>/dev/null || echo dev)"
fi
# 规范化为纯语义化版本：v2.0.1 → 2.0.1；tag 后的额外提交 v2.0.1-3-gabc1234 → 2.0.1-3-gabc1234
VERSION="${VERSION#v}"
VARIANT="${PACKAGE_VARIANT:-both}"
case "$VARIANT" in
  core|full|both) ;;
  *) echo "[package] ERROR: PACKAGE_VARIANT 必须是 core|full|both，收到 '$VARIANT'" >&2; exit 1 ;;
esac

BASE_PKG="ppts-${VERSION}-linux-amd64"
FULL_PKG="$BASE_PKG"
CORE_PKG="${BASE_PKG}-core"
FFMPEG_URL="https://johnvansickle.com/ffmpeg/releases/ffmpeg-release-amd64-static.tar.xz"

log() { printf '[package] %s\n' "$*"; }

# ---------- 1. 前端 ----------
if [[ "${SKIP_WEB:-0}" != "1" || ! -f web/dist/index.html ]]; then
  log "构建前端 web/dist …"
  (cd web && npm ci && npm run build)
  # vite build 会清空 dist（含占位文件）；恢复 .gitkeep 保证 go:embed 始终可编译
  # 注意要写回原内容而不是 touch 空文件，否则工作区变 dirty 污染版本号
  git checkout -- web/dist/.gitkeep 2>/dev/null || touch web/dist/.gitkeep
else
  log "SKIP_WEB=1，沿用既有 web/dist"
fi

# ---------- 2. Go 二进制（两种形态共用；纯静态，单入口子命令，内嵌前端与迁移） ----------
LDFLAGS="-s -w -X main.version=${VERSION}"
BIN_TMP="dist/.ppts-bin-${VERSION}"
if [[ "${SKIP_GO:-0}" == "1" && -x "$BIN_TMP" ]]; then
  log "SKIP_GO=1，沿用已有 $BIN_TMP"
else
  log "构建 ppts（version=$VERSION）…"
  CGO_ENABLED=0 GOWORK=off go build -trimpath -ldflags "$LDFLAGS" -o "$BIN_TMP" ./cmd/ppts
fi

# ---------- 3. 静态 ffmpeg（仅完整包需要；带 libass，字幕烧录必需） ----------
NEED_FULL=0
[[ "$VARIANT" == full || "$VARIANT" == both ]] && NEED_FULL=1
if (( NEED_FULL )); then
  mkdir -p build
  if [[ "${SKIP_FFMPEG:-0}" != "1" || ! -x build/ffmpeg/ffmpeg ]]; then
    log "下载静态 ffmpeg …"
    curl -fSL --retry 3 "$FFMPEG_URL" -o build/ffmpeg-static.tar.xz
    rm -rf build/ffmpeg-*-static
    tar -xJf build/ffmpeg-static.tar.xz -C build
    mkdir -p build/ffmpeg
    install -m 0755 build/ffmpeg-*-static/ffmpeg build/ffmpeg/ffmpeg
    install -m 0755 build/ffmpeg-*-static/ffprobe build/ffmpeg/ffprobe
    # 压缩包与解压目录只在安装二进制时需要，留着就是每次构建多 200 MB
    rm -rf build/ffmpeg-*-static build/ffmpeg-static.tar.xz
  else
    log "SKIP_FFMPEG=1，沿用 build/ffmpeg 缓存"
  fi
  # 与 Dockerfile.worker 一致的护栏：缺 subtitles 滤镜 = 字幕烧录必然失败，打包直接报错
  # 注意先落变量再 grep：管道 + pipefail + grep -q 提前退出会让 ffmpeg 吃 SIGPIPE 造成误判
  ffmpeg_filters="$(build/ffmpeg/ffmpeg -hide_banner -filters 2>/dev/null)"
  grep -q "subtitles" <<<"$ffmpeg_filters" \
    || { echo "[package] ERROR: ffmpeg 缺 subtitles 滤镜（libass）" >&2; exit 1; }
  # 二进制完整性：曾出现下载被截断（file 报 missing section headers、执行即段错误），
  # 而旧校验只跑 ffmpeg -filters，漏检 ffprobe —— 结果 MP4 导出在 worker 里恒定失败。
  # 这里显式要求两者都能正常启动。
  build/ffmpeg/ffmpeg -version >/dev/null 2>&1 \
    || { echo "[package] ERROR: ffmpeg 无法运行（下载可能被截断）" >&2; exit 1; }
  build/ffmpeg/ffprobe -version >/dev/null 2>&1 \
    || { echo "[package] ERROR: ffprobe 无法运行（下载可能被截断）" >&2; exit 1; }
fi

# ---------- 4. 组装 stage + 归档 ----------
# with_ffmpeg=1 时把 build/ffmpeg 的两个静态二进制放进包；核心包跳过。
assemble_pkg() {
  local pkg="$1" with_ffmpeg="$2"
  local stage="dist/$pkg"
  rm -rf "$stage"
  mkdir -p "$stage/bin" "$stage/systemd" "$stage/migrations"
  install -m 0755 "$BIN_TMP" "$stage/bin/ppts"
  if (( with_ffmpeg )); then
    install -m 0755 build/ffmpeg/ffmpeg build/ffmpeg/ffprobe "$stage/bin/"
  fi
  install -m 0755 packaging/install.sh "$stage/install.sh"
  install -m 0644 packaging/config.env.example "$stage/config.env.example"
  install -m 0755 scripts/tls-renew.sh "$stage/tls-renew.sh"
  install -m 0644 packaging/ppts-api.service packaging/ppts-worker.service packaging/ppts-tls-renew.service packaging/ppts-tls-renew.timer "$stage/systemd/"
  # 迁移已内嵌进二进制（ppts migrate）；随包附 SQL 仅供 DBA 审阅/手工排查
  cp migrations/*.sql "$stage/migrations/"
  tar -czf "dist/$pkg.tar.gz" -C dist "$pkg"
  (cd dist && sha256sum "$pkg.tar.gz" > "$pkg.tar.gz.sha256")
  log "完成：dist/$pkg.tar.gz"
  ls -lh "dist/$pkg.tar.gz"
  rm -rf "$stage"
}

if [[ "$VARIANT" == core || "$VARIANT" == both ]]; then
  log "组装核心包（不含 ffmpeg，安装脚本走系统依赖）…"
  assemble_pkg "$CORE_PKG" 0
fi
if (( NEED_FULL )); then
  log "组装完整包（自带静态 ffmpeg/ffprobe）…"
  assemble_pkg "$FULL_PKG" 1
fi
rm -f "$BIN_TMP"

# ---------- 5. 收尾：不留暂存目录，旧包按份数滚动 ----------
# 暂存目录只是归档的中间态。留在 dist/ 里每次构建就多约 180 MB，
# 实测 9 次构建积到 2.2 GB —— 清理靠人记性迟早会忘，交给脚本。
for leftover in dist/ppts-*-linux-amd64 dist/ppts-*-linux-amd64-core; do
  [[ -d "$leftover" ]] && rm -rf "$leftover"
done

# 只保留最近 KEEP_PACKAGES 份发行包（默认 2）；设为 1 只留本次。
# 下限锁死 1：否则 0 会把刚打出来的包连同 sha256 一起删掉。
# 核心包与完整包分别计数，避免一类包把另一类的名额挤掉。
KEEP="${KEEP_PACKAGES:-2}"
(( KEEP >= 1 )) || KEEP=1
for pattern in dist/ppts-*-linux-amd64.tar.gz dist/ppts-*-linux-amd64-core.tar.gz; do
  mapfile -t stale < <(ls -1t $pattern 2>/dev/null | tail -n +"$((KEEP + 1))" || true)
  for f in "${stale[@]}"; do
    [[ -n "$f" ]] || continue
    rm -f "$f" "$f.sha256"
    log "清理旧包：$f"
  done
done
