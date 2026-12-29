#!/usr/bin/env bash
#
# 构建 Next.js SPA 并注入 Go 内嵌目录（照 easm scripts/build-spa.sh 惯例）。
# 产物落 internal/web/spa/build/（gitignore）；未安装 Node 时告警退出 0，
# Go 构建沿用占位页/上次产物，不阻断后端编译与测试。
#
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

if ! command -v npm >/dev/null 2>&1; then
  echo "警告：未找到 npm，跳过 SPA 构建（内嵌占位页或上次产物）。" >&2
  exit 0
fi

echo "==> 安装前端依赖并构建 Next.js 静态导出"
(cd frontend && npm ci && npm run build)

echo "==> 注入 SPA 产物到 internal/web/spa/build/"
mkdir -p internal/web/spa/build
find internal/web/spa/build -mindepth 1 -delete
cp -R frontend/out/. internal/web/spa/build/
echo "==> SPA 注入完成，重新 go build 即可内嵌新界面"