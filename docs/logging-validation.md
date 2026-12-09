# Logging change: implementation and verification

Date: 2026-12-01. The initial checks below preceded integration onto `custom`.
No deployment or service restart was performed. The final integration checks
are recorded separately below.
The original planning checklists are not a claim that every external acceptance
scenario has run. This note records implementation and verification separately.

## Implemented scope

- API completion records, safe route templates, status, elapsed time, bytes,
  cancellation and aborted-handler distinction; bounded request IDs returned
  through X-Request-ID. The additive metadata is documented in OpenAPI.
- Call-operation intent/results with requestId/callId links and unchanged 202
  UNCONFIRMED behavior; selected sanitized switch-control results and actual
  party state transitions. Existing adapter/service interfaces are unchanged.
- SSE connection/replay/reset/closure metadata, local browser receipt and
  listener-failure records. Existing event permissions and recovery stay intact.
- Model response/interruption/playback boundaries, tool identity/outcome/timing
  and final RTP health from existing counters. No per-frame logs or new media
  timers, workers, queues, codec changes or raw captures were added.
- Browser request failures include available server request IDs and bounded
  metadata. Existing error classes, abort behavior and page/transcript console
  errors are preserved. Diagnostic console failures cannot fail an API request.
- Existing build, API and browser-layout workflows also run on pushes to
  `custom`. The Go workflow includes the repository stress target for the new
  diagnostic tests. Image publishing workflows were not expanded.

See [Reading logs](logging.md) for exact events, commands and interpretation.

## Verification evidence

### Completed checks

- The new HTTP/control/state/response diagnostic tests pass with `-race` and
  with `-count=20 -cpu 1,2,8` across httpapi, telephony and aicall. They cover
  correlation, statuses, unconfirmed outcomes, recovery/abort, privacy, writer
  flush/unwrap, response content and both PCMU/PCMA local turn behavior.
- Existing HTTP regression tests pass on Windows. In a temporary WSL Linux
  copy, HTTP, telephony, aicall, provider Realtime, flow, voice and the provider
  transport/pacing/rate packages pass their package race runs. Windows checkout
  CRLF was removed from text/JSONL fixtures only in that temporary copy, matching
  Linux checkout semantics; the repository fixtures were not changed.
- All 28 existing media/aicall/echoprobe benchmarks report 0 allocs/op before
  and after the change. These local runs do not establish production capacity
  or a statistically controlled end-to-end overhead budget.
- `go build ./...` passes. Vet of the touched Go packages passes.
- Browser request/diagnostics tests pass (12 tests), including redaction,
  cancellation, parse errors, console failure, SSE delivery and 204 behavior. The 28 existing
  flow-detail tests pass when run separately.
- The final full frontend run passes all 41 files and 801 tests with
  `npm run test -- --maxWorkers=2 --testTimeout=15000`. Only this invocation's
  deadline was increased; repository timeout settings and assertions are unchanged.
- TypeScript checks and frontend lint pass with existing warnings in unrelated
  console/table-test code. The integrated Vite artifact builds when the
  unrelated parent-directory PostCSS configuration is excluded for that run.
  No repository build configuration was changed for this local workaround.
- Contract lint passes with the repository's 13 pinned ignores. Running
  `scripts/api-generate.sh` twice leaves no generated-content diff. Only the
  common contract description changes; no wire DTO or operation shape changes.
- API breaking-change comparison against local `main` passes with no breaking
  changes. The repository call-identity gate also passes with `-race`.

### Limits and checks needing CI or integration

- Windows full-package runs are not a clean Linux CI substitute: SIP destination
  address support is unavailable and the existing ESL socket test has a Windows
  syscall signature mismatch. Full `go vet ./...` therefore fails there even
  though the touched packages vet successfully.
- Initial full browser runs under concurrent build/test load hit existing
  five-second UI test deadlines. An untouched baseline copy passes the 107
  root/flow-detail tests. After preserving the existing page exception object,
  all root tests and the separate 28-test flow-detail run pass. A subsequent
  full run reports 40 of 41 files passed, with 10 timeouts in flow-detail and
  791 of 801 tests passed. This is not reported as a clean default full-suite
  result; the final command-only 15-second-deadline run passes all 801 tests
  as recorded above. CI still uses the repository's original timeout settings.
- One WSL full-package run hit the existing doubao cancellation test deadline
  (`TestStartFailsWhenTheContextIsCancelledAndLeavesNothingBehind`); its separate
  full-package race rerun passed. Retain the first failure as timing evidence
  and inspect the final CI run.
- The Windows stress script cannot reproduce Linux CPU confinement. A subsequent
  WSL run of the repository stress script passed on CPUs 0-3, with four busy
  loops and the full-suite load running: `-race -count=20 -cpu 1,2,8` for the new
  diagnostic tests in httpapi, telephony and aicall. The same stress target is
  configured in Linux CI. New diagnostic fixtures execute synchronously; none introduces a
  new cross-goroutine handoff to subject to injected-sleep checks.
- No local database, FreeSWITCH, physical phone or paid provider integration
  was exercised. Database-dependent tests and real answer/hangup behavior need
  the configured CI database and a separate integration environment respectively.
  No test here proves sound was heard on a customer's device.

The workflow gates on `custom` have been configured, not remotely executed by
this session. Inspect their GitHub results after pushing; do not treat their
presence as evidence they passed. Keep unresolved applicable acceptance items
open rather than marking environment skips as successes.

## Integration onto custom

The logging changes were applied on top of `origin/custom` at `26dacda`,
preserving all 17 existing custom commits since local `main`. The overlapping
orchestrator and Realtime files merged without conflicts; the resulting diff
retains the custom behavior and adds only the reviewed instrumentation.

- `go build ./...` passes on the combined source.
- The full frontend run passes all 42 files and 805 tests with
  `npm run test -- --maxWorkers=2 --testTimeout=15000`.
- Frontend type checking and lint pass, with the same unrelated warnings.
- The combined frontend artifact builds with the same invocation-only PostCSS
  workaround described above; repository build configuration remains unchanged.
- Native Windows Go package runs again encounter CRLF-sensitive switch and
  provider golden fixtures. The temporary Linux copy normalizes text line
  endings without changing repository fixtures for the Linux race recheck.
- The combined-source Linux race run passes all four packages:
  `go test -race ./internal/httpapi ./internal/telephony ./internal/aicall ./internal/provider`.
- Local IDE files are preserved separately from the logging commit.

## Checklist interpretation

The checked implementation items are supported by local code review and focused
or package tests, not real telephone acceptance. T19 is partial: browser event
receipt/failure and server stream lifecycle are logged; per-event server-write
logs are deliberately deferred to avoid duplicate subscriber-volume logging.
T28 has no necessary persistence-file edits in this patch; existing error
records remain. T36 is partial: local final gates are recorded, while real
cross-layer scenarios remain outstanding. File-search and browser instructions
are delivered; a demonstration against a real call remains outstanding.
A13, A16 and A17 remain open for real integration comparison, controlled overhead
measurement and representative traffic-volume evidence. The absence of a local
switch/database is not a reason to mark these completed.
