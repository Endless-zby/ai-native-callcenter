#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Stop the alert switch and give 5072/5080 back to the main switch.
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
echo "stopping upgrade-alert FreeSWITCH"
docker compose --env-file "$ROOT/.env" -f "$ALERT" stop || true
wait_ports closed || {
  echo "SIP ports are still held after stopping the alert switch" >&2
  exit 1
}

echo "starting main FreeSWITCH"
docker compose up -d --no-deps freeswitch
if ! wait_ports open; then
  echo "main FreeSWITCH did not take 5072/5080; restoring alert switch" >&2
  docker compose stop freeswitch || true
  docker compose --env-file "$ROOT/.env" -f "$ALERT" up -d || true
  exit 1
fi

echo "main switch is back on 5072 and 5080"
