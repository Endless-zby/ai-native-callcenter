#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# One monitoring pass. It is a systemd timer rather than a daemon: a pass
# checks one simple signal per container, suppresses while the alert switch is
# running, and sends at most one SMS per failure signature per cooldown window.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CONFIG="${AICC_WATCH_CONFIG:-/etc/aicc/fs-watch.env}"
STATE="${AICC_WATCH_STATE:-/var/lib/aicc/fs-watch.state}"
LOCK="${AICC_WATCH_LOCK:-/run/aicc-fs-watch.lock}"
SMS_ENV="${AICC_SMS_ENV:-/etc/aicc-sms.env}"
COOLDOWN="${AICC_WATCH_COOLDOWN_SEC:-1800}"
STARTUP_GRACE="${AICC_WATCH_STARTUP_GRACE_SEC:-120}"
SMS_LOG="${AICC_SMS_LOG:-/var/log/aicc/sms.log}"
MAIN_CONTAINER="${AICC_MAIN_FS_CONTAINER:-aicc-freeswitch-1}"
POSTGRES_CONTAINER="${AICC_POSTGRES_CONTAINER:-aicc-postgres-1}"
APP_CONTAINER="${AICC_APP_CONTAINER:-aicc-aicc-1}"
ALERT_CONTAINER="${AICC_ALERT_FS_CONTAINER:-aicc-upgrade-alert-fs}"
HEALTH_URL="${AICC_WATCH_HEALTH_URL:-http://127.0.0.1:9090/healthz}"

mkdir -p "$(dirname "$STATE")" "$(dirname "$LOCK")"
exec 9>"$LOCK"
flock -n 9 || exit 0

[ -r "$CONFIG" ] || exit 0
# shellcheck disable=SC1090
. "$CONFIG"
[ "${ENABLED:-false}" = true ] || exit 0
[ -n "${PHONES:-}" ] || exit 0
STARTUP_GRACE="${STARTUP_GRACE_SEC:-$STARTUP_GRACE}"

container_running() {
  [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null || true)" = true ]
}

container_grace_active() {
  local container=$1 started created epoch
  started=$(docker inspect -f '{{.State.StartedAt}}' "$container" 2>/dev/null || true)
  created=$(docker inspect -f '{{.Created}}' "$container" 2>/dev/null || true)
  # A created but not-yet-started container has the zero timestamp. Use its
  # creation time so a compose recreate is covered by the same grace.
  case "$started" in
    ''|0001-01-01T00:00:00Z) started=$created ;;
  esac
  case "$started" in
    ''|0001-*) return 1 ;;
  esac
  epoch=$(date -d "$started" +%s 2>/dev/null || echo 0)
  [ "$epoch" -gt 0 ] && [ "$(( $(date +%s) - epoch ))" -lt "$STARTUP_GRACE" ]
}

check_fs() {
  container_running "$MAIN_CONTAINER" || return 1
  health=$(docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' \
    "$MAIN_CONTAINER" 2>/dev/null || true)
  [ "$health" = healthy ] || [ "$health" = none ]
}

check_postgres() {
  container_running "$POSTGRES_CONTAINER" || return 1
  docker exec -T "$POSTGRES_CONTAINER" pg_isready -U aicc -d aicc >/dev/null 2>&1
}

check_aicc() {
  container_running "$APP_CONTAINER" || return 1
  curl -fsS --max-time 5 "$HEALTH_URL" >/dev/null 2>&1
}

failed=()
if [ "${WATCH_FS:-true}" = true ] && ! container_grace_active "$MAIN_CONTAINER"; then
  check_fs || failed+=("FS")
fi
if [ "${WATCH_POSTGRES:-true}" = true ] && ! container_grace_active "$POSTGRES_CONTAINER"; then
  check_postgres || failed+=("PostgreSQL")
fi
if [ "${WATCH_AICC:-true}" = true ] && ! container_grace_active "$APP_CONTAINER"; then
  check_aicc || failed+=("AICC")
fi

if [ "${#failed[@]}" = 0 ]; then
  rm -f "$STATE"
  exit 0
fi

# A planned cutover has the alert switch in front; do not page a human for it.
if container_running "$ALERT_CONTAINER"; then
  rm -f "$STATE"
  logger -t aicc-fs-watch "components are down, alert switch is running; SMS suppressed"
  exit 0
fi

signature=$(IFS=,; printf '%s' "${failed[*]}")
now=$(date +%s)
last=0
last_signature=""
if [ -f "$STATE" ]; then
  read -r last last_signature < "$STATE" || true
  case "$last" in *[!0-9]*|'') last=0 ;; esac
  if [ "$now" -lt $((last + COOLDOWN)) ] && [ "$last_signature" = "$signature" ]; then
    exit 0
  fi
fi

if [ ! -r "$SMS_ENV" ]; then
  logger -t aicc-fs-watch "components down ($signature) but $SMS_ENV is missing; no SMS sent"
  exit 0
fi
# shellcheck disable=SC1090
set -a; . "$SMS_ENV"; set +a
if [ -z "${SMS_API_KEY:-}" ] || [ -z "${SMS_API_SECRET:-}" ]; then
  logger -t aicc-fs-watch "components down ($signature) but SMS credentials are not configured"
  exit 0
fi

content="test短信发送"

attempted=0
for phone in $PHONES; do
  attempted=1
  if SMS_PHONE="$phone" SMS_CONTENT="$content" python3 "$ROOT/upgrade-alert/sms-send.py" >/dev/null; then
    result=accepted
  else
    result=failed
  fi
  mkdir -p "$(dirname "$SMS_LOG")"
  chmod 700 "$(dirname "$SMS_LOG")" 2>/dev/null || true
  printf '%s phone=...%s result=%s components=%s\n' \
    "$(date '+%F %T %z')" "${phone: -4}" "$result" "$signature" >> "$SMS_LOG"
  chmod 600 "$SMS_LOG" 2>/dev/null || true
  logger -t aicc-fs-watch "components down ($signature); SMS $result for ...${phone: -4}"
done

# The provider says a timeout may already have been accepted; do not retry
# every timer tick. The cooldown is the deliberate next-attempt gate, keyed by
# the failed component set so a new component can still be reported.
if [ "$attempted" = 1 ]; then
  printf '%s\n%s\n' "$now" "$signature" > "$STATE"
fi
