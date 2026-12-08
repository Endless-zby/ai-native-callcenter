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
