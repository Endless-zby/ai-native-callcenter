# Reading request and call logs

The application writes to stderr and, by default, `logs/aicc-<starttime>.log`
relative to its working directory. Each process start opens a new file.
`AICC_LOG_DIR` changes the directory. `AICC_ENV=dev` uses text; `prod` uses JSON.
The default `AICC_LOG_LEVEL=info` includes request/control results, actual party
state changes, model turn boundaries, playback drain and audio summaries. It
also captures complete model prompts, instruction updates, final caller/model
transcripts, tool arguments and tool results. These records contain customer
conversation data.
No browser upload, centralized search service or automatic diagnostic bundle
is required. Browser diagnostics stay in the local developer console.

## Browser viewer

On the current production deployment, open `http://10.1.91.56:9080/` and sign
in with the separate log-viewer account supplied during installation. No SSH
tunnel or terminal is needed for ordinary use. The independent
`aicc-log-viewer.service` starts at boot; its files are in
`/opt/aicc-log-viewer`, outside the application's build checkout. Login is
required for both the page and its live event stream. This HTTP endpoint is
intended for the existing internal network.

The standalone viewer in `tools/log-viewer` serves a static page and streams
appended records through a separate read-only Python process. It does not add
an application route or restart the call service. Python 3.10+ is required.

For an optional temporary instance on another host, after copying the files:

```sh
cd /opt/aicc
LOG_DIR=$(docker volume inspect --format '{{.Mountpoint}}' aicc_app-logs)
python3 tools/log-viewer/server.py --log-dir "$LOG_DIR" --host 127.0.0.1 --port 9080
```

From a workstation, in another terminal:

```sh
ssh -N -L 9080:127.0.0.1:9080 home@10.1.91.56
```

Open `http://127.0.0.1:9080/`. The page loads the most recent 300 cached records
and follows new ones. Filters include text, event, level, call/request/channel
IDs and local time range. Click an event to inspect the full JSON or an ID to
filter it. Pause freezes the display while bounded reception continues.

Open **选择事件** to check multiple events. Any selected event matches (exact
names, OR); the optional **事件关键词** and other filters apply at the same
time. **清空选择** removes those selections and **重置筛选** clears all filters.
The same selections are sent to history queries and conversation exports.

To export conversations, set event/time/ID filters and click **导出对话 TXT**.
The filters select call IDs across all history pages. The export then includes
the selected calls' whole available user/model dialogue and tool arguments and
results, grouped by call ID and ordered by time, even outside the selection's
time range. It downloads plain UTF-8 text, without session prompts, internal
text cues or duplicate wire echoes. Missing fragments/results and muted or
unfinished model text are labelled. The button can cancel the export; changing
filters cancels it too. Exports are limited to 1000 calls and 50 MiB of retained
dialogue data, with an explicit error instead of a truncated download. This
requires the server viewer and its `conversation-export.js` asset; it does not
export offline imports. Only logs still on disk can be included.

For older records, set the same call/request/channel ID, text, event, level,
category or local time filters and click **查询历史**. This searches all
`aicc-*.log` files in the server's configured log directory, including earlier
process starts and records outside the live cache. Results are newest first,
with up to 500 matches per page; **更早记录** loads the next page. Changing a
filter in history mode reruns the server query. **实时连接** returns to live
logs. The date is displayed alongside the time to distinguish days.

Live mode caches at most 1000 records, initially from the latest file's last
512 KiB. Each browser retains 3000 and displays up to 500 matches. File
switching follows timestamped `aicc-*.log` filenames; late writes to an older
process's file are not followed. Oversized lines, slow clients and expired
resume points produce explicit viewer warnings. History queries read disk
separately in bounded 4 MiB requests, applying filters before pagination;
they do not depend on either live cache. The page continues scanning until it
finds 500 matches or reaches the oldest file, with progress shown while it
searches. Queries can be cancelled by returning to live mode. Individual
lines over 256 KiB are skipped with a warning. Deleted or replaced files may
expire a history cursor; rerun the query. Browser receipt is not evidence
that a person heard call audio.

The installed viewer is a separate copy: updating the application's checkout
or rebuilding its containers does not update `/opt/aicc-log-viewer`. To
enable history queries on an existing installation, copy the updated
`tools/log-viewer` directory to the host and rerun its `install-service.sh`
as root. This installs both `server.py` and `index.html`, retains the existing
login, and restarts only `aicc-log-viewer.service`. Refresh the browser after
the update. Updating only the page leaves the history endpoint unavailable.

The CLI listener defaults to loopback. Listening outside loopback requires a
separate `--password-file`; it does not use application sessions or operating
system passwords. The installed service enables this browser login. For a
loopback-only instance, use the SSH tunnel above. No logs are uploaded by the page. For offline review, open
`tools/log-viewer/index.html` directly and import `.log` files (20 MiB per
file). A static page alone cannot read a server-side Docker volume.

## Read a model conversation

On a `take_message` log row, **查看回访任务** in the **回访任务** column opens
the current tasks associated with that call, fetched through the existing
application callback API. The dialog includes the saved message, callback
telephone number, current status and handler. **刷新任务** reloads the state.
An empty result is not presented as a successful save, and multiple tasks for
the same call are listed separately. Setup for the independent viewer's
read-only API credential is in `tools/log-viewer/README.md`.

After deploying this code and updating the separate viewer's `index.html`,
open the existing log page, enter the call's `callId`, and choose **模型对话**.
Click an event to open **完整内容**. JSON string values are shown with their
real line breaks; the original record remains below. The viewer merges parts
that share a `contentId`, even when the active filter hides some parts. If the
current live cache or history page lacks parts, it shows an explicit
incomplete-content message. Narrow the historical query to the call and time
range to bring its parts onto the same page, or import the original log file.

| Event / wireType | What to inspect |
| --- | --- |
| `MODEL_MESSAGE_SENDING`, `session.update` (Realtime) or `session.create`/`session.update` (Doubao) | `content` contains complete standing instructions and, on initial configuration, tool definitions. Doubao also sends tool definitions on updates. |
| `MODEL_MESSAGE_SENDING`, `response.create` | Per-response override instructions, including opening/closing lines and recovery cues; a bare request reuses the provider's conversation state. |
| `MODEL_MESSAGE_SENDING`, `conversation.item.create` | Text cues, tool output and any steering merged into the output. |
| `MODEL_MESSAGE_SENDING`, `speech_text_buffer.commit` | The exact line the application asks Doubao to say. |
| `MODEL_MESSAGE_RESULT` | `contentId` joins to the attempted send; `SENT` means transport success, `FAILED` means the existing send failed. It does not prove provider acceptance. |
| `MODEL_MESSAGE_RECEIVED`, `response.function_call_arguments.done` | Complete model tool names, IDs and argument strings. |
| `MODEL_CALLER_TRANSCRIPT` / `MODEL_BOT_TRANSCRIPT` | Full final caller/model text. The model record has the local `turn` and `isMuted`; generated words are not proof of completed playback. |
| `MODEL_RESPONSE_TEXT` | Partial model text preserved after interruption, connection loss or a long stream chunk. `reason` explains the boundary. |
| `MODEL_ROUND_STARTED` / `MODEL_ROUND_FINISHED` | Available provider response ID, `providerTurn`, and `promptId` referring to the last attempted session configuration at round creation. Check its send result and provider acknowledgement. |

Content records use `contentId`, `contentPart` (one-based) and `contentParts`.
Each part contains at most 16 KiB of unescaped UTF-8 content, without cutting
a character or truncating the message. To reconstruct outside the viewer,
group by `contentId` and concatenate `content` in `contentPart` order before
parsing JSON. `contentFormat=JSON` is a provider message; `TEXT` is plain text.
Long streamed answers may have earlier `STREAM_CHUNK` partials as well as a
final transcript; these are overlapping observations, not extra model turns.

`generationMs` measures local receipt of the provider's response start to its
end, `firstAudioMs` measures start to its first audio chunk, and
`callerToFirstAudioMs`, when available, measures the caller speech-stop event
to that first chunk. Doubao uses audio start/end events; a delayed usage-only
`response.done` is not a second turn ending. These are application observations,
not a vendor's internal model-only inference time or caller playback latency.

Realtime sessions retain history at the provider. Initial instructions are
logged once and each update, temporary override, history deletion/truncation,
tool result and final transcript is logged when it crosses this application.
The application cannot see vendor-internal prompts, reasoning or a separate
gateway's internal ASR/LLM/TTS requests; those require that service's own logs.
No model request is replayed or conversation state changed to obtain a log.

Linux examples:

```sh
rg 'MODEL_' logs/ -g 'aicc-*.log'
rg --fixed-strings 'CALL-UUID-HERE' logs/ -g 'aicc-*.log'
rg --fixed-strings '送物机器人' logs/ -g 'aicc-*.log'
```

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
Select-String -Path ./logs/aicc-*.log -SimpleMatch '送物机器人'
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
| `送物机器人 callback received` | Every push to the Keenon hotel order callback, written before the body is judged: contentType, bodyBytes and the exact body. This route is the one exception to the no-request-body rule above, because Keenon's interface document defines no signature or nonce for its pushes: the body on the wire is the only account of what the vendor sent, and the log is what makes a rejected or ignored callback explainable afterwards. The body carries an order number and a status, never a credential. |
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
response/item IDs, sizes and switch details. Complete conversation content is
already visible at INFO. Audio frames and base64 audio are excluded; ordinary
text deltas are collected until a final transcript arrives. Interrupted text
without a final is preserved as partial content, with `isFinal=false`.
Long streams are flushed in bounded chunks. Return to INFO after a short
reproduction to limit volume.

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
  diagnostic material before sharing; logs now include complete prompts,
  customer speech, tool parameters and results. Connection credentials are not
  captured by these records.
- The Keenon callback record keeps the vendor's raw push body for the 7 days
  the callback rows themselves are kept. It holds an order number, a status and
  the logistics list, not guest data or a credential.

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
