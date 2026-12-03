#!/usr/bin/env bash
# ==============================================================================
# Omni agent for Linux, installed for the DESKTOP USER (systemd --user):
# the remote terminal runs with that user's permissions (not root) and the GUI
# control and screenshots work in their X11 session. Idempotent.
#
#   OMNI_TOKEN=odt_... ./install.sh          # token from scripts/enroll.sh on the server
#   Optional: OMNI_SERVER_URL (default wss://omni.jeisson.top/ws/devices),
#             OMNI_DEVICE_NAME (default: hostname)
#
# Binary: ./omni-agent next to this script if present, else built with Go or,
# without Go, with Docker (golang:1.26-alpine).
# Logs: journalctl --user -u omni-agent -f
# ==============================================================================
set -euo pipefail

info() { echo "[+] $*"; }
warn() { echo "[!] $*" >&2; }
die()  { echo "[-] $*" >&2; exit 1; }

[[ ${EUID} -ne 0 ]] || die "Run it as your desktop user, not root (the agent must live in your session)."
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CFG_DIR="${HOME}/.config/omni-agent"
ENV_FILE="${CFG_DIR}/config.env"
BIN="${HOME}/.local/bin/omni-agent"
UNIT_DIR="${HOME}/.config/systemd/user"
UNIT="${UNIT_DIR}/omni-agent.service"

if [[ -f /etc/systemd/system/omni-agent.service ]]; then
  warn "An old system-wide (root) omni-agent exists. Remove it: sudo systemctl disable --now omni-agent && sudo rm /etc/systemd/system/omni-agent.service"
fi

# --- GUI tools (only checked: installing them needs sudo) ---
missing=()
for t in xdotool wmctrl; do command -v "$t" >/dev/null 2>&1 || missing+=("$t"); done
[[ ${#missing[@]} -eq 0 ]] || warn "GUI control needs: ${missing[*]} (e.g. sudo apt install ${missing[*]}). Terminal and screenshots work without them."
[[ "${XDG_SESSION_TYPE:-x11}" == "x11" ]] || warn "Session type is ${XDG_SESSION_TYPE}: GUI control and screenshots need X11."

# --- device id (stable across reinstalls) ---
mkdir -p "${CFG_DIR}" && chmod 700 "${CFG_DIR}"
if [[ ! -s "${CFG_DIR}/device-id" ]]; then
  mid="$(tr -d ' \n' < /etc/machine-id 2>/dev/null || true)"
  [[ -n "${mid}" ]] || mid="$(tr -d '-' < /proc/sys/kernel/random/uuid)"
  echo "linux-${mid:0:32}" > "${CFG_DIR}/device-id"
fi
DEVICE_ID="$(cat "${CFG_DIR}/device-id")"

# --- config (token kept from a previous install unless a new one is given) ---
old() { [[ -f "${ENV_FILE}" ]] && grep -E "^$1=" "${ENV_FILE}" | tail -1 | cut -d= -f2- || true; }
TOKEN="${OMNI_TOKEN:-$(old OMNI_TOKEN)}"
[[ -n "${TOKEN}" ]] || die "OMNI_TOKEN is required (create one on the server: scripts/enroll.sh <name>)"
SERVER_URL="${OMNI_SERVER_URL:-$(old OMNI_SERVER_URL)}"; SERVER_URL="${SERVER_URL:-wss://omni.jeisson.top/ws/devices}"
NAME="${OMNI_DEVICE_NAME:-$(old OMNI_DEVICE_NAME)}"; NAME="${NAME:-$(hostname)}"
umask 077
cat > "${ENV_FILE}" <<EOF
# Omni agent (client-linux/install.sh). Token: keep private.
OMNI_SERVER_URL=${SERVER_URL}
OMNI_TOKEN=${TOKEN}
OMNI_DEVICE_NAME=${NAME}
OMNI_DEVICE_ID=${DEVICE_ID}
OMNI_METRICS_SECONDS=3600
OMNI_HEARTBEAT_SECONDS=86400
EOF
umask 022
info "Config: ${ENV_FILE} (device ${DEVICE_ID}, ${SERVER_URL})"

# --- binary ---
mkdir -p "$(dirname "${BIN}")"
TMP_BIN="$(mktemp)"
if [[ -x "${SCRIPT_DIR}/omni-agent" ]]; then
  cp "${SCRIPT_DIR}/omni-agent" "${TMP_BIN}"
elif command -v go >/dev/null 2>&1; then
  info "Building with Go"
  (cd "${SCRIPT_DIR}" && CGO_ENABLED=0 go build -ldflags="-w -s" -o "${TMP_BIN}" ./cmd/agent)
elif command -v docker >/dev/null 2>&1; then
  info "Building with Docker (golang:1.26-alpine)"
  docker run --rm -u "$(id -u):$(id -g)" -e GOCACHE=/tmp/gocache -e GOPATH=/tmp/gopath \
    -v "${SCRIPT_DIR}":/src -w /src golang:1.26-alpine \
    sh -c 'CGO_ENABLED=0 go build -ldflags="-w -s" -o /src/omni-agent ./cmd/agent'
  cp "${SCRIPT_DIR}/omni-agent" "${TMP_BIN}"
else
  die "No ./omni-agent binary, Go or Docker to build it"
fi
install -m 755 "${TMP_BIN}" "${BIN}"; rm -f "${TMP_BIN}"
info "Binary: ${BIN}"

# --- systemd user service ---
mkdir -p "${UNIT_DIR}"
cat > "${UNIT}" <<EOF
[Unit]
Description=Omni Remote Control agent (remote terminal, GUI, screenshots, telemetry)
After=graphical-session.target network-online.target

[Service]
Type=simple
# Defaults for the X11 session; the config file can override them.
Environment=DISPLAY=${DISPLAY:-:0}
Environment=XAUTHORITY=${XAUTHORITY:-${HOME}/.Xauthority}
EnvironmentFile=${ENV_FILE}
ExecStart=${BIN}
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
EOF
systemctl --user daemon-reload
systemctl --user enable omni-agent.service >/dev/null 2>&1
systemctl --user restart omni-agent.service
sleep 3
if systemctl --user is-active --quiet omni-agent.service; then
  info "omni-agent running ($(journalctl --user -u omni-agent -n 20 --no-pager 2>/dev/null | grep -c 'acknowledged registration') registrations in the last log lines)"
else
  die "omni-agent failed to start: journalctl --user -u omni-agent -n 50"
fi
if [[ "$(loginctl show-user "${USER}" -p Linger --value 2>/dev/null)" != "yes" ]]; then
  info "Runs while you are logged in. To keep the terminal reachable after a reboot before login: sudo loginctl enable-linger ${USER}"
fi
