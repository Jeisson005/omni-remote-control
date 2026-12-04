#!/usr/bin/env bash
# Omni server install/update on the VPS: secrets in .env (generated once),
# build and start the containers, wait for health. Idempotent.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
[[ -f .env ]] || { cp .env.example .env; chmod 600 .env; }
set_env() { if grep -qE "^$1=" .env; then sed -i "s|^$1=.*|$1=$2|" .env; else echo "$1=$2" >> .env; fi; }
# shellcheck disable=SC1091
set -a; . ./.env; set +a
[[ -n "${OMNI_DB_PASSWORD:-}" ]] || set_env OMNI_DB_PASSWORD "$(openssl rand -hex 24)"
[[ -n "${OMNI_ADMIN_KEY:-}" ]] || set_env OMNI_ADMIN_KEY "oak_$(openssl rand -hex 32)"
[[ -n "${OMNI_PANEL_KEY:-}" ]] || set_env OMNI_PANEL_KEY "opk_$(openssl rand -hex 32)"
set -a; . ./.env; set +a   # re-read: compose prefers exported variables over .env
# Database "omni" (own role) in the shared vps-tools Postgres; idempotent.
PGDIR="${VPS_TOOLS_POSTGRES_DIR:-../vps-tools/postgres}"
[[ -x "$PGDIR/scripts/create_app_db.sh" ]] || { echo "[-] vps-tools Postgres not found at $PGDIR (set VPS_TOOLS_POSTGRES_DIR)" >&2; exit 1; }
APP_DB_PASSWORD="$OMNI_DB_PASSWORD" bash "$PGDIR/scripts/create_app_db.sh" omni
docker compose up -d --build --remove-orphans
for _ in $(seq 1 30); do curl -fs "http://127.0.0.1:${OMNI_PORT:-8097}/health" >/dev/null && break; sleep 2; done
curl -fs "http://127.0.0.1:${OMNI_PORT:-8097}/health" >/dev/null || { echo "[-] not healthy: docker logs omni-server" >&2; exit 1; }
echo "[+] Omni server healthy on 127.0.0.1:${OMNI_PORT:-8097} (MCP: /mcp, admin key in .env)"
echo "    Enroll a device: scripts/enroll.sh <name> (or from the panel)"
echo "    Panel nginx include (keep out of git): scripts/panel_nginx_key.sh"
