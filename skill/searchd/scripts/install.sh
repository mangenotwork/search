#!/usr/bin/env bash
#
# searchd 一键安装/部署（Linux / macOS）
#
# 四种模式：
#   go       默认。用 Go 环境从源码编译（需要 go 1.22+）
#   binary   使用已有二进制（--binary 指定）
#   docker   构建镜像并 docker run（配置与数据挂载到宿主机）
#   compose  生成 compose 文件并 docker compose up -d（同样挂载）
#
# 自动完成：目录准备 → 取得二进制/镜像 → 生成 config.yaml → 启动 → /healthz 自检 → 输出接入信息
#
# 示例：
#   ./install.sh                                   # go 模式，端口 18888，目录 ./searchd-deploy
#   ./install.sh --port 19000 --with-token          # 换端口 + 自动生成 token
#   ./install.sh --mode docker --install-dir /opt/searchd
#   ./install.sh --mode go --no-start               # 只编译与生成配置
#
set -euo pipefail

MODE="go"
INSTALL_DIR=""
DATA_DIR=""
PORT=18888
BIND="127.0.0.1"
WITH_TOKEN=0
TOKEN=""
REPO=""
BINARY=""
CONTAINER="searchd"
IMAGE="searchd:local"
FORCE=0
NO_START=0
WAIT=20

usage() {
  sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'
  exit "${1:-0}"
}

while [ $# -gt 0 ]; do
  case "$1" in
    --mode) MODE="$2"; shift 2 ;;
    --install-dir) INSTALL_DIR="$2"; shift 2 ;;
    --data-dir) DATA_DIR="$2"; shift 2 ;;
    --port) PORT="$2"; shift 2 ;;
    --bind) BIND="$2"; shift 2 ;;
    --bind-all) BIND="0.0.0.0"; shift ;;
    --with-token) WITH_TOKEN=1; shift ;;
    --token) TOKEN="$2"; shift 2 ;;
    --repo) REPO="$2"; shift 2 ;;
    --binary) BINARY="$2"; shift 2 ;;
    --container) CONTAINER="$2"; shift 2 ;;
    --image) IMAGE="$2"; shift 2 ;;
    --force) FORCE=1; shift ;;
    --no-start) NO_START=1; shift ;;
    --wait) WAIT="$2"; shift 2 ;;
    -h|--help) usage 0 ;;
    *) echo "未知参数: $1（用 --help 查看用法）" >&2; exit 1 ;;
  esac
done

case "$MODE" in
  go|binary|docker|compose) ;;
  *) echo "非法模式: $MODE（可选 go|binary|docker|compose）" >&2; exit 1 ;;
esac

say()  { printf '%s\n' "$*"; }
step() { printf '  * %s\n' "$*"; }
fail() {
  printf '\n部署失败: %s\n' "$1" >&2
  if [ -n "${2:-}" ]; then printf '建议: %s\n' "$2" >&2; fi
  exit 1
}
has() { command -v "$1" >/dev/null 2>&1; }

if [ -z "$INSTALL_DIR" ]; then INSTALL_DIR="$(pwd)/searchd-deploy"; fi
mkdir -p "$INSTALL_DIR"
INSTALL_DIR="$(cd "$INSTALL_DIR" && pwd)"
if [ -z "$DATA_DIR" ]; then DATA_DIR="$INSTALL_DIR/data"; fi
mkdir -p "$DATA_DIR"
DATA_DIR="$(cd "$DATA_DIR" && pwd)"

CONFIG="$INSTALL_DIR/config.yaml"
LOG="$INSTALL_DIR/searchd.log"
ERR="$INSTALL_DIR/searchd.err.log"
PIDFILE="$INSTALL_DIR/searchd.pid"
EXE="$INSTALL_DIR/searchd"
COMPOSE="$INSTALL_DIR/docker-compose.yml"

IS_CONTAINER=0
if [ "$MODE" = "docker" ] || [ "$MODE" = "compose" ]; then IS_CONTAINER=1; fi
if [ "$IS_CONTAINER" = "1" ]; then CFG_ADDR="0.0.0.0:18888"; else CFG_ADDR="$BIND:$PORT"; fi
HOST_ADDR="$BIND"
if [ "$BIND" = "0.0.0.0" ]; then HOST_ADDR="127.0.0.1"; fi
BASE="http://$HOST_ADDR:$PORT"

healthz() { curl -fsS -m 3 "$BASE/healthz" 2>/dev/null; }

say ""
say "searchd 一键部署"
say "  模式:     $MODE"
say "  安装目录: $INSTALL_DIR"
say "  数据目录: $DATA_DIR"
say "  监听:     $CFG_ADDR"
say "  访问地址: $BASE"
say ""

# ---------------------------------------------------------------- 0) 端口预检
step "检查端口 $PORT"
if H="$(healthz)"; then
  say ""
  say "端口 $PORT 上已有一个 searchd 在运行，无需重复部署。"
  say "  接口:   $BASE"
  say "  管理台: $BASE/admin"
  say "  如需另起实例请换端口：--port 19000"
  exit 0
fi
if has ss && ss -ltn 2>/dev/null | grep -q ":$PORT "; then
  fail "端口 $PORT 已被其它进程占用" "换端口：--port 19000；或先停掉占用进程"
fi

# ---------------------------------------------------------------- 1) 依赖与仓库
REPO_ROOT=""
if [ "$MODE" != "binary" ]; then
  for c in "$REPO" "$(cd "$(dirname "$0")/../../.." 2>/dev/null && pwd)" "$(pwd)"; do
if [ -z "$c" ]; then continue; fi
    if [ -f "$c/go.mod" ] && [ -d "$c/cmd/searchd" ] && [ -f "$c/Dockerfile" ]; then REPO_ROOT="$c"; break; fi
  done
if [ -z "$REPO_ROOT" ]; then fail "找不到 searchd 源码仓库（需含 go.mod / cmd/searchd / Dockerfile）" "用 --repo 指定仓库根目录，或改用 --mode binary"; fi
  step "仓库: $REPO_ROOT"
fi

if [ "$MODE" = "go" ]; then
  step "检查 Go 环境"
  has go || fail "没有 go 命令（需要 go 1.22+）" "改用 --mode binary 指定现成二进制，或 --mode docker"
  say "    $(go version)"
fi

if [ "$IS_CONTAINER" = "1" ]; then
  step "检查 docker"
  has docker || fail "没有 docker 命令" "改用 --mode go 或 --mode binary"
  docker info >/dev/null 2>&1 || fail "docker 守护进程不可用" "启动 docker 后重试"
  if [ "$MODE" = "compose" ]; then
    docker compose version >/dev/null 2>&1 || fail "没有 docker compose 子命令" "改用 --mode docker"
  fi
  say "    docker 可用"
fi

# ---------------------------------------------------------------- 2) 取得二进制/镜像
case "$MODE" in
  go)
    step "编译（CGO_ENABLED=0 go build -trimpath）"
    VER="dev"
    if [ -f "$REPO_ROOT/pkg/version/version.go" ]; then
      VER="$(sed -n 's/.*Version = "\([^"]*\)".*/\1/p' "$REPO_ROOT/pkg/version/version.go" | head -1)"
if [ -z "$VER" ]; then VER="dev"; fi
    fi
    ( cd "$REPO_ROOT" && CGO_ENABLED=0 go build -trimpath \
        -ldflags "-s -w -X github.com/mangenotwork/search/pkg/version.Version=$VER" \
        -o "$EXE" ./cmd/searchd ) || fail "go build 失败" "先在仓库里单独编译：go build ./..."
    say "    $EXE（版本 $VER）"
    ;;
  binary)
    step "使用已有二进制"
    if [ -z "$BINARY" ]; then
      for p in "$(dirname "$0")/searchd" "$(dirname "$0")/../../../searchd" "$(pwd)/searchd"; do
if [ -f "$p" ]; then BINARY="$p"; break; fi
      done
    fi
if [ -z "$BINARY" ] || [ ! -f "$BINARY" ]; then fail "找不到二进制（binary 模式需要 --binary 指定）" "先编译：go build -o searchd ./cmd/searchd；或改用 --mode go"; fi
cp -f "$BINARY" "$EXE"; chmod +x "$EXE"
    say "    来自 $BINARY"
    ;;
  docker|compose)
    step "构建镜像 $IMAGE"
    docker build -t "$IMAGE" "$REPO_ROOT" >/dev/null || fail "docker build 失败" "在仓库根目录手动执行：docker build -t searchd ."
    say "    镜像就绪"
    ;;
esac

# ---------------------------------------------------------------- 3) 生成配置
if [ "$WITH_TOKEN" = "1" ] && [ -z "$TOKEN" ]; then
  TOKEN="$( (head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=') 2>/dev/null || echo "change-me-$(date +%s)" )"
fi

if [ "$IS_CONTAINER" = "1" ]; then CFG_DATA="/opt/searchd/data"; else CFG_DATA="$DATA_DIR"; fi

step "生成配置 $CONFIG"
if [ -f "$CONFIG" ] && [ "$FORCE" != "1" ]; then
  say "    已存在，保留不覆盖（要重建加 --force）"
else
  if [ -n "$TOKEN" ]; then
    TOKEN_BLOCK="  token: \"$TOKEN\"    # 鉴权：Authorization: Bearer <token> 或 X-API-Token"
  else
    TOKEN_BLOCK='  token: ""                     # 非空则开启鉴权'
  fi
  cat > "$CONFIG" <<YAML
# searchd 配置 —— 由 skill/searchd/scripts/install.sh 生成（$(date '+%Y-%m-%d %H:%M:%S')）
# 所有字段都有内置默认值，这里只写关键项；也可用 SEARCHD_ 前缀环境变量覆盖。
server:
  addr: "$CFG_ADDR"
  query_timeout: 5s
  ingest_timeout: 300s          # 长 bulk 用这个，别调 HTTP WriteTimeout
  max_body_bytes: 33554432      # 32MB
$TOKEN_BLOCK

data:
  path: "$CFG_DATA"
  sync: interval
  segment_docs: 25000
  merge_max_docs: 50000         # 控制合并内存峰值
  docstore_cache_bytes: 67108864
  strip_html: false             # true = 写入时自动清洗可检索字段的 HTML

search:
  warmup_terms: 200
  postings_cache_blocks: 4096

suggest:
  enabled: true
  refresh_interval: 5s
  pinyin: true

auto_tags:
  enabled: true                 # 写入时自动提取标签（v1.0.4+）
  size: 5
  index: false

log:
  level: info
  slow_query_ms: 50
  access_log: true

runtime:
  gc_percent: 50
  memory_limit_mb: 0            # 0 = 不限；不要设得接近存活堆
  free_os_memory_seconds: 300
YAML
  say "    已写入"
fi

if [ "$MODE" = "compose" ]; then
  step "生成 compose 文件 $COMPOSE"
  cat > "$COMPOSE" <<YAML
# 由 install.sh 生成：挂载宿主机配置与数据目录
services:
  searchd:
    image: $IMAGE
    container_name: $CONTAINER
    restart: unless-stopped
    ports:
      - "$PORT:18888"
    environment:
      TZ: Asia/Shanghai
    volumes:
      - "$DATA_DIR:/opt/searchd/data"
      - "$CONFIG:/etc/searchd/config.yaml:ro"
YAML
  say "    已写入"
fi

# ---------------------------------------------------------------- 4) 启动
STARTED=0
if [ "$NO_START" = "1" ]; then
  step "--no-start：跳过启动"
else
  case "$MODE" in
    go|binary)
      step "启动进程"
      nohup "$EXE" -config "$CONFIG" >>"$LOG" 2>>"$ERR" &
      echo $! > "$PIDFILE"
      STARTED=1
      say "    pid $(cat "$PIDFILE")"
      ;;
    docker)
      step "启动容器 $CONTAINER"
      docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
      docker run -d --name "$CONTAINER" --restart unless-stopped \
        -p "$PORT:18888" \
        -v "$DATA_DIR:/opt/searchd/data" \
        -v "$CONFIG:/etc/searchd/config.yaml:ro" \
        -e TZ=Asia/Shanghai "$IMAGE" >/dev/null || fail "docker run 失败" "手动排查：docker logs $CONTAINER"
      STARTED=1
      say "    容器已启动"
      ;;
    compose)
      step "docker compose up -d"
      docker compose -f "$COMPOSE" up -d >/dev/null || fail "docker compose up 失败" "手动执行：docker compose -f $COMPOSE up -d"
      STARTED=1
      say "    容器已启动"
      ;;
  esac
fi

# ---------------------------------------------------------------- 5) 自检
if [ "$STARTED" = "0" ]; then
  say ""
  say "已准备完成（未启动）。启动命令："
  case "$MODE" in
    docker) say "  docker run -d --name $CONTAINER -p $PORT:18888 -v $DATA_DIR:/opt/searchd/data -v $CONFIG:/etc/searchd/config.yaml:ro $IMAGE" ;;
    compose) say "  docker compose -f $COMPOSE up -d" ;;
    *) say "  $EXE -config $CONFIG" ;;
  esac
  say ""
  say "接入信息："
  say "  接口:   $BASE"
  say "  管理台: $BASE/admin"
  say "  配置:   $CONFIG"
  say "  数据:   $DATA_DIR"
  exit 0
fi

step "健康自检（最多 ${WAIT}s）"
OK=0
i=0
while [ "$i" -lt "$((WAIT * 2))" ]; do
  if H="$(healthz)"; then OK=1; break; fi
  sleep 0.5
  i=$((i + 1))
done

if [ "$OK" != "1" ]; then
  say ""
  say "服务没有在预期时间内就绪" >&2
  if [ "$IS_CONTAINER" = "1" ]; then
    docker logs --tail 30 "$CONTAINER" 2>&1 | sed 's/^/    /' >&2 || true
  else
    [ -f "$ERR" ] && tail -n 20 "$ERR" | sed 's/^/    /' >&2
    [ -f "$LOG" ] && tail -n 20 "$LOG" | sed 's/^/    /' >&2
  fi
  say ""
  say "常见原因："
  say "  - 端口被占用        → 换端口：--port 19000"
  say "  - 数据目录不可写    → 换目录：--install-dir /opt/searchd"
  say "  - 配置解析失败      → 删掉 config.yaml 后加 --force 重跑"
  exit 1
fi

VER="$(printf '%s' "$H" | sed -n 's/.*"version":"\([^"]*\)".*/\1/p')"
say ""
say "部署成功"
say "  版本:     ${VER:-unknown}"
say "  接口:     $BASE"
say "  管理台:   $BASE/admin"
say "  健康检查: $BASE/healthz"
say "  配置:     $CONFIG"
say "  数据:     $DATA_DIR"
if [ -n "$TOKEN" ]; then
  say "  token:    $TOKEN"
  say "            （已写入配置；客户端用 Authorization: Bearer 或 X-API-Token）"
fi
say ""
say "下一步（可选）："
say "  # 16 项冒烟（只写临时索引，跑完自动清理；需要 pwsh）"
say "  pwsh -File $(dirname "$0")/smoke.ps1 -Base $BASE"
say "  # 停止服务"
if [ "$IS_CONTAINER" = "1" ]; then
  say "  docker stop $CONTAINER"
else
  say "  kill \$(cat $PIDFILE)"
fi
say ""
exit 0
