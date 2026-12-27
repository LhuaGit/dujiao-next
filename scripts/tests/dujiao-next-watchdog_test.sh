#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
WATCHDOG="${SCRIPT_DIR}/dujiao-next-watchdog.sh"

TMPDIR="$(mktemp -d)"
trap 'rm -rf "$TMPDIR"' EXIT

BIN_DIR="${TMPDIR}/bin"
APP_DIR="${TMPDIR}/app"
STATE_DIR="${TMPDIR}/state"
LOG_FILE="${TMPDIR}/calls.log"
mkdir -p "$BIN_DIR" "$APP_DIR" "$STATE_DIR"

cat > "${APP_DIR}/dujiao-next" <<'EOF'
#!/usr/bin/env bash
echo "SEND_ALERT $*" >> "${MOCK_LOG}"
cat >> "${MOCK_LOG}"
EOF
chmod +x "${APP_DIR}/dujiao-next"

cat > "${BIN_DIR}/curl" <<'EOF'
#!/usr/bin/env bash
if [[ -f "${MOCK_APP_FAIL:-}" ]]; then
  exit 22
fi
printf '{"status":"ok"}\n'
EOF
chmod +x "${BIN_DIR}/curl"

cat > "${BIN_DIR}/systemctl" <<'EOF'
#!/usr/bin/env bash
echo "SYSTEMCTL $*" >> "${MOCK_LOG}"
if [[ "$1" == "restart" && -n "${MOCK_RECOVER_ON_RESTART:-}" ]]; then
  rm -f "${MOCK_APP_FAIL}"
fi
exit 0
EOF
chmod +x "${BIN_DIR}/systemctl"

cat > "${BIN_DIR}/redis-cli" <<'EOF'
#!/usr/bin/env bash
printf 'PONG\n'
EOF
chmod +x "${BIN_DIR}/redis-cli"

cat > "${BIN_DIR}/df" <<'EOF'
#!/usr/bin/env bash
printf 'Filesystem 1024-blocks Used Available Capacity Mounted on\n'
printf '/dev/sda1 1000 500 500 %s%% /\n' "${MOCK_DISK_PCT:-35}"
EOF
chmod +x "${BIN_DIR}/df"

cat > "${BIN_DIR}/runuser" <<'EOF'
#!/usr/bin/env bash
shift 3
exec "$@"
EOF
chmod +x "${BIN_DIR}/runuser"

run_watchdog() {
  PATH="${BIN_DIR}:${PATH}" \
  APP_DIR="$APP_DIR" \
  APP_BIN="${APP_DIR}/dujiao-next" \
  STATE_DIR="$STATE_DIR" \
  ALERT_EMAIL="ops@example.com" \
  ALERT_COOLDOWN_SECONDS="1800" \
  RESTART_WAIT_SECONDS="0" \
  SITE_NAME="test.example.com" \
  MOCK_LOG="$LOG_FILE" \
  MOCK_APP_FAIL="${TMPDIR}/app.fail" \
  bash "$WATCHDOG" "$@"
}

# 1. Healthy run sends no email
: > "$LOG_FILE"
run_watchdog
if grep -q 'SEND_ALERT' "$LOG_FILE"; then
  echo "FAIL: healthy run should not send alerts" >&2
  cat "$LOG_FILE" >&2
  exit 1
fi

# 2. Failure triggers restart and single alert email
touch "${TMPDIR}/app.fail"
: > "$LOG_FILE"
run_watchdog
grep -q 'SYSTEMCTL restart dujiao-next' "$LOG_FILE"
[[ "$(grep -c 'SEND_ALERT' "$LOG_FILE")" -eq 1 ]]

# 3. Repeated failure inside cooldown sends no duplicate email
: > "$LOG_FILE"
run_watchdog
if grep -q 'SEND_ALERT' "$LOG_FILE"; then
  echo "FAIL: duplicate alert inside cooldown" >&2
  cat "$LOG_FILE" >&2
  exit 1
fi

# 4. Recovery sends recovery email and clears active flag
rm -f "${TMPDIR}/app.fail"
: > "$LOG_FILE"
run_watchdog
grep -q 'SEND_ALERT.*\[恢复\]' "$LOG_FILE"
[[ ! -f "${STATE_DIR}/app_health.active" ]]

# 5. Disk usage above threshold triggers disk alert
: > "$LOG_FILE"
MOCK_DISK_PCT=90 run_watchdog
grep -q 'SEND_ALERT.*磁盘空间不足' "$LOG_FILE"

echo "OK: dujiao-next-watchdog tests passed"
