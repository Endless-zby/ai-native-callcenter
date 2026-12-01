# Minimal logging development and acceptance checklist

Date: 2026-12-01. Status: implementation present; verification is recorded separately.
Current evidence and outstanding checks: [Implementation verification](logging-validation.md).
Technical design: [Minimal logging improvement plan](design/12-diagnostics-plan.md).
This is the original execution checklist for the reduced scope, not a proposal
for a diagnostics platform. Checkboxes are review sign-offs, not an automatic
claim that every task or external acceptance scenario has been verified.

## 1. Delivery objective and scope

Use the existing application log files and browser console to investigate a
request or a call: requested operation, switch outcome, observed state, model
response, audio anomaly and call termination. Follow server records by
`requestId` and `callId`, supplemented by existing channel, party and response
IDs. Browser failures include the server request ID when a response supplied it.

Implement only log calls, one access middleware, additive request-ID response
metadata, small browser diagnostics and focused verification. No business
service interface changes, database migrations, new dependencies, new log
upload/query routes, audio recording, periodic media sampler, tracing rollout,
centralized collection, diagnostic screen or bundle generator is included.
Do not observe every navigation, click or keystroke. Static-asset access logging
and an inventory of all external carrier/phone logs are outside this iteration.

Business behavior must remain unchanged: status codes and bodies, credential
checks, control decisions, command ordering, retries, timeouts, flow/tool
results, provider messages, event visibility, codecs, audio bytes and cadence.
The intentional observable additions are log records and request-ID headers.

The current logger writes synchronously. Added records consume CPU, disk and
storage, and a slow sink can delay execution. This work minimizes that exposure;
it does not promise zero overhead or isolate all disk failures. No new per-frame
logging, blocking queue, goroutine or timer is permitted to support diagnostics.

## 2. Development stages

One implementer can deliver these as four reviewable changes after a short
inventory. Verification is part of each change; final integration closes the
cross-layer checks. Dependency order is S0 -> S1 -> S2 -> S3 -> S4. Frontend
request correlation in S4 depends on S1 response metadata.

| Stage | Work | Expected artifact | Exit requirement |
| --- | --- | --- | --- |
| S0 | Inspect existing logs and establish comparison baseline | Short coverage table in the implementation description | Missing events and fields are identified; existing logs are reused |
| S1 | HTTP access logging and request-ID header | Middleware, contract metadata, generated changes if any, focused tests | Reads/errors/downloads/SSE retain their behavior |
| S2 | Call-control and observed-state links | Small additions at existing control and state boundaries | Answer and both hangup paths can be followed by call/request IDs |
| S3 | AI milestones and audio summaries | Enriched existing records; missing summaries only | Provider/turn/tool/playback evidence is available without frame logging |
| S4 | Browser failures, integration and handoff | Local console diagnostics, validation results, short search runbook | Acceptance checklist and limitations are reviewed |

Planning allowance: approximately 5-8 engineer-days, including review and
verification, assuming the Go/npm toolchain and database/switch test environment
are ready. This is an effort estimate, not a delivery date. Environment repair,
external phone changes and unrelated failures are separate work. Do not add
scope to fill an unavailable measurement; document the gap.

## 3. Task checklist

### S0: Inventory and baseline

- [x] T01 Inspect HTTP, call-control, state, provider, audio and frontend logs;
  classify each desired record as present, missing fields or missing event.
- [x] T02 Fix the small field/level list: requestId, typed callId, known related
  IDs, operation/event, outcome/reason, durationMs; no new universal IDs.
- [x] T03 Record baseline tests and relevant benchmark results before code
  changes; list environment-dependent skips and toolchain prerequisites.
- [x] T04 Select fixtures for successful answer, agent hangup, whole-call hangup,
  ESL timeout, provider failure and media overflow. Reuse existing fixtures.

Deliverable: a compact coverage table, baseline command results and the selected
scenarios in the implementation description. Do not introduce a registry system.

### S1: HTTP access logging

Primary files: `internal/httpapi/server.go`, a new
`internal/httpapi/accesslog.go`, `docs/openapi.json`, related existing tests.

- [x] T05 Describe additive X-Request-ID response metadata in the contract, then
  run the standard generator before implementation; never edit generated files.
- [x] T06 Reuse chi RequestID. Add one middleware after it and outside recovery;
  preserve existing authentication, generated-wrapper and timeout behavior.
- [x] T07 Emit one completion record for ordinary API requests: requestId,
  method, route template, status and durationMs. Cover GET, successful mutations,
  auth failures, parameter errors, 404/405 and internal failures.
- [x] T08 Use a bounded unmatched-route marker for unknown endpoints. Do not log
  arbitrary queries, bodies, secrets or reread raw call parameters.
- [x] T09 Preserve first/implicit status and ResponseWriter streaming/unwrap
  capabilities; reuse chi wrappers where sufficient. Preserve download bytes.
- [x] T10 Emit SSE connection open/close separately, with available reason and
  request ID. Do not add ordinary request timeouts or duplicate completion logs
  for the same live stream; log rejected handshakes as ordinary failed requests.
- [x] T11 Return the ID before headers are committed. Verify early rejections
  and recovery paths; distinguish committed/partial responses from a fresh 500.
- [x] T12 Add focused middleware/header tests and run S1 checks before S2.

Acceptance evidence: a successful request, auth refusal, miss, recovered error,
stream and download show expected logs without changing their responses.
Do not parse a response body solely to collect its error code.

### S2: Control requests and observed call state

Primary files: `internal/httpapi/call_handlers.go`,
`internal/telephony/coordinator.go`, `adapter.go`, the existing party-state
application point and relevant background-job handlers.

- [x] T13 Log requested operation and returned result at the existing shared
  call-operation boundary using its already parsed UUID and request context.
- [x] T14 Cover separate whole-call EndCall and transfer/monitor paths as
  applicable; do not assume every operation passes through callOp.
- [x] T15 At the point already resolving a call to a channel, include both IDs.
  Do not change adapter signatures or add snapshot/RPC calls for logging.
- [x] T16 Enrich selected command/result records with operation, channel/job ID,
  elapsed time and sanitized result. Keep raw commands and replies out of INFO.
- [x] T17 Preserve UNCONFIRMED on ESL timeout, including the existing HTTP 202;
  correlate available late background-job results without new retries/waits.
- [x] T18 Enrich actual party transition records with call/party/channel IDs,
  before/after state and available cause. Keep duplicate/illegal behavior intact.
- [ ] T19 Retain SSE scope and sequence. Use DEBUG for selected call-event
  write/receipt evidence; do not log all payloads or every subscriber at INFO.
- [x] T20 Reuse control/state regression tests; add only meaningful correlation
  and unconfirmed-outcome checks that existing tests cannot establish.

Acceptance evidence: the operator can link request -> call -> selected channel
-> command result -> observed state. Asynchronous order may interleave. Neither
HTTP 202 nor command acknowledgement is labeled proof of answer/hangup.

### S3: AI sessions, turns, tools and audio

Primary files: `internal/aicall/orchestrator.go`, `session.go`, `actions.go`,
`metrics.go`, `internal/provider/realtime.go`, `internal/provider/doubao`,
`internal/flow/runtime.go`, `httptool.go`, `internal/voice/rtp.go`, `rtcp.go`.

- [x] T21 Reuse call-bound loggers; fill missing provider/model/session IDs in
  session readiness, failure and closure records without global renaming.
- [x] T22 Fill missing response start/end boundaries with existing response/turn
  IDs and audio-presence/result fields. Prefer the existing normalized event
  boundary over duplicate records in both provider and aicall layers.
- [x] T23 Enrich existing tool result, refusal and HTTP status/duration records
  with known call/turn/tool identity. Do not serialize arguments or results.
- [x] T24 Enrich existing playback, interruption, cancellation, terminal-arming
  and ending records where needed; preserve all current decisions and timing.
- [x] T25 Reuse first-media, first-audio and turn-latency records. Keep measured
  enqueue/send boundaries distinct from sound heard at a device.
- [x] T26 Reuse uplink, echo and RTP counters at teardown. Add one missing
  downlink summary only if safe existing counters suffice; mark unavailable
  values as unavailable rather than zero or successful delivery.
- [x] T27 Inspect recurring audio warning sites touched by this work. Avoid
  adding per-packet/delta logs or formatting under media locks. Additional
  unavailable counters are deferred, not a reason for a new sampler.
- [ ] T28 Add missing call/job IDs to already touched CDR/recording/worker
  failure records only. Do not expand this into database/worker tracing.
- [x] T29 Run affected session/provider/flow/voice tests and media benchmarks;
  retain PCMU/PCMA coverage and zero allocations on the protected frame paths.

Acceptance evidence: an AI call's available logs identify model failure,
unanswered turn, audio drop and ending/playback reason without changing the
provider protocol, guard verdicts or audio path. A crashed process may have no
teardown summary; this limitation remains explicit.

### S4: Browser diagnostics, integration and handoff

Primary files: `web/src/lib/api.ts`, `events.ts`, `use-event-stream.ts` and
existing route/transcript error boundaries; the existing technical document.

- [x] T30 Read X-Request-ID from responses and include it in sanitized browser
  failure records; optional helper stays small and does not introduce a package.
- [x] T31 Preserve ApiError, NetworkError, AbortError, 204 handling, parsing,
  return types and query/mutation retry policy. Distinguish cancellation from
  failure; a lost response is not proof the server never received the request.
- [x] T32 Enrich existing parse/render/listener errors with safe route or
  event/sequence/call metadata when available. No raw error payload dumping.
- [x] T33 Log connection/reset and selected call events at DEBUG. Browser
  listener completion is not labeled proof of rendered UI or audible playback.
- [x] T34 Respect no-console lint with a narrowly scoped diagnostic helper or
  existing allowed error path, not a global rule change. Keep normal successful
  browser requests quiet unless DEBUG is intentionally enabled.
- [x] T35 Run relevant frontend tests/type checks/lint/build and add targeted
  tests for request-ID logging and preservation of existing error behavior.
- [ ] T36 Run cross-layer scenarios and final gates. Record evidence against
  the acceptance checklist below, including incomplete external checks.
- [x] T37 Update the technical plan/runbook with actual event names, fields,
  file/console search examples and known gaps. Separate implemented from deferred.
- [x] T38 Prepare a reviewable change summary and rollback instructions; leave
  unrelated local edits untouched. Do not commit, deploy or restart implicitly.

## 4. Acceptance checklist

Mark an item passed only with an identified test result or captured scenario.
Use PASS / FAIL / NOT RUN / NOT APPLICABLE in the implementation report; do not
count a skipped database/live test as a pass. Until then all items are pending.

### Functional and correlation

- [x] A01 Each ordinary API request has one completion record with the response
  status actually committed, safe route, requestId and nonnegative durationMs.
- [x] A02 Successful GET/mutation, implicit 200, 204, validation rejection,
  unauthenticated/forbidden request, 404/405 and recovered error are covered.
- [x] A03 Request-ID header equals the logged ID and is available on API
  responses; supplied correlation headers never affect identity or permission.
- [x] A04 SSE still opens promptly, flushes and resumes/resets as before; its
  lifetime is not shortened by logging. Download body/hash is unchanged.
- [x] A05 Successful answer, own-leg hangup and whole-call hangup are correlated
  across request, call, command and actual state. No role/agent-path regression.
- [x] A06 ESL failure, timeout and available late result are distinguished.
  Timeout still follows existing 202 semantics; no second command is introduced.
- [x] A07 Legal transitions stay legal, duplicates stay silent/no-op and illegal
  transitions retain existing handling. No event is published just for logging.
- [x] A08 Agent streams retain their party visibility. Event-write evidence
  does not claim browser receipt, and filtered sequence gaps are not loss alarms.
- [x] A09 AI readiness, response start/end, tool result/refusal, playback/ending
  and failure records carry available call/response identities without duplicates.
- [x] A10 First media/audio and final available audio counters are usable in a
  call search. Generation end, drain and socket send are clearly distinguished.
- [x] A11 Browser HTTP/parse/network failures and existing listener errors retain
  their behavior; request IDs are shown when available. Aborts remain distinct.

### Business behavior and performance

- [x] A12 Existing response bodies/statuses remain unchanged except additive
  header metadata. Existing auth, audit writes and generated routing still pass.
- [ ] A13 Selected before/after fixtures produce the same switch commands/order,
  state transitions, provider messages, tool decisions and termination causes.
- [x] A14 No new retries, waits, timers, service interfaces, DB schema or log-only
  network requests exist; no new media goroutines or per-frame log serialization.
- [x] A15 PCMU/PCMA output behavior remains covered. Protected media benchmarks
  report zero allocs/op; save comparable before/after results and commands.
- [ ] A16 No repeatable benchmark degradation remains unexplained. Investigate
  noisy measurements on the same environment; do not claim universal capacity
  or latency from local results. Flag unresolved overhead as a release blocker.
- [ ] A17 INFO volume follows requests, state changes, turns and call summaries,
  not frame/delta rate. A fixed fixture shows no new per-frame stream or repeated
  error flood. Document measured line counts and elapsed fixture duration.

### Data handling and maintainability

- [x] A18 New records omit secret sentinel values, credentials, raw queries,
  userData, complete bodies/prompts/transcripts, DTMF digits and audio/base64.
- [x] A19 New externally sourced fields/errors have explicit bounds and safe
  encoding. Domain callId passes the existing gate and never carries another ID.
- [x] A20 Cookie and API-key requests use the same logging path; no scope or
  credential access exception is introduced for diagnostics.
- [x] A21 No application log database, upload/query endpoint, diagnostic UI,
  collector dependency or audio dump is introduced. Production defaults remain
  unchanged apart from the intentionally added records/header.
- [x] A22 The review can explain each changed executable line as observation or
  required verification. Existing logger disk/retention limits and volatile
  browser evidence are documented without claiming isolation or durability.

## 5. Validation commands and prerequisites

Run checks in a repository-supported shell/toolchain; Make targets use shell
scripts. On Windows, use a configured compatible environment for these commands
and Go race support rather than treating an unavailable tool as a test pass.
Do not alter the running development service to obtain baseline evidence.

Focused checks, adjusted to packages actually modified:

```sh
go test -race ./internal/httpapi/ ./internal/telephony/
go test -race ./internal/aicall/ ./internal/provider/... ./internal/flow/ ./internal/voice/
go test -race ./internal/callidgate/
go test -run XXX -bench . -benchmem ./internal/media/ ./internal/aicall/ ./internal/echoprobe/
```

Run relevant web tests in `web/` with `npm run test`, `npm run typecheck` and
`npm run lint`; run `npm run build` for the integrated artifact. Browser layout
tests are conditional on touching render/layout behavior; this logging-only
work should not change layout. Run the existing relevant browser tests when
their behavior is touched.

Final integrated checks: `go build ./...`, `make test`, `make lint`, and
`make api-lint`/`make api-generate`/`make api-breaking BASE=main` for the additive
response contract. `make api-check` verifies committed generated output; in a
working tree with pending generated changes, first verify deterministic
regeneration and expected diff, then require the clean committed-state gate
before merge. Do not create a commit merely to run this gate without permission.

Database-dependent tests require containerized PostgreSQL via `make dev-up` and
the documented `AICC_TEST_DATABASE_URL`; include that environment in the real
verification run. This scope adds no migrations or SQL-generation work.

If new/changed tests use goroutines, fakes, sockets or timers, run
`make test-stress PKG=...` on touched packages and the temporary injected-sleep
handoff check from `CONTRIBUTING.md`. Record packages, commands and handoffs;
remove temporary sleeps. Do not substitute repeated un-raced tests.

Use existing fake providers for mandatory regression. A real switch smoke test
validates real answer/hangup and SSE delivery when the environment is available.
If unavailable, mark real integration NOT RUN and retain it as an outstanding
acceptance item. Paid provider tests, traffic generation against production and
changes to the separate web-sip-phone repository are outside this plan.

## 6. Handoff, risk and rollback checklist

- [x] H01 Provide change list, passed/failed/skipped checks, benchmark comparison,
  representative redacted request/call logs and exact remaining gaps.
- [ ] H02 Demonstrate file search with `rg --fixed-strings '<call UUID>' logs/`
  and the equivalent request-ID search. Inspect the key as well as its value;
  a matching ID can appear in a different relationship field.
- [ ] H03 Demonstrate browser failure filtering by requestId and selected SSE
  event evidence. Enable Preserve log manually when reproducing; do not claim
  console history survives browser closure or is automatically uploaded.
- [x] H04 Treat SSE/writer regressions, changed commands/audio or unexplained
  overhead as blockers; fix/remove the responsible log site before delivery.
- [x] H05 Document that raising the logger threshold reduces new INFO output
  but also hides existing useful INFO records. It is a temporary mitigation,
  not the feature rollback or a cure for a blocked sink.
- [x] H06 Keep each implementation change small enough to reverse as a reviewed
  diff. Undo its instrumentation/header/frontend changes together and rebuild
  normally. No database rollback is needed; preserve unrelated edits and do not
  issue a blind hard reset or revert against a shared dirty worktree.
- [x] H07 Keep deployment/restart as a separate action. On any later rollout,
  normal restart procedures must account for active calls; do not promise that
  replacing the binary is interruption-free.

Completion means all required applicable checks have evidence, remaining
external limitations are explicit, and the user can locate a request/call with
the existing tools. A passing unit suite alone does not prove real switch or
end-device behavior, and unavailable acceptance items remain outstanding.
