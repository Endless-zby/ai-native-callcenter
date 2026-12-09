# Upgrade alert switch

This is a separate FreeSWITCH image for the upgrade window. It binds the same
host ports as the main switch and plays one prompt on every call:

```text
5072/udp+tcp  internal profile context
5080/udp+tcp  external/carrier profile context
```

The main switch must be stopped first. These scripts do exactly that and put
the sockets back afterwards; they do not build or upgrade anything.

## Prompt

Put the recording at:

```text
deploy/upgrade-alert/sounds/upgrade-alert.wav
```

Use an 8 kHz mono signed 16-bit PCM WAV:

```bash
ffmpeg -i source.mp3 -ar 8000 -ac 1 -c:a pcm_s16le upgrade-alert.wav
```

Until the file exists the image falls back to a stock FreeSWITCH prompt, so
the cutover can be exercised without the final recording.

## Build once, before the window

```bash
cd /opt/aicc/deploy
./upgrade-alert/build.sh
```

On this test host the derived switch image already exists, so the build can use:

```bash
FS_ALERT_BASE_IMAGE=aicc-freeswitch:5072 ./upgrade-alert/build.sh
```

The image is named:

```text
aicc-freeswitch:upgrade-alert
```

## Upgrade window

The server command is installed as `/usr/local/bin/aicc`:

```bash
aicc             # usage
aicc -update     # stop main FS, start the alert switch
aicc -main       # stop the alert switch, start the main FS
```

The caller now hears the alert prompt once and is hung up. Upgrade the main
FreeSWITCH image while this runs.

The underlying scripts are `to-alert.sh` and `to-main.sh`. Both check that
5072/5080 are actually bound by the new process and roll back if the other
switch fails to take them. The full runbook is
[docs/fs-upgrade-failover.md](../../docs/fs-upgrade-failover.md).

## Expected limitations

- Calls in progress when the main switch stops are cut off.
- There is a short gap between stopping one switch and the other binding.
- Agent phones lose registration and re-register when the main switch returns.
- Calls handled by the alert switch have no CDR, recording, queue or webhook.

## Component SMS monitor

The monitor is a systemd timer, not a daemon. Every 30 seconds it checks one
simple signal for each component, suppresses alerts while the upgrade-alert
switch is running, and sends at most one SMS per failed-component signature per
cooldown window (30 minutes by default).

It deliberately does **not** consult AICC `/readyz`, check SIP ports, or run a
database query. During an AICC restart `/readyz` can transiently say
`switch: down` while FreeSWITCH is healthy; that caused a false SMS and is not
part of this monitor.

### Checks

| Component | Container | Probe |
|---|---|---|
| FreeSWITCH | `aicc-freeswitch-1` | running and Docker health `healthy` |
| PostgreSQL | `aicc-postgres-1` | `pg_isready -U aicc -d aicc` inside the container |
| AICC | `aicc-aicc-1` | HTTP `GET /healthz` on `127.0.0.1:9090` |

Each component has exactly one probe. A container created or restarted within
`STARTUP_GRACE_SEC` (120 seconds) is skipped, so a deployment or database
restart does not page. There is no consecutive-failure gate.

The PostgreSQL probe runs the client already inside the container. It does not
build or recreate anything, does not expose the database port, and does not
need a password: `pg_isready` only checks that the server accepts connections.

### Configuration

Host configuration is root-only:

```text
/etc/aicc/fs-watch.env    runtime switches and recipients
/etc/aicc-sms.env         SMS_API_KEY and SMS_API_SECRET
/var/lib/aicc/fs-watch.state   last SMS time and failed-component signature
/var/log/aicc/sms.log     one line per SMS attempt, including components
```

`/etc/aicc/fs-watch.env`:

```dotenv
ENABLED=true
PHONES="13800138000"

WATCH_FS=true
WATCH_POSTGRES=true
WATCH_AICC=true
STARTUP_GRACE_SEC=120
```

`ENABLED=false` or an empty `PHONES` disables sending without touching the
timer. `WATCH_*` can disable one component. The script also accepts
`AICC_WATCH_COOLDOWN_SEC` (default 1800), `AICC_WATCH_HEALTH_URL`, and container
name overrides as environment variables.

Set the SMS account without putting it in this repository or an `aicc -l`
listing:

```bash
aicc -c 'username|password'
```

The message text is fixed in `fs-watch.sh` as `test短信发送`; this is
deliberate so the template is not configurable from the notification list.
The failed components are recorded in `/var/log/aicc/sms.log` as
`components=FS,PostgreSQL,AICC`; they are not added to the SMS body.

### Install

Install the timer after the SMS account has approved the content and signature:

```bash
install -d -m 755 /etc/aicc
install -m 600 /dev/null /etc/aicc/fs-watch.env
cat >/etc/aicc/fs-watch.env <<'EOF'
ENABLED=false
PHONES=""
WATCH_FS=true
WATCH_POSTGRES=true
WATCH_AICC=true
STARTUP_GRACE_SEC=120
EOF
aicc -c 'username|password'
install -m 644 deploy/upgrade-alert/fs-watch.service /etc/systemd/system/aicc-fs-watch.service
install -m 644 deploy/upgrade-alert/fs-watch.timer /etc/systemd/system/aicc-fs-watch.timer
systemctl daemon-reload
systemctl enable --now aicc-fs-watch.timer
```

Then configure recipients and enable:

```bash
aicc -a 13800138000
aicc -l
aicc -t enable
aicc -log
```

`aicc -t disable` stops sending; it does not stop the timer. The timer remains
the same 30-second schedule:

```text
OnBootSec=30s
OnUnitActiveSec=30s
```

### Alert behavior

- One pass sends one SMS even when several components fail.
- The failure signature is the sorted component list, for example
  `PostgreSQL,AICC`.
- The same signature is suppressed for the cooldown window; a different
  signature can alert immediately.
- All components healthy clears both the failure state and the cooldown state.
- If the upgrade-alert switch is running, failures are treated as a planned
  cutover and no SMS is sent.
- No recovery SMS is sent by default.

Logs:

```bash
journalctl -t aicc-fs-watch --since "30 minutes ago"
tail -20 /var/log/aicc/sms.log
```

### Verify

```bash
# all components should be normal and should not send
systemctl start aicc-fs-watch.service
journalctl -t aicc-fs-watch --since "1 minute ago"

# individual probes
docker inspect -f '{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' aicc-freeswitch-1
docker exec aicc-postgres-1 pg_isready -U aicc -d aicc
curl -fsS http://127.0.0.1:9090/healthz
```

Expected failure combinations:

```text
FS stopped        -> FS (and AICC may be unhealthy if it depends on FS)
PostgreSQL stopped -> PostgreSQL (and AICC may be unhealthy)
AICC stopped      -> AICC
```

The monitor is a liveness check, not a SIP/RTP probe or an end-to-end call
test.

## Per-number prompts from the web console

Admins manage prompts at **System → Upgrade prompts**. The files are the only
source of truth; no database row is involved:

```text
/data/aicc/alert-prompts/
  default.wav
  8888.wav
  95001.wav
```

The AICC container mounts this directory read-write at
`/var/lib/aicc/alert-prompts`; the alert switch mounts it read-only at
`/usr/local/freeswitch/sounds/aicc-prompts`.

Prepare the host directory once. The application runs as the image's
`nonroot` user (UID 65532), while the alert switch only needs read access:

```bash
sudo install -d -o 65532 -g 65532 -m 755 /data/aicc/alert-prompts
# Optional fallback; leave it absent to use the image's stock prompt.
sudo cp deploy/upgrade-alert/sounds/upgrade-alert.wav \
  /data/aicc/alert-prompts/default.wav
sudo chmod 644 /data/aicc/alert-prompts/default.wav
```

The alert switch chooses:

```text
<destination_number>.wav -> default.wav -> stock prompt
```

On the next call it reads the current file; no restart or `reloadxml` is
needed after an upload or replacement.
