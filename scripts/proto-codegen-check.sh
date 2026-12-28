#!/usr/bin/env bash
# 验证 proto 契约可复现生成且已提交的 gen/ 无漂移（另跑 buf lint）。
# 本机缺 buf / protoc-gen-go / protoc-gen-connect-go 时按固定版本自动安装到临时 GOBIN，不污染系统 PATH。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BUF_VERSION="${PPTS_BUF_VERSION:-v1.73.0}"
PROTOC_GEN_GO_VERSION="${PPTS_PROTOC_GEN_GO_VERSION:-v1.36.12}"
PROTOC_GEN_CONNECT_GO_VERSION="${PPTS_PROTOC_GEN_CONNECT_GO_VERSION:-v1.21.0}"

TMP_DIR="$(mktemp -d)"
cleanup() { rm -rf "$TMP_DIR"; }
trap cleanup EXIT

export GOBIN="$TMP_DIR/bin"
export PATH="$GOBIN:$PATH"
mkdir -p "$GOBIN"

if ! command -v buf >/dev/null 2>&1; then
  echo "proto-check: installing buf $BUF_VERSION into temp GOBIN"
  go install "github.com/bufbuild/buf/cmd/buf@$BUF_VERSION"
fi
if ! command -v protoc-gen-go >/dev/null 2>&1; then
  echo "proto-check: installing protoc-gen-go $PROTOC_GEN_GO_VERSION"
  go install "google.golang.org/protobuf/cmd/protoc-gen-go@$PROTOC_GEN_GO_VERSION"
fi
if ! command -v protoc-gen-connect-go >/dev/null 2>&1; then
  echo "proto-check: installing protoc-gen-connect-go $PROTOC_GEN_CONNECT_GO_VERSION"
  go install "connectrpc.com/connect/cmd/protoc-gen-connect-go@$PROTOC_GEN_CONNECT_GO_VERSION"
fi

(
  cd "$ROOT/proto"
  buf lint
)

# 在临时目录完整复制 proto/，并把生成物输出到临时 gen/ 与仓库 gen/ 做字节级 diff：
# 原样调用 `buf generate --template buf.gen.yaml .`，避免 clean:true 直接改写仓库目录。
mkdir -p "$TMP_DIR/work/gen"
cp -r "$ROOT/proto" "$TMP_DIR/work/proto"
(
  cd "$TMP_DIR/work/proto"
  buf generate --template buf.gen.yaml .
)

diff -ru "$ROOT/gen" "$TMP_DIR/work/gen"
echo "proto-check: lint OK, generated code matches committed gen/ byte-for-byte"
