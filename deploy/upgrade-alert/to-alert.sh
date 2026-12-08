#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Stop the main switch and give its 5072/5080 sockets to the alert switch.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
ALERT="$ROOT/upgrade-alert/docker-compose.yml"
PORTS=(5072 5080)

port_open() {
  ss -H -lntu 2>/dev/null | grep -Eq "[:.]$1[[:space:]]"
}

wait_ports() {
  local want="$1" i
  for i in $(seq 1 30); do
    local all=1 p
    for p in "${PORTS[@]}"; do
      if [ "$want" = open ]; then
        port_open "$p" || all=0
      else
        port_open "$p" && all=0
      fi
    done
    [ "$all" = 1 ] && return 0
    sleep 1
  done
  return 1
}

cd "$ROOT"
echo "stopping main FreeSWITCH"
docker compose stop freeswitch
wait_ports closed || {
  echo "SIP ports are still held after stopping the main switch" >&2
  docker compose up -d --no-deps freeswitch || true
  exit 1
}

echo "starting upgrade-alert FreeSWITCH"
docker compose --env-file "$ROOT/.env" -f "$ALERT" up -d
if ! wait_ports open; then
  echo "upgrade-alert did not take 5072/5080; restoring main FreeSWITCH" >&2
  docker compose --env-file "$ROOT/.env" -f "$ALERT" stop || true
  docker compose up -d --no-deps freeswitch || true
  exit 1
fi

echo "alert switch is serving calls on 5072 and 5080"
