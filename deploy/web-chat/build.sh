#!/usr/bin/env bash
# 仅在制作发行包时运行。安装后的服务不克隆代码、不运行 npm。
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
dest="${1:?需要指定全新的工作台静态文件目录}"
if [[ -e "$dest" ]]; then echo "工作台输出目录已存在，停止构建" >&2; exit 1; fi
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
git -c core.autocrlf=false clone --depth 1 --branch v0.13.5 --single-branch https://github.com/open-webui/open-webui.git "$work/source"
node "$here/integrate.mjs" "$work/source"
# 静态包不携带 Python 代码或密钥。可选导出与前端同版的后端文件，部署到专用 0.13.5 实例。
if [[ -n "${WEB_CHAT_BACKEND_OUT:-}" ]]; then
  if [[ -e "$WEB_CHAT_BACKEND_OUT" ]]; then echo "后端输出目录已存在，停止构建" >&2; exit 1; fi
  for file in main.py routers/images.py utils/images/connections.py; do
    install -Dm644 "$work/source/backend/open_webui/$file" "$WEB_CHAT_BACKEND_OUT/open_webui/$file"
  done
fi
(
  cd "$work/source"
  CYPRESS_INSTALL_BINARY=0 ONNXRUNTIME_NODE_INSTALL_CUDA=skip npm ci --force --no-audit --no-fund
  npm run crypto:verify
  node "$here/bundle.mjs" "$work/source"
  npm_package_version=0.13.5 node --max-old-space-size=10240 node_modules/vite/bin/vite.js build
)
node "$here/package.mjs" "$work/source" "$dest"
