# Call-chain read model

Date: 2026-12-24. Status: implemented for the first operational slice.

This is the read model behind **Admin / System / Call chain**. It does not replace
the CDR ledger or the log viewer. It joins their best facts into one row per call
so an operator can see whether something went wrong, where, and whether the
caller was affected before opening the raw log.

## 1. Data source and constraints

- The importer is a separate background service (`internal/callchain`). It is
  started by `cmd/aicc` and never runs inside the SIP, RTP, model or queue path.
- It reads the application JSON logs from `AICC_LOG_DIR`, finished CDRs from
  `cdrs`, and queue movements from `queue_events`. The call id is the join key;
  phone numbers, SIP Call-ID and channel ids are never used as a join key.
- It writes only its own `call_chain_*` tables. It never updates a CDR, queue
  event, recording, transcript or callback.
- First pass scans `AICC_CALL_CHAIN_LOOKBACK` (default 168 hours); later passes
  continue from persisted cursors. The importer is on by default and can be
  disabled with `AICC_CALL_CHAIN_ENABLED=false` without deleting its history.
- `call_chain_events` keeps high-signal facts only: SIP/FS state and cause,
  caller media, opening audio, model responses, tool calls, queue movements,
  transfer, hangup, post-call workers and call-scoped warnings/errors. Routine
  DEBUG and full provider payloads are not copied.

The v1 importer reads the switch facts the application already logs
(`party state changed` with `ReleaseCause`, the final SIP status and ended-by,
queue journey and CDR causes) and does not ingest raw SIP messages or RTP
packets. The call-chain detail's optional link-port table reads the independent
call-trace viewer at `AICC_CALL_TRACE_URL`; it shows retained SIP observations
and the FreeSWITCH `AUDIO RTP` log's endpoints, direction and codec for every
leg. Rows carry the leg (`CALLER`, `AI`, `OTHER`) and protocol (`SIP`, `RTP`),
show the actual sender and receiver of each message or RTP direction, and keep
a leg's SIP handshake (through ACK when captured) before its RTP rows: the
capture and switch clocks differ by milliseconds and FreeSWITCH opens RTP while
handling the INVITE, so an RTP row that precedes its leg's handshake takes the
handshake's time. The viewer links other legs (agent, queue, outbound) to the
call by the call's numbers and the switch address inside the call window,
because the switch log writes `(null)` instead of the Call-ID of an INVITE it
sends itself; it bounds the window at the caller channel's release (not at
post-call application logs) and only discovers legs the switch originates, so a
later inbound call from the same number is not merged. Inside the call window
the viewer also includes the gateway's periodic SIP OPTIONS heartbeat and the
periodic MWI NOTIFY sent to the caller endpoint, both marked as `OTHER` with a
note saying they are global non-call signaling. RTP packet counts, duration and
SSRC are not captured. That panel is a live read, not a new importer table;
without a configured viewer the detail still renders and the panel carries a
warning.

## 2. Tables

`call_chain_events` is keyed by a stable `event_key` (source file and line, or a
queue-event identity). A key is updated in place when the same log line is
re-parsed under a newer rule set. Attributes and raw references are JSONB.

`call_chain_summary` is the one-row-per-call projection. It holds the ledger
facts, computed metrics, data quality, hangup party, outcome, verdict, primary
issue and compact anomaly-code arrays. It is rebuilt idempotently whenever a
call's events or CDR change.

`call_chain_anomalies` is replaced as a set for one call on every rebuild. Each
row names its code, category, stage, source, severity, user impact, evidence and
rule version.

`call_chain_ingest_state` holds log-file byte/line cursors, the CDR ended-at
cursor and the importer rule version. A rule-version change resets the CDR
cursor to the lookback and the log cursors of files inside the lookback, so
events parsed under the old rules are re-derived and existing summaries are
rebuilt under the new rules. The importer uses stable event keys to keep log
ingestion idempotent after a restart.

## 3. Metrics and definitions

Duration fields come from the CDR unchanged: `botSec`, `queueWaitSec`,
`talkSec`, `totalSec`, `ringSec`. The read model does not re-bill or reinterpret
them.

- `firstMediaMs`: the first inbound caller RTP observed by the application,
  with its delay from answer.
- `openingAudioMs`: the first bot greeting audio, and the warning variant when
  it was queued before any inbound media.
- `firstCallerSpeechAt`: the first non-empty caller transcript. Transcript
  timing can trail the audio itself; it is kept separate from `firstMediaMs`.
- `firstModelResponseAt`: the first model response after the opening turn. A
  turn above one is preferred; flows without an opening can use the first
  response after the caller's first words.
- `firstModelReplyAt` / `firstModelReplyMs`: the first caller-turn latency's
  first audio and total latency. The opening is not reported as the caller's
  first model reply.
- `callerSpeechLevelDb`: the energy-weighted RMS level (dBFS) of the caller's
  voiced uplink frames as delivered to the provider (mean square at or above
  the -40 dBFS VAD boundary, at least 200 ms). `callerNoiseFloorDb`: the median
  RMS level (dBFS) of the caller's non-voiced uplink frames (at least 1 s).
  Both are measured on the existing uplink frames without changing audio, and
  written as one `caller audio level` log line at call teardown. On the first
  importer cycle of a recording-backed deployment the importer backfills
  calls of the lookback window that lack the measurement, reading channel 0
  of their FS recording and writing the same `CALLER_AUDIO_LEVEL` event once
  (state marker `caller_audio_backfill`); the call path is untouched.
- `transferAttempted`: a transfer tool or a queue join. `humanAnswered`: a
  queue bridge or a CDR talk time above zero.
- `HangupParty` is `CALLER` for a queue abandonment, `AI` for an AI leg's final
  BYE, `UPSTREAM` for an upstream cause (for example
  `NORMAL_TEMPORARY_FAILURE`), and otherwise the strongest available evidence,
  never a guess based on a channel name. For a human-answered call, a `PEER`
  release on the caller channel is `CALLER`; a `PEER` release on the answering
  side is `AGENT`; a `PLATFORM` release is only the switch's reaction. Without
  either side's `PEER` evidence the call stays `UNKNOWN`.

Current slow thresholds are 1000 ms for first media, 2000 ms for first model
audio and 30 seconds for queue wait. They are implementation constants in this
slice; per-flow and per-queue overrides are future work.

## 4. Diagnosis

Anomalies are separated by **who paid for the failure**:

- `OUTAGE`: caller got no service, for example an upstream SIP/FS failure or a
  transfer that was never offered.
- `DEGRADED` / `EXPERIENCE`: the caller heard a delivered call with worse
  media, model or flow behaviour.
- `BACKOFFICE`: RClaw sync, callback reconciliation, work-order generation or
  recording ingestion failed after the call; this alone never makes the call
  `NO_SERVICE`.
- `INFO` / `NONE`: an observation only. These do not become the primary issue.

`SelectPrimary` orders by user impact, then severity, then earliest occurrence,
then code, so a rebuild is deterministic. `verdict` is derived from that
selection: `NO_SERVICE`, `DEGRADED`, `BACKOFFICE_ONLY`, `NORMAL`,
`IN_PROGRESS` or `DATA_INCOMPLETE`. A call with a CDR but no chain events is
`DATA_INCOMPLETE`, never `NORMAL`; a call still being imported is
`IN_PROGRESS`.

The primary label is stored as a stable code, and the UI localizes it. The
stored `primaryIssueText` / anomaly `summary` remains the server's evidence
prose for API consumers and failure diagnosis.

The first catalog covers:

- media: opening before inbound media, first-media delay, RTP loss, and
  `MEDIA_NEVER_STARTED` when no inbound call media arrives within the UAS's
  first-media timeout (`AI 30秒听不到话机声音`), and `MODEL_AUDIO_DROPPED` when
  the model-audio send queue dropped frames (`客户听到缺字、断句`);
  `CALLER_AUDIO_TOO_QUIET` when `callerSpeechLevelDb < -35 dBFS`
  (`话机声音太小，ai听不到`) and `CALLER_NOISE_FLOOR_HIGH` when
  `callerNoiseFloorDb >= -45 dBFS` (`客户上行持续存在底噪`) are independent
  warning-level media findings;
- model: no response, recoverable error, interrupted response, high first-audio
  latency, tool failure, guard refusal, unbacked claim, and
  `AI_MODEL_TPM_LIMIT` (`模型TPM超过阈值`) when a model session is refused for
  quota; the provider's quota warning and the start error it becomes are one
  anomaly for the call;
- switch/queue: upstream SIP/FS failure, transfer failed or refused, transfer
  never offered, long queue wait; an upstream release cause that did not decide
  the call is an error-level `SIP_UPSTREAM_RELEASE` observation; a queue
  timeout that overflows and is answered by another leg is a human answer, not
  a no-offer;
- post-call: RClaw sync, callback reconciliation, work-order generation,
  recording ingestion; an RClaw sync that received HTTP 200 is successful even
  when its response did not carry task IDs, while a non-200 sync whose result is
  `FAILED` or `UNKNOWN` remains the RClaw sync anomaly;
- call control and system: maximum duration, `SERVICE_RESTART_CALL_INTERRUPTED`
  when stamping the caller channel fails after an ESL restart
  (`重启服务导致通话中断`), unclassified call-scoped WARN/ERROR. The flow
  engine's repeated-silence fallback (`phase declares no NO_INPUT rule`) is a
  normal ending through the closing target: it becomes the `SILENCE_CLOSING`
  event and never an anomaly, including when a summary is rebuilt from an older
  stored `AICC_WARNING` event. Repeated per-frame audio drops and repeated stamp
  failures are one anomaly per call with the occurrence count in evidence.

Unrecognised call-scoped WARN/ERROR lines become `UNCLASSIFIED_WARNING` or
`UNCLASSIFIED_ERROR`; they are not silently discarded.

## 5. API and UI

The additive read API is:

- `GET /call-chain`: filtered summary page, with `history:read:all`.
  `primaryIssueCodes` may repeat to select several issue codes and matches
  either a call's primary issue or any anomaly row with that code; the
  singular `primaryIssueCode` remains a compatibility alias.
- `GET /call-chain/stats`: verdict, outcome, hangup, issue, category, code and
  severity distributions plus average/p95 latency metrics for a start window.
- `GET /call-chain/{callId}`: summary, anomalies, ordered events and an
  optional `portFlow` table read from the configured call-trace viewer.
  `includeEvents` and `includePortFlow` default to true; the detail screen
  passes false for a fast first paint, loads the slow viewer-backed port table
  in its own request and fetches events only when the operator expands the
  collapsed event list.

The generated types are the wire contract. The admin screen is one row per call
with the call id under its time, the verdict, primary issue, metrics, transfer
state and hangup party, plus separate warning and error counts, and a details
page with the facts, anomalies/evidence, the optional all-link-ports table,
interpreted chain events (collapsed by default and rendered in pages of 200)
and a link to the original CDR/recording/transcript.
The primary-issue share rows are drill-down controls: selecting one toggles that
issue in the multi-select filter and scrolls to the list. The list exports the
rows under its current filters as CSV (paging through the same API). The
primary-issue card shows each issue as `count/windowTotal · percent` against the
unfiltered total calls of the current time window, and displays that window
total beneath the rows; the anomaly-category and anomaly-type cards keep
their within-card percentage and anomaly-row denominator, and the
anomaly-type card filters by `anomalyCode` so a secondary finding is still
searchable. The issue filter lists only the issue codes that occur in the
current window, never a fixed list. The calls card shows the filtered count as
a share of the unfiltered window total. The screen never reads raw provider
payloads.

## 6. Deferred work

- Raw FreeSWITCH/SIP message ingestion.
- Semantic/business quality such as wrong plate, incorrect recommendation or a
  false registration claim that needs a human judgement.
- System-wide events that have no call id (for example an ESL disconnect) and a
  separate global banner.
- Per-flow, per-queue and per-tenant quality thresholds; this single-tenant
  deployment currently has global constants.
- Event retention/partitioning and configurable retention windows. The first
  slice keeps summaries and events indefinitely.
