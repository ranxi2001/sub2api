#!/usr/bin/env bash
# 由已验证的 Linux 发行包在首次安装时调用。工作台使用独立低权限用户和 Unix 套接字。
set -euo pipefail
port="${1:?需要本机 Sub2 端口}"
[[ "$port" =~ ^[0-9]+$ ]] && (( port > 0 && port < 65536 )) || exit 1
case "$(uname -m)" in
  x86_64) target=x86_64; digest=30ccbf0a66dc8727a02b0e245c583ee970bdafecf3a443c1686e1b30ec4939e8 ;;
  aarch64|arm64) target=aarch64; digest=f71040c59798f79c44c08a7a1c1af7de95a8d334ea924b47b67ad6b9632be270 ;;
  *) echo "此架构没有预置工作台运行时" >&2; exit 1 ;;
esac
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
archive="uv-${target}-unknown-linux-gnu"
curl -fsSL --retry 3 "https://github.com/astral-sh/uv/releases/download/0.9.26/${archive}.tar.gz" -o "$tmp/uv.tar.gz"
printf '%s  %s\n' "$digest" "$tmp/uv.tar.gz" | sha256sum -c -
tar -xzf "$tmp/uv.tar.gz" -C "$tmp" "$archive/uv"

if ! id sub2api-chat >/dev/null 2>&1; then
  useradd --system --user-group --home-dir /var/lib/sub2api-chat --shell /bin/false sub2api-chat
fi
install -d -m 0750 -o sub2api-chat -g sub2api-chat /var/lib/sub2api-chat
install -d -m 0755 /opt/sub2api-web-chat
install -m 0755 "$tmp/$archive/uv" /opt/sub2api-web-chat/uv
# 不执行下载的安装脚本，不修改系统 Python。所有 Python 依赖由工作台账号安装。
runuser -u sub2api-chat -- env HOME=/var/lib/sub2api-chat bash -ec '
  cd "$HOME"
  /opt/sub2api-web-chat/uv venv --python 3.12 --managed-python --allow-existing runtime
  /opt/sub2api-web-chat/uv pip install --python runtime/bin/python --torch-backend cpu open-webui==0.13.5
'
install -d -m 0750 -g sub2api-chat /etc/sub2api-web-chat
for name in provider session; do
  file="/etc/sub2api-web-chat/$name"
  if [[ ! -s "$file" ]]; then
    (umask 077; od -An -N48 -tx1 /dev/urandom | tr -d ' \n' > "$file")
    chgrp sub2api-chat "$file"
    chmod 0640 "$file"
  fi
done
cat >/opt/sub2api-web-chat/start <<'RUN'
#!/usr/bin/env bash
set -euo pipefail
export WEBUI_SECRET_KEY="$(cat /etc/sub2api-web-chat/session)"
export OPENAI_API_KEY="$(cat /etc/sub2api-web-chat/provider)"
export WEBUI_ADMIN_PASSWORD="$(runtime/bin/python -c 'import secrets; print(secrets.token_urlsafe(48))')"
exec runtime/bin/python -m uvicorn open_webui.main:app --uds /run/sub2api-chat/webui.sock --no-access-log
RUN
chmod 0755 /opt/sub2api-web-chat/start
cat >/etc/systemd/system/sub2api-chat.service <<UNIT
[Unit]
Description=Sub2API Open WebUI
After=network.target
[Service]
User=sub2api-chat
Group=sub2api-chat
WorkingDirectory=/var/lib/sub2api-chat
RuntimeDirectory=sub2api-chat
RuntimeDirectoryMode=0750
UMask=0007
Environment=DATA_DIR=/var/lib/sub2api-chat/data
Environment=FROM_INIT_PY=true
Environment=ENV=prod
Environment=WEBUI_AUTH=true
Environment=BYPASS_ADMIN_ACCESS_CONTROL=false
Environment=ENABLE_ADMIN_WORKSPACE_CONTENT_ACCESS=false
Environment=ENABLE_ADMIN_CHAT_ACCESS=false
Environment=ENABLE_ADMIN_EXPORT=false
Environment=ENABLE_ADMIN_ANALYTICS=false
Environment=WEBUI_ADMIN_EMAIL=bootstrap@chat.example.com
Environment=WEBUI_AUTH_TRUSTED_EMAIL_HEADER=X-Sub2-Email
Environment=ENABLE_FORWARD_USER_INFO_HEADERS=true
Environment=DEFAULT_USER_ROLE=user
Environment=ENABLE_SIGNUP=false
Environment=ENABLE_LOGIN_FORM=false
Environment=ENABLE_OLLAMA_API=false
Environment=ENABLE_PERSISTENT_CONFIG=false
Environment=OPENAI_API_BASE_URL=http://127.0.0.1:${port}/api/v1/web-chat/v1
Environment=BYPASS_MODEL_ACCESS_CONTROL=true
Environment=ENABLE_BASE_MODELS_CACHE=false
Environment=OFFLINE_MODE=true
Environment=ENABLE_COMMUNITY_SHARING=false
Environment=ENABLE_VERSION_UPDATE_CHECK=false
Environment=ENABLE_DIRECT_CONNECTIONS=false
Environment=ENABLE_TITLE_GENERATION=false
Environment=ENABLE_TAGS_GENERATION=false
Environment=ENABLE_FOLLOW_UP_GENERATION=false
Environment=ENABLE_AUTOCOMPLETE_GENERATION=false
Environment=ENABLE_API_KEYS=false
Environment=SAFE_MODE=true
ExecStart=/opt/sub2api-web-chat/start
Restart=on-failure
RestartSec=10
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/sub2api-chat
[Install]
WantedBy=multi-user.target
UNIT
install -d /etc/systemd/system/sub2api.service.d
cat >/etc/systemd/system/sub2api.service.d/web-chat.conf <<'UNIT'
[Unit]
Wants=sub2api-chat.service
After=sub2api-chat.service
[Service]
SupplementaryGroups=sub2api-chat
Environment=WEB_CHAT_ENABLED=true
Environment=WEB_CHAT_OPEN_WEBUI_ORIGIN=http://localhost
Environment=WEB_CHAT_SOCKET=/run/sub2api-chat/webui.sock
Environment=WEB_CHAT_PROVIDER_FILE=/etc/sub2api-web-chat/provider
UNIT
systemctl daemon-reload
systemctl enable --now sub2api-chat.service
