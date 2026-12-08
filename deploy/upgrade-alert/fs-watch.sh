#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# One monitoring pass. It is a systemd timer rather than a daemon: a pass
# checks the main switch, suppresses while the alert switch is running, and
# sends at most one SMS per recipient per cooldown window.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CONFIG="${AICC_WATCH_CONFIG:-/etc/aicc/fs-watch.env}"
STATE="${AICC_WATCH_STATE:-/var/lib/aicc/fs-watch.state}"
LOCK="${AICC_WATCH_LOCK:-/run/aicc-fs-watch.lock}"
SMS_ENV="${AICC_SMS_ENV:-/etc/aicc-sms.env}"
COOLDOWN="${AICC_WATCH_COOLDOWN_SEC:-1800}"
SMS_LOG="${AICC_SMS_LOG:-/var/log/aicc/sms.log}"
MAIN_CONTAINER="${AICC_MAIN_FS_CONTAINER:-aicc-freeswitch-1}"
ALERT_CONTAINER="${AICC_ALERT_FS_CONTAINER:-aicc-upgrade-alert-fs}"

mkdir -p "$(dirname "$STATE")" "$(dirname "$LOCK")"
exec 9>"$LOCK"
flock -n 9 || exit 0

[ -r "$CONFIG" ] || exit 0
# shellcheck disable=SC1090
. "$CONFIG"
[ "${ENABLED:-false}" = true ] || exit 0
[ -n "${PHONES:-}" ] || exit 0

port_open() {
  ss -H -lntu 2>/dev/null | grep -Eq "[:.]$1[[:space:]]"
}

container_running() {
  [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null || true)" = true ]
}

main_up=1
container_running "$MAIN_CONTAINER" || main_up=0
port_open 5072 || main_up=0
port_open 5080 || main_up=0
# If AICC is reachable, its ESL link is a stronger signal than sockets alone.
# When AICC itself is down, leave the socket answer in place rather than paging
# for an application outage that is not a switch outage.
if [ "$main_up" = 1 ]; then
  readyz="$(curl -fsS --max-time 3 http://127.0.0.1:9090/readyz 2>/dev/null || true)"
  case "$readyz" in *"switch: down"*) main_up=0 ;; esac
fi

if [ "$main_up" = 1 ]; then
  rm -f "$STATE"
  exit 0
fi

# A planned cutover has the alert switch in front; do not page a human for it.
if container_running "$ALERT_CONTAINER"; then
  rm -f "$STATE"
  logger -t aicc-fs-watch "main FreeSWITCH is down, alert switch is running; SMS suppressed"
  exit 0
fi

now=$(date +%s)
if [ -f "$STATE" ]; then
  last=$(head -n 1 "$STATE" 2>/dev/null || echo 0)
  case "$last" in *[!0-9]*|'') last=0 ;; esac
  if [ "$now" -lt $((last + COOLDOWN)) ]; then
    exit 0
  fi
fi

if [ ! -r "$SMS_ENV" ]; then
  logger -t aicc-fs-watch "main FreeSWITCH is down but $SMS_ENV is missing; no SMS sent"
  exit 0
fi
# shellcheck disable=SC1090
set -a; . "$SMS_ENV"; set +a
if [ -z "${SMS_API_KEY:-}" ] || [ -z "${SMS_API_SECRET:-}" ]; then
  logger -t aicc-fs-watch "main FreeSWITCH is down but SMS credentials are not configured"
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
  printf '%s phone=...%s result=%s\n' "$(date '+%F %T %z')" "${phone: -4}" "$result" >> "$SMS_LOG"
  chmod 600 "$SMS_LOG" 2>/dev/null || true
  logger -t aicc-fs-watch "main FreeSWITCH down; SMS $result for ...${phone: -4}"
done

# The provider says a timeout may already have been accepted; do not retry
# every timer tick. The cooldown is the deliberate next-attempt gate.
if [ "$attempted" = 1 ]; then
  printf '%s\n' "$now" > "$STATE"
fi
