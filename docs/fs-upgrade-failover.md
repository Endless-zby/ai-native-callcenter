# FreeSWITCH upgrade failover

This runbook describes the maintenance switch used while the main FreeSWITCH
image is being replaced. It is deliberately a port takeover, not an SBC: the
main switch stops, a small alert switch binds the same host sockets for the
upgrade window, and the main switch is started again afterwards.

## What the caller hears

Every call on the internal and external SIP profiles is answered by the alert
switch. It waits 300 ms, plays one prompt, and hangs up:

```text
/usr/local/freeswitch/sounds/aicc-upgrade/upgrade-alert.wav
```

The prompt is 8 kHz mono signed 16-bit PCM WAV. When the file is absent the
image falls back to a stock FreeSWITCH prompt, so the cutover itself can still
be tested.

## Ports and media

The alert switch uses the same public sockets as the main switch:

```text
5072/udp+tcp  internal profile
5080/udp+tcp  external/carrier profile
```

It also uses the same RTP range as the deployment (`RTP_START`/`RTP_END`, the
test and production edge currently maps 20000-20099). A mismatch here produces
a call that connects and executes `playback` but has no audio, because media is
sent to a port the edge does not forward.

## Prerequisites

```text
Docker Engine and Compose v2
host networking for the switch containers
/opt/aicc checkout containing this runbook
FS_LOCAL_IP, FS_EXTERNAL_IP, SWITCH_DOMAIN, RTP_START and RTP_END in deploy/.env
the operator prompt at deploy/upgrade-alert/sounds/upgrade-alert.wav
```

The alert image needs no PostgreSQL, ESL consumer, queue, agent registration,
recording, or webhook worker.

## Build once, before the maintenance window

```bash
cd /opt/aicc/deploy
FS_ALERT_BASE_IMAGE="${AICC_FS_IMAGE:-rasonyang/freeswitch-aicc:v0.9.1}" \
  ./upgrade-alert/build.sh
```

The resulting image is named:

```text
aicc-freeswitch:upgrade-alert
```

Do not build it during the cutover. Pull or build it while the main switch is
still serving calls.

## The server command

On the test and production hosts the command is installed as:

```text
/usr/local/bin/aicc -> /opt/aicc/deploy/aicc
```

It only switches switches; it never builds or upgrades an image.

```text
aicc             show usage
aicc -update     stop main FS; start upgrade-alert FS
aicc -main       stop upgrade-alert FS; start main FS
```

`aicc -update` is the upgrade-window command. `aicc -main` is the recovery
command.

## Upgrade window

1. Choose a maintenance window. Calls in progress are cut off when the main
   switch stops.
2. Run:

   ```bash
   aicc -update
   ```

3. Verify the alert switch owns both sockets:

   ```bash
   ss -H -lntu | grep -E ':(5072|5080) '
   docker exec aicc-upgrade-alert-fs fs_cli -P 18021 -p ClueCon -x 'sofia status'
   ```

4. Upgrade the main switch image manually.
5. Run:

   ```bash
   aicc -main
   ```

6. Verify the main switch is healthy and both profiles are back:

   ```bash
   docker ps --filter name=aicc-freeswitch-1
   docker exec aicc-freeswitch-1 fs_cli -P 18021 -p <password> -x 'sofia status'
   ```

## Failure handling

`to-alert.sh` and `to-main.sh` wait for the ports to become free and then for
the replacement switch to bind both. If the alert switch fails to bind,
`to-alert.sh` restarts the main switch. If the main switch fails to bind,
`to-main.sh` restarts the alert switch. Do not run `docker compose down`, remove
volumes, or start both switches at once: both use host networking and the same
sockets.

## Expected limitations

- Active calls are interrupted at the stop.
- There is a short gap between the two switches binding, so a new call in that
  window can fail.
- Agent phones lose registration and re-register when the main switch returns.
- Calls served by the alert switch have no CDR, recording, queue or webhook.
- The alert switch is CDR-free by design; it is not a degraded call centre.

## Prompt generation

The checked-in prompt was generated with Qwen TTS (`qwen3-tts-flash`, voice
Cherry) and converted to 8 kHz mono PCM WAV. To replace it:

```bash
ffmpeg -i source.wav -ar 8000 -ac 1 -c:a pcm_s16le \
  deploy/upgrade-alert/sounds/upgrade-alert.wav
```

No image rebuild is needed when only the prompt changes: it is mounted at
runtime. Restart the alert container after replacing the file while it is
running.
