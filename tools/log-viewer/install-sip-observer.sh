#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
set -euo pipefail

if [[ $EUID -ne 0 || $# -gt 1 ]]; then
  echo 'Usage as root: install-sip-observer.sh [comma-separated-udp-ports]' >&2
  exit 1
fi
command -v tcpdump >/dev/null
command -v python3 >/dev/null
ports=${1:-5080,6060}
python3 - "$ports" <<'PY'
import sys
ports = sys.argv[1].split(',')
assert 1 <= len(ports) <= 16 and all(port.isdecimal() and 1 <= int(port) <= 65535 for port in ports)
PY
source_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
test -f "$source_dir/sip_observer.py"
test -f /opt/aicc-log-viewer/server.py
if [[ -e /etc/systemd/system/aicc-sip-observer.service ]] && ! grep -q '/opt/aicc-log-viewer/sip_observer.py' /etc/systemd/system/aicc-sip-observer.service; then
  echo 'Refusing to replace an unrelated aicc-sip-observer.service.' >&2
  exit 1
fi
install -m 0644 "$source_dir/sip_observer.py" /opt/aicc-log-viewer/sip_observer.py
cat > /etc/systemd/system/aicc-sip-observer.service <<EOF
[Unit]
Description=AICC passive SIP header observer
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/bin/python3 /opt/aicc-log-viewer/sip_observer.py --directory /var/lib/aicc-sip-observer --ports ${ports}
Restart=on-failure
RestartSec=3
StateDirectory=aicc-sip-observer
StateDirectoryMode=0750
UMask=0077
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectControlGroups=true
CapabilityBoundingSet=CAP_NET_RAW CAP_NET_ADMIN CAP_SETUID CAP_SETGID
KillMode=control-group
TimeoutStopSec=10

[Install]
WantedBy=multi-user.target
EOF
install -d -m 0755 /etc/systemd/system/aicc-log-viewer.service.d
cat > /etc/systemd/system/aicc-log-viewer.service.d/sip-observer.conf <<'EOF'
[Service]
Environment=LOG_VIEWER_SIP_LOG_DIR=/var/lib/aicc-sip-observer
EOF
systemctl daemon-reload
systemctl enable --now aicc-sip-observer.service
systemctl restart aicc-sip-observer.service
systemctl restart aicc-log-viewer.service
systemctl is-active --quiet aicc-sip-observer.service
systemctl is-active --quiet aicc-log-viewer.service
printf 'SIP observer enabled for UDP ports %s. Evidence: /var/lib/aicc-sip-observer\n' "$ports"
