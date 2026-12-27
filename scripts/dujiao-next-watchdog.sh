#!/usr/bin/env bash
set -uo pipefail

# Dujiao-Next 轻量巡检与邮件告警脚本（零常驻内存，建议由 systemd timer 每 2 分钟调用）。
# 通过项目二进制内置的 `admin send-alert` 复用后台 SMTP 配置发送告警与恢复邮件。

APP_DIR="${APP_DIR:-/opt/dujiao-next}"
APP_BIN="${APP_BIN:-${APP_DIR}/dujiao-next}"
APP_USER="${APP_USER:-dujiao}"
APP_SERVICE="${APP_SERVICE:-dujiao-next}"
NGINX_SERVICE="${NGINX_SERVICE:-nginx}"
REDIS_SERVICE="${REDIS_SERVICE:-redis-server}"
CHECK_NGINX="${CHECK_NGINX:-true}"
CHECK_REDIS="${CHECK_REDIS:-true}"
HEALTH_URL="${HEALTH_URL:-http://127.0.0.1:8080/health}"
PUBLIC_HEALTH_URL="${PUBLIC_HEALTH_URL:-}"
ALERT_EMAIL="${ALERT_EMAIL:-}"
ALERT_COOLDOWN_SECONDS="${ALERT_COOLDOWN_SECONDS:-1800}"
DISK_THRESHOLD_PERCENT="${DISK_THRESHOLD_PERCENT:-85}"
DISK_PATH="${DISK_PATH:-/}"
MEM_AVAILABLE_MIN_MB="${MEM_AVAILABLE_MIN_MB:-80}"
AUTO_RESTART="${AUTO_RESTART:-true}"
RESTART_WAIT_SECONDS="${RESTART_WAIT_SECONDS:-5}"
STATE_DIR="${STATE_DIR:-/var/lib/dujiao-next-watchdog}"
SITE_NAME="${SITE_NAME:-$(hostname -f 2>/dev/null || hostname)}"

log() {
  printf '%s [dujiao-watchdog] %s\n' "$(date -u '+%Y-%m-%dT%H:%M:%SZ')" "$*"
}

send_alert_email() {
  local subject=$1
  local body=$2

  if [[ -z "$ALERT_EMAIL" ]]; then
    log "ALERT_EMAIL 未配置，跳过邮件发送: ${subject}"
    return 0
  fi
  if [[ ! -x "$APP_BIN" ]]; then
    log "ERROR: 二进制不可执行: ${APP_BIN}"
    return 1
  fi

  local -a cmd=("$APP_BIN" admin send-alert --to "$ALERT_EMAIL" --subject "$subject" --body=-)
  if [[ "$(id -u)" -eq 0 && -n "$APP_USER" ]]; then
    if command -v runuser >/dev/null 2>&1; then
      cmd=(runuser -u "$APP_USER" -- "${cmd[@]}")
    elif command -v su >/dev/null 2>&1; then
      (
        cd "$APP_DIR" || exit 1
        printf '%s\n' "$body" | su -s /bin/sh "$APP_USER" -c 'exec "$1" admin send-alert --to "$2" --subject "$3" --body=-' _ "$APP_BIN" "$ALERT_EMAIL" "$subject"
      )
      return $?
    fi
  fi

  (
    cd "$APP_DIR" || exit 1
    printf '%s\n' "$body" | "${cmd[@]}"
  )
}

record_failure() {
  local key=$1
  local title=$2
  local detail=$3
  local now
  now="$(date +%s)"

  local active_file="${STATE_DIR}/${key}.active"
  local last_file="${STATE_DIR}/${key}.last_alert"
  local last_sent=0

  if [[ -f "$last_file" ]]; then
    last_sent="$(cat "$last_file" 2>/dev/null || echo 0)"
    [[ "$last_sent" =~ ^[0-9]+$ ]] || last_sent=0
  fi

  printf '%s\n' "$now" > "$active_file"
  if (( now - last_sent < ALERT_COOLDOWN_SECONDS )); then
    log "ALERT suppressed (cooldown): ${key} - ${detail}"
    return 0
  fi

  local subject="[告警][${SITE_NAME}] ${title}"
  local body
  body="$(printf '时间(UTC): %s\n主机: %s\n检查项: %s\n详情: %s\n' \
    "$(date -u '+%Y-%m-%d %H:%M:%S')" "$(hostname)" "$key" "$detail")"

  log "ALERT sending: ${key} - ${detail}"
  if send_alert_email "$subject" "$body"; then
    printf '%s\n' "$now" > "$last_file"
  else
    log "ERROR: 告警邮件发送失败: ${key}"
  fi
}

record_ok() {
  local key=$1
  local title=$2
  local detail=$3
  local active_file="${STATE_DIR}/${key}.active"
  local last_file="${STATE_DIR}/${key}.last_alert"

  if [[ ! -f "$active_file" ]]; then
    return 0
  fi

  local subject="[恢复][${SITE_NAME}] ${title}"
  local body
  body="$(printf '时间(UTC): %s\n主机: %s\n检查项: %s\n状态: 已恢复正常\n详情: %s\n' \
    "$(date -u '+%Y-%m-%d %H:%M:%S')" "$(hostname)" "$key" "$detail")"

  log "RECOVERY sending: ${key} - ${detail}"
  if send_alert_email "$subject" "$body"; then
    rm -f "$active_file" "$last_file"
  else
    log "ERROR: 恢复邮件发送失败: ${key}"
  fi
}

probe_health_url() {
  local url=$1
  local timeout=$2
  local body
  body="$(curl -fsS --max-time "$timeout" "$url" 2>/dev/null)" || return 1
  [[ "$body" == *'"ok"'* ]]
}

check_app_health() {
  if probe_health_url "$HEALTH_URL" 5; then
    record_ok "app_health" "主服务健康检查" "${HEALTH_URL} 返回正常"
    return 0
  fi

  local detail="本地健康检查失败 (${HEALTH_URL})"
  if [[ "$AUTO_RESTART" == "true" ]]; then
    log "主服务健康检查失败，尝试重启 ${APP_SERVICE}"
    if systemctl restart "$APP_SERVICE"; then
      sleep "$RESTART_WAIT_SECONDS"
      if probe_health_url "$HEALTH_URL" 5; then
        detail="${detail}，已自动重启 ${APP_SERVICE} 并恢复正常"
      else
        detail="${detail}，自动重启 ${APP_SERVICE} 后仍未恢复"
      fi
    else
      detail="${detail}，执行 systemctl restart ${APP_SERVICE} 失败"
    fi
  fi
  record_failure "app_health" "主服务健康检查异常" "$detail"
}

check_systemd_service() {
  local key=$1
  local service=$2
  local label=$3
  if systemctl is-active --quiet "$service"; then
    record_ok "$key" "${label}" "${service} 运行正常"
    return 0
  fi

  local detail="${service} 未处于 active 状态"
  if [[ "$AUTO_RESTART" == "true" ]]; then
    log "${service} 异常，尝试重启"
    if systemctl restart "$service"; then
      sleep 2
      if systemctl is-active --quiet "$service"; then
        detail="${detail}，已自动重启并恢复 active"
      else
        detail="${detail}，自动重启后仍未恢复"
      fi
    else
      detail="${detail}，执行 systemctl restart ${service} 失败"
    fi
  fi
  record_failure "$key" "${label}异常" "$detail"
}

check_redis() {
  if ! systemctl is-active --quiet "$REDIS_SERVICE"; then
    check_systemd_service "redis" "$REDIS_SERVICE" "Redis 服务"
    return
  fi
  local pong
  pong="$(redis-cli ping 2>/dev/null || true)"
  if [[ "$pong" == "PONG" ]]; then
    record_ok "redis" "Redis 服务" "${REDIS_SERVICE} 与 redis-cli ping 正常"
    return 0
  fi

  local detail="redis-cli ping 未返回 PONG (got: ${pong:-empty})"
  if [[ "$AUTO_RESTART" == "true" ]]; then
    log "Redis PING 异常，尝试重启 ${REDIS_SERVICE}"
    if systemctl restart "$REDIS_SERVICE"; then
      sleep 2
      pong="$(redis-cli ping 2>/dev/null || true)"
      if [[ "$pong" == "PONG" ]]; then
        detail="${detail}，已自动重启并恢复 PONG"
      else
        detail="${detail}，自动重启后仍未恢复"
      fi
    fi
  fi
  record_failure "redis" "Redis 服务异常" "$detail"
}

check_public_health() {
  [[ -n "$PUBLIC_HEALTH_URL" ]] || return 0
  if probe_health_url "$PUBLIC_HEALTH_URL" 10; then
    record_ok "public_health" "公网 HTTPS 健康检查" "${PUBLIC_HEALTH_URL} 返回正常"
    return 0
  fi
  record_failure "public_health" "公网 HTTPS 健康检查异常" "公网探测失败 (${PUBLIC_HEALTH_URL})，请检查 Nginx/证书/域名解析"
}

check_disk() {
  local used_pct
  used_pct="$(df -P "$DISK_PATH" 2>/dev/null | awk 'NR==2 {gsub("%","",$5); print $5}')"
  if [[ ! "$used_pct" =~ ^[0-9]+$ ]]; then
    log "WARN: 无法获取磁盘使用率 (${DISK_PATH})"
    return 0
  fi
  if (( used_pct >= DISK_THRESHOLD_PERCENT )); then
    record_failure "disk" "磁盘空间不足" "挂载点 ${DISK_PATH} 使用率 ${used_pct}% (阈值 ${DISK_THRESHOLD_PERCENT}%)"
  else
    record_ok "disk" "磁盘空间" "挂载点 ${DISK_PATH} 使用率 ${used_pct}%"
  fi
}

check_memory() {
  local avail_kb avail_mb
  avail_kb="$(awk '/^MemAvailable:/ {print $2; exit}' /proc/meminfo 2>/dev/null || echo "")"
  if [[ ! "$avail_kb" =~ ^[0-9]+$ ]]; then
    log "WARN: 无法读取 /proc/meminfo MemAvailable"
    return 0
  fi
  avail_mb=$((avail_kb / 1024))
  if (( avail_mb < MEM_AVAILABLE_MIN_MB )); then
    record_failure "memory" "可用内存偏低" "当前可用内存 ${avail_mb} MiB (阈值 ${MEM_AVAILABLE_MIN_MB} MiB)"
  else
    record_ok "memory" "可用内存" "当前可用内存 ${avail_mb} MiB"
  fi
}

main() {
  mkdir -p "$STATE_DIR"

  if [[ "${1:-}" == "--test-email" ]]; then
    if [[ -z "$ALERT_EMAIL" ]]; then
      log "ERROR: --test-email 需要先设置 ALERT_EMAIL"
      exit 1
    fi
    local subject="[测试][${SITE_NAME}] 监控告警邮件测试"
    local body
    body="$(printf '这是一封来自 Dujiao-Next 巡检脚本的测试告警邮件。\n时间(UTC): %s\n主机: %s\n公网健康检查: %s\n' \
      "$(date -u '+%Y-%m-%d %H:%M:%S')" "$(hostname)" "${PUBLIC_HEALTH_URL:-未配置}")"
    send_alert_email "$subject" "$body"
    exit $?
  fi

  check_app_health
  if [[ "$CHECK_NGINX" == "true" ]]; then
    check_systemd_service "nginx" "$NGINX_SERVICE" "Nginx 服务"
  fi
  if [[ "$CHECK_REDIS" == "true" ]]; then
    check_redis
  fi
  check_public_health
  check_disk
  check_memory
}

main "$@"
