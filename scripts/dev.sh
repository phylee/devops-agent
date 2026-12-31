#!/bin/bash
# 本地调试：直接运行当前 Mac 架构的客户端，不生成 .app/.dmg。
# 前端改动会自动重建并刷新界面；Go 改动后按 Ctrl+C 再运行一次本脚本。
set -euo pipefail
cd "$(dirname "$0")/.."

source scripts/version.sh
export CGO_ENABLED=1
export CGO_LDFLAGS="${CGO_LDFLAGS:+$CGO_LDFLAGS }-framework UniformTypeIdentifiers"

build_frontend() { (cd frontend && bun run build >/dev/null); }
frontend_stamp() {
  find frontend/src -type f -print0 | sort -z | xargs -0 shasum | shasum | cut -d' ' -f1
}

build_frontend

# 后台监视 frontend/src，保存后重新构建；devassets 构建的进程会发现 dist 变化并刷新界面。
(
  last=$(frontend_stamp)
  while sleep 0.3; do
    current=$(frontend_stamp)
    [[ "$current" == "$last" ]] && continue
    sleep 0.1
    if build_frontend; then last=$(frontend_stamp); fi
  done
) &
watcher=$!
trap 'kill "$watcher" 2>/dev/null || true' EXIT

echo "调试客户端启动中：修改 frontend/src 会自动刷新；修改 Go 代码请退出后重新运行本脚本。"
go run -ldflags "$version_ldflags" -tags desktop,production,devtools,devassets .
