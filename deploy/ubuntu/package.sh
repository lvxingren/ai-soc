#!/usr/bin/env bash
#
# AI-SOC 打包脚本（照 easm deploy/ubuntu/package.sh 惯例）：
# 本机编译双二进制 + 内嵌 SPA，连同配置样例与部署脚本打成 tar.gz 供上传服务器。
#
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

STAMP="$(date +%Y%m%d-%H%M%S)"
OUT="dist/ai-soc-${STAMP}.tar.gz"
mkdir -p dist

echo "==> 构建 SPA 并内嵌"
bash scripts/build-spa.sh

echo "==> 编译双二进制（linux/amd64）"
GOOS=linux GOARCH=amd64 go build -o dist/ai-soc .
GOOS=linux GOARCH=amd64 go build -o dist/ai-soc-agent ./agent

echo "==> 打包"
tar -czf "$OUT" \
  -C dist ai-soc ai-soc-agent \
  -C "$OLDPWD" config.example.json agent.example.json deploy/ubuntu

echo "==> 产物：$OUT"
echo "上传后服务器执行：tar -xzf $(basename "$OUT") && sudo bash deploy/ubuntu/install.sh"