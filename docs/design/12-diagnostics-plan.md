# Minimal logging improvement plan and technical design

Date: 2026-12-01. Status: design implemented; see [verification](../logging-validation.md)
and the operational [log guide](../logging.md) for delivered behavior and limits.
Execution tasks and acceptance gates: [Development checklist](../logging-development-plan.md).
This replaces the earlier diagnostics platform proposal. The scope is to fill
specific logging gaps using the existing facilities and make individual
requests and calls easier to investigate.

## 1. Scope and constraints

Keep slog, the existing text/dev and JSON/prod formats, current log files,
OTel setup, metrics, audit trail and domain identities. Add small observation
calls and one HTTP access-log middleware. Prefer enriching an existing record
over adding a second record describing the same event.

Do not change call decisions, state transitions, provider messages, tool
results, command order, timers, retries, authorization, SSE visibility, audio
bytes, codecs, queue policies or the 20 ms uplink clock. No business service
interface changes are required solely to transport log fields.

This iteration excludes a logging platform, new logging database tables,
browser log upload, a diagnostic screen, a query API, automatic diagnostic
bundles, audio capture and a new asynchronous logging framework. Log rotation
and collection infrastructure are separate operational work if needed.

Browser evidence remains in the developer console. A request failure and its
server outcome can be related when a response provides its request ID; a
request with no received response may have reached the server and must not be
labeled definitely unsent. This version does not promise a single combined
browser/server timeline or observation of every click.

## 2. Existing implementation to reuse

| Area | Existing entry points | Minimal change |
| --- | --- | --- |
| HTTP | `internal/httpapi/server.go`, chi RequestID, otelhttp, recovery | Add one access event per completed API request, plus SSE connection lifecycle |
| Call operations | `internal/httpapi/call_handlers.go`: `callOp`, `callResult`, separate whole-call hangup path | Log intent/result using the already parsed call UUID and request context |
| Switch control | `internal/telephony/adapter.go`, coordinator and background-job handling | Enrich selected command/outcome and observed-state records with available identities |
| AI | `internal/aicall/session.go`, `orchestrator.go`, `actions.go`, `metrics.go` | Reuse lifecycle, latency, playback, guard and teardown records |
| Providers/tools | `internal/provider/realtime.go`, `internal/provider/doubao`, `internal/flow/runtime.go`, `httptool.go` | Fill session/response/tool boundary gaps; keep protocol details in their boundary |
| Media | `internal/voice/rtp.go`, `rtcp.go`, existing uplink and echo summaries | Reuse counters and first-media/first-audio events; add a final downlink summary only where missing |
| Browser | `web/src/lib/api.ts`, `events.ts`, `use-event-stream.ts`, existing error boundaries | Correlate request failures and enrich existing console errors |
| Persistence | Existing CDR, recording and worker error records | Add missing call/job IDs to touched records; no broad worker or database tracing project |

Before implementation, enumerate the records already present at these points.
The output is a short checklist of missing fields/events in the implementation
PR, not a new schema registry or instrumentation framework.

## 3. Fields and levels

Only two correlation keys are mandatory where applicable:

- `requestId`: reuse chi's existing request ID, read from request context.
- `callId`: the domain UUID, never the SIP Call-ID or a switch channel ID.

Preserve existing `partyId`, `agentId`, `channelId`, `sipCallId`, `jobId`,
`providerSessionId`, `responseId`, `toolCallId` and local turn fields when
available. Add missing fields at the boundary that already knows them; do not
introduce another global ID or alter service signatures to fill every record.
Keep provider request IDs distinguishable from HTTP request IDs.

Use a small `event` field for new records, with SCREAMING_SNAKE values such as
`HTTP_REQUEST_COMPLETED`, `CALL_OPERATION_REQUESTED`,
`CALL_OPERATION_RESULT`, `PARTY_STATE_CHANGED`,
`MODEL_RESPONSE_STARTED`, `MODEL_RESPONSE_FINISHED` and `AUDIO_SUMMARY`.
Keep existing human-readable messages and stable fields where possible.
Use lowerCamelCase fields and explicit units such as `durationMs` and
`framesDropped`. Do not rename old fields across the repository as part of this work.

| Level | Policy |
| --- | --- |
| INFO | One API access result; low-frequency call/session/response/tool milestones; final audio statistics |
| WARN | Unconfirmed commands, media anomalies and recoverable upstream failures |
| ERROR | Operation/session/persistence failures that prevent the intended work |
| DEBUG | Optional command and protocol details, browser successful request metadata; normally disabled |

An expected refusal is not automatically an ERROR. Do not repeat the same
stack/error at every layer: access logs carry status/timing, while the owning
boundary records the detailed reason. Repeated media symptoms should use
existing counters/guards and a summary rather than a new warning per frame.

No request/response body, Cookie, Authorization, API key, SIP a1Hash, raw
dial-string credentials, transcript, complete prompt, tool argument/result
body, audio or base64 is added to logs. Do not log DTMF digits or raw query
values. Keep route templates and sanitized command/event metadata. Restrict
error fields to bounded, credential-free descriptions.

## 4. HTTP and browser design

Add `internal/httpapi/accesslog.go` and mount its middleware after RequestID
and outside recovery, so a recovered failure can be reported. Preserve the
current timeout and handler ordering otherwise. Measure from entry with
`time.Now`/`time.Since`; log on exit with `slog.InfoContext`.

The ordinary access record contains `requestId`, method, matched route template,
status and `durationMs`; include existing trace fields through the current
slog handler. Do not buffer or reread bodies, and do not parse raw call path
parameters again. A typed call-operation record supplies the request-to-call
link. Cover reads, mutations, public login, authorization failures, unknown API
routes and wrong methods. Record a fixed unmatched-route marker for misses
instead of arbitrary unbounded URL content. Start with API traffic; static
assets need no INFO record per image/font.

Use the existing chi response-writer wrapper if its behavior fits. Preserve
implicit status, streaming flush, unwrapping and supported optional writer
interfaces. Check the wrapper against the current audit wrapper and downloads.
An SSE connection gets an open and close record with a close reason where
known; do not keep its only useful record until disconnect, wrap it in the
ordinary 30-second timeout or log every transcript delta.

Return the existing request ID in an additive `X-Request-ID` response header
for the browser to report. Describe this response metadata in
`docs/openapi.json` first, run the standard generation entry point and commit
only generated output that actually changes. Do not change bodies, statuses
or add routes. Existing chi request-ID handling remains correlation only and
must never become an authorization decision.

In `api.ts`, read the response request ID and include it in a structured,
sanitized console record on HTTP, network or successful-response parse failure.
Successful requests are DEBUG-only. Retain existing AbortError, ApiError,
NetworkError and 204 behavior; do not alter retry behavior or return types.
Do not attach request IDs to the generated wire DTOs. Keep frontend logging
in one small helper if needed, handle the existing no-console lint rule with
a narrowly scoped diagnostic allowance, and do not disable lint globally.

Enrich existing render/listener error records with event type, sequence and
call ID where already available. Log SSE disconnect/reset and selected
call-state events at DEBUG. Do not claim that listener invocation proves a
screen finished rendering, add React state/effects only to measure rendering,
or observe every DOM click. Browser logs are local and not durable.

## 5. Call control and switch design

At the existing call-operation boundary, record the requested operation,
`requestId`, typed `callId` and already-known agent identity before the
existing service call. Record its returned result without invoking it twice.
Cover both the shared agent-operation path and whole-call `EndCall` path;
transfer/monitor use their existing separate paths.

At the coordinator point that already resolves a call to a channel, include
both IDs in an operation record where needed. The adapter keeps its current
interface. For selected control commands, log operation name, channel/job ID,
elapsed time and sanitized outcome, not an entire raw command.

Preserve the existing important behavior in `callResult`: an ESL timeout can
still return HTTP 202 because the command may execute. Its log outcome must
say UNCONFIRMED, not completed or rejected. Background-job acknowledgement is
also distinct from eventual job result and observed channel/party state.

Record successful party state changes where the existing actor applies them,
with call/party/channel identity, before/after states and hangup cause when
available. Reuse illegal/duplicate-transition logs. Do not emit a new state
event, broaden event scope or make an extra snapshot/RPC to populate logs.

For SSE, reuse the event sequence to inspect selected party events and failures
at the existing write/dispatch points. Do not emit one INFO line per subscriber
per event. Sequence gaps are expected in filtered streams; they do not prove
delivery loss. A socket write is not evidence that a browser received an event.

Expected evidence for a hangup, in potentially interleaved arrival order:

```text
CALL_OPERATION_REQUESTED requestId=R callId=C operation=HANGUP
switch control result   callId=C channelId=L outcome=...
CALL_OPERATION_RESULT   requestId=R callId=C outcome=...
HTTP_REQUEST_COMPLETED  requestId=R status=202 durationMs=...
PARTY_STATE_CHANGED     callId=C partyId=P state=RELEASED cause=...
```

Browser DEBUG events can supplement this with receipt/application-handler
evidence. If no response reached the browser, its request ID may be unavailable.

## 6. AI and audio design

Reuse the logger already bound to each call and the provider's existing response
identity. Keep these low-frequency boundaries visible:

- Session opened/ready/closed or failed, including provider/model and available
  vendor session/request identity.
- Model response started/finished, audio presence and response/turn identity;
  link tool start/result and elapsed time where that link already exists.
- First model audio, existing per-turn latency, playback drain, interruption,
  cancellation and ending decisions. Enrich existing guard/phase records rather
  than duplicating them or changing the decision.
- Existing HTTP tool status/duration and refusal reason. Full tool payloads
  remain excluded.

Keep Realtime wire-event summaries at DEBUG; do not promote audio/text deltas
to INFO or add unbounded send-event logging. Doubao retains its own boundary
logging. Normalized per-response records can be emitted at the existing
aicall event boundary to avoid building another provider abstraction.

For audio, retain first real media/first bot audio, existing anomaly events,
uplink teardown totals, RTP/RTCP health and echo summaries. If absent, add one
downlink/final RTP summary at existing teardown using already safe counters:
frames sent, idle/fill, late ticks, dropped/flushed frames where counted, and
the observation boundary. Do not add periodic samplers, audio files, per-frame
JSON, extra timers or goroutines. If a desired counter is unavailable, defer
it unless it can be added with a clearly measured minimal cost.

Keep generated-turn completion distinct from playback/drain and from RTP send.
Use local queue/frame accounting to explain what the application observed;
never label it proven human hearing. Do not change current metric definitions
or count a synthesized dead-air prompt as the provider answering the caller.

## 7. Delivery plan

| Step | Proposed change | Acceptance |
| --- | --- | --- |
| 1 | Inventory existing records; add API access logging and request-ID response metadata | One completion record for an ordinary API request, including failures; SSE/downloads still work |
| 2 | Add the minimal request-to-call and call-to-channel links; fill control/state gaps | Answer/hangup can be followed from request through command outcome to actual state |
| 3 | Enrich AI response/tool milestones and reuse final audio statistics | A call explains provider failure, missing audio and ending/playback decisions without per-frame logs |
| 4 | Enrich browser failure/SSE diagnostics; document file searches and validate all changes | Operator can combine local console evidence with server logs; existing behavior remains covered |

These are small reviewable changes within one logging improvement task. Each
step includes its focused verification. No separate platform project is needed.
Use existing ripgrep/PowerShell file searches by `callId` or `requestId`;
a saved diagnostic bundle generator is outside this version.

## 8. Verification and limits

Meaningful new tests target logging behavior that could otherwise break a
request: implicit HTTP statuses, 202-unconfirmed control results, recovery,
404/405/401/403, streaming flush, response headers, secret omission and identity
mapping. Reuse existing call/provider/media tests for business regression.
Do not add a test that merely checks every new message string.

Run affected Go tests with `-race`, relevant frontend tests and lint, and the
contract gates if the request-ID metadata changes the contract. Tests changed
or added with goroutines/fakes/sockets/timers also require the package stress
runs and injected-sleep check in `CONTRIBUTING.md`. Keep database-test skips
explicit. No paid live-provider calls are needed for this logging iteration.

Compare touched media benchmarks and allocations; verify both PCMU and PCMA
remain covered. The acceptance requirement is unchanged commands, responses,
state transitions and audio behavior, plus bounded additional log volume.
Use existing fixtures to exercise an ESL timeout, a provider error and an
audio overflow where feasible; no new fault-testing framework is proposed.

The current logger writes synchronously. Keeping it is a deliberate scope
choice: this plan does not claim zero overhead or disk-failure isolation.
Avoid extra logs on hot paths and under newly held locks, measure any affected
paths, and treat a logging backend redesign as separate work only if evidence
shows it is required. Existing file rotation/retention and application-crash
limitations remain. Local browser evidence can disappear when a tab closes.
