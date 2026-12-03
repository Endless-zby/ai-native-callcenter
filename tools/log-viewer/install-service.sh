#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Install only the standalone viewer. The business containers are not modified.
set -euo pipefail

if [[ $EUID -ne 0 ]]; then
  echo 'Run as root (sudo -i first).' >&2
  exit 1
fi
if [[ $# -gt 2 ]]; then
  echo 'Usage: install-service.sh [bind-address] [port]' >&2
  exit 1
fi
source_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
bind_address=${1:-10.1.91.56}
port=${2:-9080}
for required in python3 docker systemctl install; do
  command -v "$required" >/dev/null
done
python3 -c 'import ipaddress,sys; ipaddress.ip_address(sys.argv[1]); assert 1 <= int(sys.argv[2]) <= 65535' "$bind_address" "$port"
log_dir=$(docker volume inspect --format '{{.Mountpoint}}' aicc_app-logs)
test -d "$log_dir"
for viewer_file in server.py index.html callback_api.py callbacks.js conversation-export.js; do
  test -f "$source_dir/$viewer_file"
done
if [[ -e /etc/systemd/system/aicc-log-viewer.service ]] && ! grep -q '/opt/aicc-log-viewer/server.py' /etc/systemd/system/aicc-log-viewer.service; then
  echo 'Refusing to replace an unrelated aicc-log-viewer.service.' >&2
  exit 1
fi
install -d -m 0755 /opt/aicc-log-viewer
install -m 0644 "$source_dir/server.py" "$source_dir/index.html" "$source_dir/callback_api.py" "$source_dir/callbacks.js" "$source_dir/conversation-export.js" /opt/aicc-log-viewer/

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

python3 - "$log_dir" "$bind_address" "$port" <<'PY'
import json
from pathlib import Path
import sys

log_dir, address, port = sys.argv[1:]
unit = '''[Unit]
Description=AICC read-only log viewer
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=-/etc/aicc-log-viewer.env
ExecStart=/usr/bin/python3 /opt/aicc-log-viewer/server.py --log-dir {log_dir} --host {address} --port {port} --password-file /etc/aicc-log-viewer.json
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
'''.format(log_dir=json.dumps(log_dir), address=address, port=int(port))
Path('/etc/systemd/system/aicc-log-viewer.service').write_text(unit)
PY
systemctl daemon-reload
systemctl enable aicc-log-viewer.service
systemctl restart aicc-log-viewer.service
systemctl is-active --quiet aicc-log-viewer.service
printf 'VIEWER_URL=http://%s:%s/\n' "$bind_address" "$port"
