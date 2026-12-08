#!/bin/bash
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail

FS_HOME=/usr/local/freeswitch
CONF="$FS_HOME/conf"
VARS="$CONF/vars.xml"

[ -n "${FS_LOCAL_IP:-}" ] || { echo "FS_LOCAL_IP is required" >&2; exit 1; }
[ -n "${FS_EXTERNAL_IP:-}" ] || { echo "FS_EXTERNAL_IP is required" >&2; exit 1; }
FS_DOMAIN="${FS_DOMAIN:-$FS_EXTERNAL_IP}"

set_var() {
  local name="$1" value="$2"
  if grep -q "data=\"$name=" "$VARS"; then
    sed -i "s|\(<X-PRE-PROCESS cmd=\"set\" data=\"$name=\)[^\"]*\"|\1$value\"|" "$VARS"
  else
    sed -i "s|</include>|  <X-PRE-PROCESS cmd=\"set\" data=\"$name=$value\"/>\n</include>|" "$VARS"
  fi
}

set_var local_ip_v4 "$FS_LOCAL_IP"
set_var external_rtp_ip "$FS_EXTERNAL_IP"
set_var external_sip_ip "$FS_EXTERNAL_IP"
set_var domain "$FS_DOMAIN"
set_var internal_sip_port 5072
set_var external_sip_port 5080
set_var internal_auth_calls false

# Use the same media sockets the main switch publishes. The test edge maps only
# 20000-20099, while the stock image defaults to 20000-25999; a call answered on
# an unmapped high port would look connected but carry no audio.
SWITCH="$CONF/autoload_configs/switch.conf.xml"
RTP_START="${FS_RTP_START_PORT:-${RTP_START:-20000}}"
RTP_END="${FS_RTP_END_PORT:-${RTP_END:-20099}}"
put_param() {
  local file="$1" name="$2" value="$3"
  if grep -q "<param name=\"$name\" value=" "$file"; then
    sed -i "s|<param name=\"$name\" value=\"[^\"]*\"/>|<param name=\"$name\" value=\"$value\"/>|" "$file"
  else
    sed -i "s|<settings>|<settings>\n    <param name=\"$name\" value=\"$value\"/>|" "$file"
  fi
}
[ -f "$SWITCH" ] || { echo "missing $SWITCH" >&2; exit 1; }
put_param "$SWITCH" rtp-start-port "$RTP_START"
put_param "$SWITCH" rtp-end-port "$RTP_END"

# Prefer the operator's prompt. Until it is supplied, use a stock prompt so the
# image is still testable; the README says where to put the real file.
SOUND=/usr/local/freeswitch/sounds/aicc-upgrade/upgrade-alert.wav
if [ ! -s "$SOUND" ]; then
  SOUND="$FS_HOME/sounds/en/us/callie/ivr/ivr-thank_you_for_calling.wav"
fi
set_var upgrade_alert_sound "$SOUND"

# The business entrypoint generated TLS material; this image still has TLS
# profiles, so make a self-signed pair when none was mounted.
mkdir -p "$FS_HOME/certs"
if [ ! -s "$FS_HOME/certs/wss.pem" ]; then
  tmp="$(mktemp -d)"
  openssl req -x509 -nodes -newkey rsa:2048 -days 3650 -subj "/CN=$FS_DOMAIN" \
    -keyout "$tmp/key.pem" -out "$tmp/crt.pem" >/dev/null 2>&1
  cat "$tmp/crt.pem" "$tmp/key.pem" > "$FS_HOME/certs/wss.pem"
  chmod 600 "$FS_HOME/certs/wss.pem"
  rm -rf "$tmp"
fi

chown -R freeswitch:freeswitch "$FS_HOME"/{conf,db,log,certs,run} 2>/dev/null || true
exec "$@"
