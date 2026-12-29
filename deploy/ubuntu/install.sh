#!/usr/bin/env bash
#
# AI-SOC —— Linux 一键部署脚本（结构照 easm deploy/ubuntu/install.sh）。
# 仅支持基于 systemd + apt 的 Linux 发行版（amd64 / arm64）；不含交叉编译步骤。
#
# 推荐部署流程（本机打包 → 上传 → 服务器安装）：
#   1) 本机编译：   go build -o ai-soc . && go build -o ai-soc-agent ./agent
#      （前端先 bash scripts/build-spa.sh 再 go build，界面才内嵌）
#   2) 上传同目录： ai-soc、ai-soc-agent、config.json、agent.json、deploy/ubuntu/
#   3) 服务器执行： sudo bash deploy/ubuntu/install.sh
#   脚本优先使用上传的预编译二进制；未上传则回退「检查/安装 Go 并从源码编译」。
#
# 可用环境变量覆盖：APP_DIR=/srv/aisoc LISTEN=0.0.0.0:8090 sudo -E bash deploy/ubuntu/install.sh
#
set -euo pipefail

if [ "$(uname -s)" != "Linux" ]; then
  echo "错误：本部署脚本仅支持 Linux（Ubuntu 24.04 及同类发行版），当前系统为 $(uname -s)。" >&2
  exit 1
fi
if ! command -v systemctl >/dev/null 2>&1; then
  echo "错误：未检测到 systemd（systemctl）。" >&2
  exit 1
fi

APP_DIR="${APP_DIR:-/opt/ai-soc}"
LISTEN="${LISTEN:-0.0.0.0:8090}"
SERVICE_NAME="${SERVICE_NAME:-ai-soc}"
AGENT_SERVICE_NAME="${AGENT_SERVICE_NAME:-ai-soc-agent}"
GO_MIN_VERSION="${GO_MIN_VERSION:-1.27}"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
PORT="${LISTEN##*:}"

log() { echo -e "\n\033[1;32m==> $*\033[0m"; }

# 预编译二进制查找顺序：脚本目录 → 项目根 → 当前工作目录
find_prebuilt() {
  local name="$1" cand
  for cand in "$SCRIPT_DIR/$name" "$PROJECT_ROOT/$name" "$PWD/$name"; do
    if [ -f "$cand" ]; then echo "$cand"; return 0; fi
  done
  return 1
}

log "部署目录 $APP_DIR"
mkdir -p "$APP_DIR/data"

for bin in ai-soc ai-soc-agent; do
  if pre="$(find_prebuilt "$bin")"; then
    log "使用预编译二进制 $pre"
    install -m 0755 "$pre" "$APP_DIR/$bin"
  else
    log "未找到预编译 $bin，回退源码编译"
    if ! command -v go >/dev/null 2>&1; then
      echo "错误：未安装 Go（>= $GO_MIN_VERSION）。请先本机编译后上传，或安装 Go。" >&2
      exit 1
    fi
    (cd "$PROJECT_ROOT" && go build -o "$APP_DIR/$bin" . && go build -o "$APP_DIR/ai-soc-agent" ./agent)
  fi
done

# 配置文件：已存在不覆盖（设置页落盘内容保留）
for cf in config.json agent.json; do
  if [ -f "$APP_DIR/$cf" ]; then
    log "$cf 已存在，保留"
  elif [ -f "$SCRIPT_DIR/$cf" ]; then
    install -m 0644 "$SCRIPT_DIR/$cf" "$APP_DIR/$cf"
  elif [ -f "$PROJECT_ROOT/$cf" ]; then
    install -m 0644 "$PROJECT_ROOT/$cf" "$APP_DIR/$cf"
  elif [ -f "$PROJECT_ROOT/${cf%.json}.example.json" ]; then
    install -m 0644 "$PROJECT_ROOT/${cf%.json}.example.json" "$APP_DIR/$cf"
    log "$cf 由样例初始化（ClickHouse 留空=诚实降级，可在设置页配置）"
  fi
done

log "注册 systemd 服务"
sed "s|0.0.0.0:8090|$LISTEN|g" "$SCRIPT_DIR/ai-soc.service" > "/etc/systemd/system/$SERVICE_NAME.service"
install -m 0644 "$SCRIPT_DIR/ai-soc-agent.service" "/etc/systemd/system/$AGENT_SERVICE_NAME.service"
systemctl daemon-reload
systemctl enable --now "$SERVICE_NAME"
# agent 配置存在才启用（采集源可后续经设置页下发）
if [ -f "$APP_DIR/agent.json" ]; then
  systemctl enable --now "$AGENT_SERVICE_NAME"
fi

log "健康探活"
sleep 2
for i in 1 2 3 4 5; do
  if curl -fsS "http://127.0.0.1:$PORT/api/health" >/dev/null 2>&1; then
    log "平台就绪：http://127.0.0.1:$PORT/ （控制台 /next/）"
    break
  fi
  sleep 2
  if [ "$i" = 5 ]; then
    echo "警告：探活未通过，查看 journalctl -u $SERVICE_NAME 或 $APP_DIR/data/ai-soc.log" >&2
  fi
done

cat <<EOF

后续操作：
  控制台：      http://<host>:$PORT/next/
  设置页：      控制台 → 设置（ClickHouse / Kafka / 检测阈值 / Agent 配置，保存即热应用）
  查看日志：    tail -f $APP_DIR/data/ai-soc.log
  重启平台：    systemctl restart $SERVICE_NAME
  重启 agent：  systemctl restart $AGENT_SERVICE_NAME
EOF