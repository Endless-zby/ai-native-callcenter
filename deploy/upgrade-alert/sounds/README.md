# Upgrade alert prompt

Put the recording here as:

```text
deploy/upgrade-alert/sounds/upgrade-alert.wav
```

Format:

```text
WAV, PCM signed 16-bit little-endian, 8 kHz, mono
```

Example conversion:

```bash
ffmpeg -i source.mp3 -ar 8000 -ac 1 -c:a pcm_s16le upgrade-alert.wav
```

Until the file exists, the alert switch plays a stock FreeSWITCH prompt so
the failover path can still be tested.
