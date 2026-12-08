#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Install only the standalone viewer. The business containers are not modified.
set -euo pipefail

if [[ $EUID -ne 0 ]]; then
  echo 'Run as root (sudo -i first).' >&2
  exit 1
fi
if [[ $# -gt 3 ]]; then
  echo 'Usage: install-service.sh [bind-address] [port] [loopback-proxy-port]' >&2
  exit 1
fi
source_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
bind_address=${1:-10.1.91.56}
port=${2:-9080}
proxy_port=${3:-0}
for required in python3 docker systemctl install; do
  command -v "$required" >/dev/null
done
python3 -c 'import ipaddress,sys; ipaddress.ip_address(sys.argv[1]); assert 1 <= int(sys.argv[2]) <= 65535; assert 0 <= int(sys.argv[3]) <= 65535' "$bind_address" "$port" "$proxy_port"
log_dir=$(docker volume inspect --format '{{.Mountpoint}}' aicc_app-logs)
test -d "$log_dir"
for viewer_file in server.py index.html callback_api.py callbacks.js conversation-export.js call_trace.py log_blocks.py call-trace.js; do
  test -f "$source_dir/$viewer_file"
done
if [[ -e /etc/systemd/system/aicc-log-viewer.service ]] && ! grep -q '/opt/aicc-log-viewer/server.py' /etc/systemd/system/aicc-log-viewer.service; then
  echo 'Refusing to replace an unrelated aicc-log-viewer.service.' >&2
  exit 1
fi
install -d -m 0755 /opt/aicc-log-viewer
install -m 0644 "$source_dir/server.py" "$source_dir/index.html" "$source_dir/callback_api.py" "$source_dir/callbacks.js" "$source_dir/conversation-export.js" "$source_dir/call_trace.py" "$source_dir/log_blocks.py" "$source_dir/call-trace.js" /opt/aicc-log-viewer/

python3 - <<'PY'
import hashlib
import json
import os
from pathlib import Path
import secrets

path = Path('/etc/aicc-log-viewer.json')
if path.exists():
    print('Existing browser login retained. Credentials were not changed.')
else:
    password = secrets.token_urlsafe(12)
    credentials = {'username': 'logs', 'passwordHash': hashlib.sha256(password.encode()).hexdigest()}
    with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'w') as stream:
        json.dump(credentials, stream)
    print('VIEWER_USERNAME=logs')
    print('VIEWER_PASSWORD=' + password)
PY

fs_log_dir=$(docker volume inspect --format '{{.Mountpoint}}' aicc_fs-log 2>/dev/null || true)
python3 - "$log_dir" "$bind_address" "$port" "$fs_log_dir" "$proxy_port" <<'PY'
import json
from pathlib import Path
import sys

log_dir, address, port, fs_log_dir, proxy_port = sys.argv[1:]
proxy_arg = f' --proxy-port {int(proxy_port)}' if int(proxy_port) else ''
unit = '''[Unit]
Description=AICC read-only log viewer
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
Environment=LOG_VIEWER_FS_LOG_DIR={fs_log_dir}
EnvironmentFile=-/etc/aicc-log-viewer.env
ExecStart=/usr/bin/python3 /opt/aicc-log-viewer/server.py --log-dir {log_dir} --host {address} --port {port} --password-file /etc/aicc-log-viewer.json{proxy_arg}
Restart=on-failure
RestartSec=3
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ProtectKernelTunables=true
ProtectControlGroups=true

[Install]
WantedBy=multi-user.target
'''.format(log_dir=json.dumps(log_dir), address=address, port=int(port), fs_log_dir=json.dumps(fs_log_dir), proxy_arg=proxy_arg)
Path('/etc/systemd/system/aicc-log-viewer.service').write_text(unit)
PY
systemctl daemon-reload
systemctl enable aicc-log-viewer.service
systemctl restart aicc-log-viewer.service
systemctl is-active --quiet aicc-log-viewer.service
printf 'VIEWER_URL=http://%s:%s/\n' "$bind_address" "$port"
