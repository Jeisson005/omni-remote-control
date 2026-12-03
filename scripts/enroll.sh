#!/usr/bin/env bash
# Device tokens (run on the server, next to .env):
#   enroll.sh <name>      create a token for a new device; printed ONCE
#   enroll.sh --list      list tokens and the device each one is bound to
#   enroll.sh --revoke ID revoke a token and disconnect its device
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
# shellcheck disable=SC1091
set -a; . ./.env; set +a
API="http://127.0.0.1:${OMNI_PORT:-8097}/api/v1/device-tokens"
H=(-H "Authorization: Bearer ${OMNI_ADMIN_KEY}" -H "Content-Type: application/json")
case "${1:-}" in
  --list)   curl -fsS "${API}" "${H[@]}" | python3 -m json.tool ;;
  --revoke) curl -fsS -X DELETE "${API}/${2:?token id}" "${H[@]}"; echo ;;
  ""|-h|--help) sed -n '2,6p' "$0"; exit 1 ;;
  *) curl -fsS -X POST "${API}" "${H[@]}" -d "$(python3 -c 'import json,sys; print(json.dumps({"name": sys.argv[1]}))' "$1")" \
       | python3 -c 'import json,sys
t = json.load(sys.stdin)
print("name:  " + t["name"]); print("id:    " + t["id"]); print("token: " + t["token"])
print("(shown once: give it to the device installer)")' ;;
esac
