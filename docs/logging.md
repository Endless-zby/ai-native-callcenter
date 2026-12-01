# Reading request and call logs

The application writes to stderr and, by default, `logs/aicc-<starttime>.log`
relative to its working directory. Each process start opens a new file.
`AICC_LOG_DIR` changes the directory. `AICC_ENV=dev` uses text; `prod` uses JSON.
The default `AICC_LOG_LEVEL=info` includes request/control results, actual party
state changes, model turn boundaries, playback drain and audio summaries.
No browser upload, centralized search service or automatic diagnostic bundle
is required. Browser diagnostics stay in the local developer console.

## Start with the failed request or call

1. In the browser developer tools, open Network and select the failed API
   request. Copy its response header `X-Request-ID`. Browser console entries
   beginning `[aicc] HTTP_REQUEST_FAILED`, `HTTP_PARSE_ERROR` or
   `HTTP_BODY_ERROR` also carry `requestId` when a response provided one.
2. Search that ID in the application log. Call-control request/result records
   carry both `requestId` and `callId`; copy the latter to follow the whole call.
3. Search `callId` across all process log files, since a restart creates another
   file. Inspect `partyId` and `channelId` to distinguish the call's legs.
4. Use a command result's `channelId` to find the related switch-boundary
   record. An asynchronous switch observation may arrive before the HTTP
   completion; use IDs and event meaning rather than file adjacency.

Linux/macOS, from the application's working directory:

```sh
ls -t logs/aicc-*.log | head
tail -F logs/aicc-20261201-120000.log
rg --fixed-strings 'REQUEST-ID-HERE' logs/ -g 'aicc-*.log'
rg --fixed-strings 'CALL-UUID-HERE' logs/ -g 'aicc-*.log'
rg 'HTTP_REQUEST_COMPLETED|CALL_OPERATION_RESULT|PARTY_STATE_CHANGED' logs/ -g 'aicc-*.log'
```

PowerShell:

```powershell
$latestLog = Get-ChildItem ./logs/aicc-*.log | Sort-Object LastWriteTime -Descending | Select-Object -First 1
Get-Content -LiteralPath $latestLog.FullName -Tail 100 -Wait
Select-String -Path ./logs/aicc-*.log -SimpleMatch 'REQUEST-ID-HERE'
Select-String -Path ./logs/aicc-*.log -SimpleMatch 'CALL-UUID-HERE'
```

The follow command runs until interrupted. Use another terminal for searches.
For JSON logs, inspect records structurally when matching a particular key:

```powershell
Get-Content ./logs/aicc-*.log | ForEach-Object { $_ | ConvertFrom-Json } |
  Where-Object { $_.callId -eq 'CALL-UUID-HERE' } |
  Select-Object time, event, msg, turn, outcome, state, durationMs
```

Do not parse dev text logs as JSON. In containers, use the deployment's app
service stderr (`docker compose -f deploy/docker-compose.yml logs --tail=200 -f aicc`
for this repository's compose stack) or its configured log volume. A host-side relative `logs/` is not the
container's working-directory log folder.

## What the main records mean

| Event / existing message | Meaning and useful fields |
| --- | --- |
| `HTTP_REQUEST_COMPLETED` | One ordinary API request's committed status, route template, requestId, durationMs and responseBytes. No request/response body or query values. Static assets are omitted. |
| `CALL_OPERATION_REQUESTED` | A validated control reached its existing service call; requestId and callId connect it to the access record. Earlier validation/auth refusals appear in access logs. |
| `CALL_OPERATION_RESULT` | `ACCEPTED`, `UNCONFIRMED` or `FAILED` when the existing service returned. This is not proof a phone answered or hung up. |
| `CALL_COMMAND_REQUESTED` | Existing coordinator resolved the selected operation to a channel; callId links to channelId. |
| `SWITCH_COMMAND_RESULT` | Selected adapter command returned: sanitized command name, channelId, outcome and durationMs. Detailed non-control commands remain DEBUG. |
| `PARTY_STATE_CHANGED` | A party actually changed state; callId, partyId, channelId, fromState, state, trigger and available cause. Re-bridging a TALKING party remains a no-op. |
| `SSE_OPENED` / `SSE_CLOSED` | Stream lifecycle, replay count/reset and available close reason. Successful streams do not produce a second ordinary access-completion line. |
| `MODEL_RESPONSE_STARTED` / `MODEL_RESPONSE_FINISHED` | Local model turn boundaries and audio/abandonment facts. The logger's callId identifies the conversation. |
| `MODEL_RESPONSE_INTERRUPTED` | Provider interruption observed for the local turn, with its reason and whether it was current. Existing barge-in records add playback details. |
| `MODEL_PLAYBACK_DRAINED` | Existing playback watch completed for that turn. It is distinct from generation ending and is not a physical device listening measurement. |
| `TOOL_CALL_REQUESTED` / `TOOL_CALL_HANDLED` | Model tool identity, local turn, phase, duration, result flag and guard-refusal flag. A handled result may still wait in the existing batch before being sent. |
| `first media` / `first bot audio` / `turn latency` | Existing observations at their documented local media/queue boundaries. |
| `ai uplink clock` | Existing final received/sent/filled/dropped/hushed/listening counts. Frames filled with silence are distinct from real caller media. |
| `AUDIO_SUMMARY` (`ai rtp summary`) | Teardown snapshot of RTP send/idle/late and inbound jitter/drop counters, not a recording or per-frame trace. |

An ESL timeout still returns HTTP 202 where the existing API specifies it:
the switch may execute the command later. Do not automatically retry a hangup
or transfer because its log says UNCONFIRMED. Find the later actual state or
background-job outcome. `PARTY_RELEASED` describes one leg; inspect all parties
and the final CDR to understand the whole call.

## More detail when reproducing

Set `AICC_LOG_LEVEL=debug` in the application's existing environment/.env and
apply it on the next normal restart. Do not restart a live call just to obtain
logs. This enables existing provider event summaries, including available
response/item IDs, sizes and switch details. Model audio/text deltas are not
printed at INFO, and no new raw audio, prompt, transcript or tool body capture
is introduced. Return to INFO after a short reproduction to limit volume.

In browser developer tools, enable Preserve log and show Verbose messages to
see DEBUG console records such as `SSE_OPENED`, `SSE_DISCONNECTED`, `SSE_RESET`
and `SSE_CALL_EVENT_RECEIVED`. Inspect `eventType`, `seq` and `callId` together.
`SSE_LISTENER_FAILED` reports failure metadata without adding full payloads.
The existing page/transcript error boundaries and React/browser exception
reports retain their original console errors and stack traces.

The native EventSource does not expose the response header to JavaScript;
Network can show the stream's X-Request-ID. No new application-level receipt
acknowledgement is added. A written event does not prove browser receipt, a
listener invocation does not prove render completion, and sequence gaps in a
permission-filtered stream are expected.

## Limits

- If no response reaches the browser, it may have no requestId; the server may
  nevertheless have executed the request. Use call identity and the time range.
- Request IDs are correlation metadata, never credentials or globally trusted
  identity. Overlong/control-bearing supplied IDs are hashed before logging
  and returning the header.
- Missing RTP/model/teardown records are missing evidence, not proof of silence
  or success. A crashed process may never emit its final summary.
- Media statistics show the application's boundaries. Browser WebRTC, carrier
  and customer-device evidence require those systems' own diagnostics.
- Existing synchronous log I/O, file retention and disk-capacity limitations
  remain. This change adds no rotation or slow-disk isolation.
- Browser console output is local and can disappear on tab closure. Review
  diagnostic material before sharing; existing logs/CDRs may contain customer
  data even though these new records exclude complete content and credentials.

## Reducing output and reverting

Raising the existing log-level threshold hides the new INFO records and useful
existing INFO records together. It is a temporary volume mitigation, not a
feature rollback or protection against a blocked log sink. Apply configuration
changes through the normal restart procedure, accounting for active calls.

To remove this change, reverse its reviewed instrumentation, request-ID header,
contract description and browser diagnostics together, then rebuild and deploy
normally. No database rollback is needed. Preserve unrelated local changes;
do not reset a shared dirty checkout. Deployment and restart remain separate
actions from source review and Git submission.
