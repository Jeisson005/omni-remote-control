#!/usr/bin/env bash
# Writes the nginx snippet that gives the web panel its key, e.g.
#   scripts/panel_nginx_key.sh ~/vps-tools/nginx/auth/omni_panel.secret
# and in the panel vhost:  include /etc/nginx/auth/omni_panel.secret;
# The key never reaches the browser: nginx adds it after the panel password.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
OUT="${1:?usage: panel_nginx_key.sh <output file, e.g. .../nginx/auth/omni_panel.secret (gitignored there)>}"
# shellcheck disable=SC1091
set -a; . ./.env; set +a
[[ -n "${OMNI_PANEL_KEY:-}" ]] || { echo "[-] OMNI_PANEL_KEY missing: run scripts/install_server.sh" >&2; exit 1; }
umask 077
printf 'proxy_set_header Authorization "Bearer %s";\n' "${OMNI_PANEL_KEY}" > "${OUT}"
chmod 644 "${OUT}"   # read by the nginx worker inside its container
echo "[+] ${OUT}"
