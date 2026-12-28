#!/usr/bin/env bash
# 新版原型 UI 的一键真机冒烟（独立 SQLite 库 + fake TTS worker + 无头 Chrome，不依赖外部 LLM/TTS 服务）。
#
# 流程：构建后端/前端（可选）→ 起 server/worker → 种子项目与真实配音时间轴 → CDP 驱动 Chrome 验收 → 清理进程。
# 覆盖脚本：prototype_seed.mjs + prototype_smoke.mjs（复用同目录 cdp.mjs，零 npm 浏览器依赖）。
#
# 用法：
#   bash scripts/e2e/prototype_ui_live.sh
# 常用可选环境变量：
#   PPTS_PORT=38091       后端监听端口
#   CDP_PORT=9337         Chrome 远程调试端口
#   PPTS_BIN=/path/ppts   复用已编译后端二进制（跳过 go build）
#   BUILD_WEB=0           跳过前端构建（默认 1，跑完整 npm run build 门禁）
#   CHROME_BIN=chromium   指定 Chrome/Chromium 可执行文件
#   KEEP_WORK=1           失败后或运行后保留 tmp/prototype-ui-e2e 目录与日志
#   REUSE_SERVER=1        复用 BASE_URL 已在运行的后端（配合 BASE_URL 使用，不启动新 server/worker）
#   REUSE_CHROME=1        复用 CDP_PORT 上已启动的 Chrome（不启动新浏览器进程）
set -euo pipefail
cd "$(dirname "$0")/../.."
ROOT=$PWD

PPTS_PORT=${PPTS_PORT:-38091}
CDP_PORT=${CDP_PORT:-9337}
WORK=${WORK:-tmp/prototype-ui-e2e}
DECK=${DECK:-testdata/corpus/generated/s101.pptx}
BUILD_WEB=${BUILD_WEB:-1}
KEEP_WORK=${KEEP_WORK:-0}

PY=python3
command -v python3 >/dev/null 2>&1 || PY=python

rm -rf "$WORK"
mkdir -p "$WORK/data" "$WORK/objects" "$WORK/logs"
WORK_ABS=$($PY -c "import os,sys;print(os.path.abspath(sys.argv[1]).replace(os.sep,'/'))" "$WORK")
GWKEY=$($PY -c "import base64;print(base64.b64encode(b'0123456789abcdef0123456789abcdef').decode())")

PIDS=()
cleanup() {
  local code=$?
  for pid in "${PIDS[@]:-}"; do
    [ -n "$pid" ] && kill "$pid" 2>/dev/null || true
  done
  sleep 1
  for pid in "${PIDS[@]:-}"; do
    [ -n "$pid" ] && kill -9 "$pid" 2>/dev/null || true
  done
  if [ "$code" -ne 0 ]; then
    echo "---- server log tail ----" >&2
    tail -30 "$WORK/logs/server.log" 2>/dev/null >&2 || true
    echo "---- worker log tail ----" >&2
    tail -20 "$WORK/logs/worker.log" 2>/dev/null >&2 || true
  fi
  if [ "$KEEP_WORK" != "1" ]; then
    rm -rf "$WORK"
  fi
  exit "$code"
}
trap cleanup EXIT

if [ "${REUSE_SERVER:-0}" != "1" ]; then
  if [ -z "${PPTS_BIN:-}" ]; then
    echo "== go build ./cmd/ppts"
    go build -o "$WORK_ABS/ppts-bin" ./cmd/ppts
    PPTS_BIN="$WORK_ABS/ppts-bin"
  fi
  if [ "$BUILD_WEB" = "1" ] || [ ! -f web/dist/index.html ]; then
    echo "== web npm run build"
    (cd web && npm run build)
  fi

  export PPTS_DB_DRIVER=sqlite PPTS_DATABASE_URL="$WORK_ABS/data/ppts.db"
  export PPTS_HTTP_ADDR="127.0.0.1:$PPTS_PORT" PPTS_AUTH_DEV_HEADERS=true
  export PPTS_GATEWAY_AES_KEY_BASE64="$GWKEY" PPTS_WEB_ROOT="$ROOT/web/dist"
  export PPTS_OBJECT_BACKEND=local PPTS_OBJECT_ROOT="$WORK_ABS/objects"
  export PPTS_OBJECT_SECRET="e2e-secret-0123456789abcdef01234567"
  export PPTS_LLM_PROVIDER=none

  echo "== start server on $PPTS_PORT"
  "$PPTS_BIN" server > "$WORK/logs/server.log" 2>&1 &
  PIDS+=($!)
  for i in $(seq 1 60); do
    curl -sf "http://127.0.0.1:$PPTS_PORT/auth/config" 2>/dev/null | grep -q '"local":true' && break
    sleep 0.5
  done
  curl -sf "http://127.0.0.1:$PPTS_PORT/auth/config" 2>/dev/null | grep -q '"local":true'

  echo "== start worker (fake TTS)"
  PPTS_TTS_PROVIDER=fake "$PPTS_BIN" worker > "$WORK/logs/worker.log" 2>&1 &
  PIDS+=($!)
  export BASE_URL="http://127.0.0.1:$PPTS_PORT"
else
  export BASE_URL="${BASE_URL:-http://127.0.0.1:$PPTS_PORT}"
fi

if [ "${REUSE_CHROME:-0}" != "1" ]; then
  if ! curl -sf "http://127.0.0.1:$CDP_PORT/json/version" >/dev/null 2>&1; then
    if [ -z "${CHROME_BIN:-}" ]; then
      for cand in google-chrome chromium chromium-browser chrome; do
        if command -v "$cand" >/dev/null 2>&1; then CHROME_BIN=$(command -v "$cand"); break; fi
      done
    fi
    [ -n "${CHROME_BIN:-}" ] || { echo "找不到 Chrome/Chromium，请用 CHROME_BIN 指定或先启动带 --remote-debugging-port 的浏览器" >&2; exit 1; }
    echo "== start headless Chrome on CDP $CDP_PORT"
    "$CHROME_BIN" --headless=new --no-sandbox --disable-gpu --hide-scrollbars --no-first-run \
      --autoplay-policy=no-user-gesture-required --remote-debugging-address=127.0.0.1 \
      --remote-debugging-port="$CDP_PORT" --user-data-dir="$WORK_ABS/chrome-profile" about:blank \
      > "$WORK/logs/chrome.log" 2>&1 &
    PIDS+=($!)
    for i in $(seq 1 40); do
      curl -sf "http://127.0.0.1:$CDP_PORT/json/version" >/dev/null 2>&1 && break
      sleep 0.5
    done
  fi
fi

export CDP_PORT SEED_JSON="$WORK_ABS/seed.json"
node scripts/e2e/prototype_seed.mjs
SMOKE_MOCK_MESSAGES=${SMOKE_MOCK_MESSAGES:-1} node scripts/e2e/prototype_smoke.mjs
echo "== prototype UI live E2E passed (work=$WORK_ABS)"
