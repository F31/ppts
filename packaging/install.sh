#!/usr/bin/env bash
# ppts 单机安装脚本（二进制分发形态）
#
# 用法：sudo ./install.sh
# 幂等：可重复执行；已存在的配置/账号/数据库不会被覆盖。
#
# 布局：
#   /opt/ppts/bin/          ppts（server/worker/migrate 子命令）；完整包另含 ffmpeg ffprobe
#   /etc/ppts/config.env    两个服务共用的环境配置（systemd EnvironmentFile）
#   /var/lib/ppts/          本地对象存储 + LibreOffice profile
#   systemd: ppts-api.service ppts-worker.service
#
# 两种发行包：
#   完整包：bin/ 自带静态 ffmpeg/ffprobe（带 libass），直接安装。
#   核心包：bin/ 只有 ppts；ffmpeg/ffprobe 从系统 PATH 探测，缺失则报错并给出安装指引。
#           ppts 运行时同样通过 PATH 或 PPTS_FFMPEG 定位，两者行为一致。
#
# 环境变量开关：
#   SKIP_DEPS=1    跳过系统依赖安装（离线/已装好依赖时）
#   SKIP_START=1   只安装文件与配置，不启动服务

set -euo pipefail

PREFIX=/opt/ppts
CONFIG_DIR=/etc/ppts
DATA_DIR=/var/lib/ppts
APP_USER=ppts
DB_NAME=ppts
DB_USER=ppts_app
SRC_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

log() { printf '[install] %s\n' "$*"; }
die() { printf '[install] ERROR: %s\n' "$*" >&2; exit 1; }

[[ $EUID -eq 0 ]] || die "请以 root 运行（sudo ./install.sh）"
[[ -x "$SRC_DIR/bin/ppts" ]] || die "未找到 bin/ppts，请在解压后的发行目录内运行"

# ---------- 1. 系统依赖 ----------
# LibreOffice（页面渲染）、poppler（PDF→PNG）、中文字体（字幕烧录）、PostgreSQL。
# ffmpeg/ffprobe 仅核心包需要随系统安装：完整包自带静态构建，无需重复装。
BUNDLED_FFMPEG=0
[[ -x "$SRC_DIR/bin/ffmpeg" && -x "$SRC_DIR/bin/ffprobe" ]] && BUNDLED_FFMPEG=1
if (( BUNDLED_FFMPEG )); then
  log "检测到完整包：ffmpeg/ffprobe 随包提供，跳过系统安装"
else
  log "检测到核心包：ffmpeg/ffprobe 将从系统安装"
fi

install_deps() {
  if command -v apt-get >/dev/null 2>&1; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq
    local pkgs=(libreoffice-impress-nogui poppler-utils fonts-wqy-zenhei postgresql)
    (( BUNDLED_FFMPEG )) || pkgs+=(ffmpeg)
    apt-get install -y --no-install-recommends "${pkgs[@]}"
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y libreoffice-impress poppler-utils wqy-zenhei-fonts postgresql-server ffmpeg
    # RHEL 系首次安装需初始化数据目录
    if [[ ! -d /var/lib/pgsql/data/base ]]; then
      postgresql-setup --initdb || /usr/bin/postgresql-setup --initdb
    fi
  else
    log "未识别的包管理器，跳过依赖安装；请自行确保 libreoffice-impress / poppler-utils / 中文字体 / postgresql 可用"
    (( BUNDLED_FFMPEG )) || log "核心包还需自行安装带 libass 的 ffmpeg 与 ffprobe，并确保在 PATH 中"
  fi
}
if [[ "${SKIP_DEPS:-0}" != "1" ]]; then
  log "安装系统依赖（LibreOffice / poppler / 中文字体 / PostgreSQL）…"
  install_deps
else
  log "SKIP_DEPS=1，跳过系统依赖安装"
fi

# ---------- 2. 账号与目录 ----------
if ! id -u "$APP_USER" >/dev/null 2>&1; then
  useradd --system --no-create-home --shell /usr/sbin/nologin "$APP_USER"
  log "创建系统账号 $APP_USER"
fi
install -d -m 0755 "$PREFIX/bin"
install -d -m 0750 -o "$APP_USER" -g "$APP_USER" "$DATA_DIR" "$DATA_DIR/objects"

# ---------- 3. 安装二进制 ----------
install -m 0755 "$SRC_DIR/bin/ppts" "$PREFIX/bin/"
if (( BUNDLED_FFMPEG )); then
  # 完整包：随包附带的静态构建（打包时已校验 libass 与可执行性）
  install -m 0755 "$SRC_DIR/bin/ffmpeg" "$SRC_DIR/bin/ffprobe" "$PREFIX/bin/"
  log "二进制安装到 $PREFIX/bin（含随包 ffmpeg/ffprobe）"
else
  # 核心包：ppts 通过 PATH 或 PPTS_FFMPEG 定位 ffmpeg，两者都必须可用。
  # 缺 ffprobe 会让 MP4 导出在 worker 里恒定失败（历史事故），所以两个都要校验。
  FFMPEG_BIN="$(command -v ffmpeg || true)"
  FFPROBE_BIN="$(command -v ffprobe || true)"
  if [[ -z "$FFMPEG_BIN" || -z "$FFPROBE_BIN" ]]; then
    die $'核心包需要系统提供 ffmpeg 与 ffprobe（当前：ffmpeg='"${FFMPEG_BIN:-缺失}"$' ffprobe='"${FFPROBE_BIN:-缺失}"$'）。\n   Debian/Ubuntu: sudo apt-get install -y ffmpeg\n   RHEL/Fedora:   sudo dnf install -y ffmpeg\n   装完重新运行本脚本；或使用自带 ffmpeg 的完整包。'
  fi
  # 字幕烧录依赖 libass（subtitles 滤镜）。缺失时不静默继续——否则 MP4 会没有字幕。
  if ! "$FFMPEG_BIN" -hide_banner -filters 2>/dev/null | grep -qw subtitles; then
    die $'系统 ffmpeg（'"$FFMPEG_BIN"$'）缺少 subtitles 滤镜（libass），MP4 字幕烧录不可用。\n   请安装带 libass 的 ffmpeg，或改用自带静态 ffmpeg 的完整包。'
  fi
  log "二进制安装到 $PREFIX/bin（ffmpeg=$FFMPEG_BIN ffprobe=$FFPROBE_BIN，libass 已校验）"
fi

# ---------- 4. 配置（已存在则不覆盖） ----------
# 先确保 PostgreSQL 已启动，否则下面的在线集群端口探测会落空
systemctl enable --now postgresql >/dev/null 2>&1 || service postgresql start || true

# 本机集群端口未必是 5432（多实例并存时会顺延）；优先探测在线集群端口
PG_PORT="${PGPORT:-}"
if [[ -z "$PG_PORT" ]] && command -v pg_lsclusters >/dev/null 2>&1; then
  PG_PORT="$(pg_lsclusters -h | awk '$4 == "online" { print $3; exit }')"
fi
PG_PORT="${PG_PORT:-5432}"

if [[ ! -f "$CONFIG_DIR/config.env" ]]; then
  install -d -m 0750 "$CONFIG_DIR"
  DB_PW="$(openssl rand -base64 24 | tr -d '/+=' | head -c 32)"
  SCHED_PW="$(openssl rand -base64 24 | tr -d '/+=' | head -c 32)"
  OBJ_SECRET="$(openssl rand -base64 32)"
  JWT_SECRET="$(openssl rand -base64 32)"
  PEPPER="$(openssl rand -base64 32)"
  GW_KEY="$(openssl rand -base64 32)"
  sed -e "s|^PPTS_DATABASE_URL=.*|PPTS_DATABASE_URL=postgres://$DB_USER:$DB_PW@127.0.0.1:$PG_PORT/$DB_NAME?sslmode=disable|" \
      -e "s|^PPTS_SCHEDULER_DATABASE_URL=.*|PPTS_SCHEDULER_DATABASE_URL=postgres://ppts_scheduler:$SCHED_PW@127.0.0.1:$PG_PORT/$DB_NAME?sslmode=disable|" \
      -e "s|^PPTS_OBJECT_SECRET=.*|PPTS_OBJECT_SECRET=$OBJ_SECRET|" \
      -e "s|^PPTS_JWT_SECRET=.*|PPTS_JWT_SECRET=$JWT_SECRET|" \
      -e "s|^PPTS_PASSWORD_PEPPER=.*|PPTS_PASSWORD_PEPPER=$PEPPER|" \
      -e "s|^PPTS_GATEWAY_AES_KEY_BASE64=.*|PPTS_GATEWAY_AES_KEY_BASE64=$GW_KEY|" \
      "$SRC_DIR/config.env.example" > "$CONFIG_DIR/config.env"
  chmod 0640 "$CONFIG_DIR/config.env"
  chown root:"$APP_USER" "$CONFIG_DIR/config.env"
  log "生成配置 $CONFIG_DIR/config.env（数据库口令与密钥已随机化）"
else
  DB_PW="$(sed -n 's|^PPTS_DATABASE_URL=postgres://'"$DB_USER"':\([^@]*\)@.*|\1|p' "$CONFIG_DIR/config.env")"
  SCHED_PW="$(sed -n 's|^PPTS_SCHEDULER_DATABASE_URL=postgres://ppts_scheduler:\([^@]*\)@.*|\1|p' "$CONFIG_DIR/config.env")"
  # 老版本配置缺调度账号行：补生成并追加（ADR-018，worker 跨租户领取任务必需）
  if [[ -z "$SCHED_PW" ]]; then
    SCHED_PW="$(openssl rand -base64 24 | tr -d '/+=' | head -c 32)"
    printf 'PPTS_SCHEDULER_DATABASE_URL=postgres://ppts_scheduler:%s@127.0.0.1:%s/%s?sslmode=disable\n' \
      "$SCHED_PW" "$PG_PORT" "$DB_NAME" >> "$CONFIG_DIR/config.env"
    log "既存配置缺少 PPTS_SCHEDULER_DATABASE_URL，已补生成"
  fi
  # 老配置缺网关 AES 密钥：补生成（缺密钥时 /api/model-gateways 全部 503，首页模型卡片报错）
  if ! grep -q '^PPTS_GATEWAY_AES_KEY_BASE64=.\+' "$CONFIG_DIR/config.env"; then
    GW_KEY="$(openssl rand -base64 32)"
    if grep -q '^PPTS_GATEWAY_AES_KEY_BASE64=' "$CONFIG_DIR/config.env"; then
      sed -i "s|^PPTS_GATEWAY_AES_KEY_BASE64=.*|PPTS_GATEWAY_AES_KEY_BASE64=$GW_KEY|" "$CONFIG_DIR/config.env"
    else
      printf 'PPTS_GATEWAY_AES_KEY_BASE64=%s\n' "$GW_KEY" >> "$CONFIG_DIR/config.env"
    fi
    log "既存配置缺少 PPTS_GATEWAY_AES_KEY_BASE64，已补生成"
  fi
  log "保留既有配置 $CONFIG_DIR/config.env"
fi

# ---------- 5. PostgreSQL：建库建号 + 迁移 ----------
pg_exec() { sudo -u postgres psql -p "$PG_PORT" -v ON_ERROR_STOP=1 -qAt -c "$1"; }

if ! sudo -u postgres psql -p "$PG_PORT" -lqtA | grep -q "^$DB_NAME|"; then
  sudo -u postgres createdb -p "$PG_PORT" "$DB_NAME"
  log "创建数据库 $DB_NAME"
fi

# 迁移（含建角色 ppts_app/ppts_migrator 与 pgcrypto 扩展）需要 superuser，走本地 socket peer 认证。
sudo -u postgres env PPTS_MIGRATE_DATABASE_URL="postgres:///$DB_NAME?host=/var/run/postgresql&port=$PG_PORT" \
  "$PREFIX/bin/ppts" migrate
# 统一运行账号口令（角色可能由迁移创建，也可能由旧配置保留）。
# 注意：SQLite 单租户配置里没有 PG 口令，此时**必须跳过** ALTER ROLE——
# 空口令会把角色口令清掉，回退 PG 模式时全部连接失败。
if [[ -n "$DB_PW" ]]; then
  pg_exec "ALTER ROLE $DB_USER LOGIN PASSWORD '$DB_PW';"
else
  log "配置非 PostgreSQL 模式（无运行账号口令），跳过 ALTER ROLE $DB_USER"
fi
# 调度账号口令（角色由 0013 迁移创建；worker 跨租户领取任务走 PPTS_SCHEDULER_DATABASE_URL）
if [[ -n "$SCHED_PW" ]]; then
  pg_exec "ALTER ROLE ppts_scheduler LOGIN PASSWORD '$SCHED_PW';"
  log "数据库迁移完成，运行账号 $DB_USER / ppts_scheduler 口令已同步"
else
  log "数据库迁移完成（未同步 PG 角色口令）"
fi

# ---------- 6. systemd ----------
install -m 0644 "$SRC_DIR/systemd/ppts-api.service" "$SRC_DIR/systemd/ppts-worker.service" /etc/systemd/system/
# TLS 续期是可选运维件：只有发行目录带了脚本与 unit 才安装；首次签发证书仍需人工完成。
if [[ -f "$SRC_DIR/tls-renew.sh" ]]; then
  install -m 0755 "$SRC_DIR/tls-renew.sh" /usr/local/sbin/ppts-tls-renew.sh
fi
if [[ -f "$SRC_DIR/systemd/ppts-tls-renew.service" ]]; then
  install -m 0644 "$SRC_DIR/systemd/ppts-tls-renew.service" "$SRC_DIR/systemd/ppts-tls-renew.timer" /etc/systemd/system/
fi
systemctl daemon-reload
if [[ -x /usr/local/bin/lego && -d /etc/lego/certificates ]]; then
  systemctl enable --now ppts-tls-renew.timer
  log "TLS 续期定时器已启用（ppts-tls-renew.timer）"
else
  log "未安装 lego 或 /etc/lego/certificates：TLS 续期定时器未启用（首次证书需人工签发）"
fi
if [[ "${SKIP_START:-0}" != "1" ]]; then
  systemctl enable ppts-api ppts-worker >/dev/null
  # 用 restart 而非 enable --now：重复安装（升级二进制/变更配置）时也须让服务吃到新状态
  systemctl restart ppts-api ppts-worker
  log "服务已启动：systemctl status ppts-api ppts-worker"
else
  log "SKIP_START=1，未启动服务；手动执行 systemctl enable --now ppts-api ppts-worker"
fi

ADDR="$(sed -n 's|^PPTS_HTTP_ADDR=||p' "$CONFIG_DIR/config.env")"
PORT="${ADDR##*:}"

# ---------- 7. 默认管理员账号 ----------
# 发行版不预置任何账号（迁移里无 seed）；首次安装创建 admin@ppts.local + 随机口令，
# 凭据落 $CONFIG_DIR/admin-credentials（0600，仅 root 可读）。重复安装凭据文件已存在则跳过。
ADMIN_CREDS="$CONFIG_DIR/admin-credentials"
if [[ "${SKIP_START:-0}" != "1" && ! -f "$ADMIN_CREDS" ]]; then
  ADMIN_EMAIL="admin@ppts.local"
  ADMIN_PW="$(openssl rand -base64 18 | tr -d '/+=' | head -c 20)"
  # 等 API 就绪再注册（最长 30s）
  for _ in $(seq 1 30); do
    curl -sf -o /dev/null "http://127.0.0.1:${PORT:-8080}/healthz" && break
    sleep 1
  done
  # 自托管默认管理员属组织账号（可邀请成员）：必须显式声明 account_type，
  # 且组织账号需合规的 org_name（后端不做缺失兜底）。
  if curl -sf -X POST "http://127.0.0.1:${PORT:-8080}/auth/register" \
      -H 'Content-Type: application/json' \
      -d "{\"email\":\"$ADMIN_EMAIL\",\"password\":\"$ADMIN_PW\",\"account_type\":\"organization\",\"org_name\":\"PPTS\"}" -o /dev/null; then
    install -m 0600 /dev/null "$ADMIN_CREDS"
    printf 'email=%s\npassword=%s\n' "$ADMIN_EMAIL" "$ADMIN_PW" > "$ADMIN_CREDS"
    log "默认管理员已创建：$ADMIN_EMAIL（口令见 $ADMIN_CREDS，首次登录后请尽快修改）"
  else
    log "WARN: 默认管理员创建失败（服务未就绪或账号已存在）；可手动 POST /auth/register 注册"
  fi
fi

log "安装完成。控制台: http://<本机地址>:${PORT:-8080}/  健康检查: http://127.0.0.1:${PORT:-8080}/healthz"
