# Model account pool — local quota is observational (2026-12-10)

This note replaces the earlier open finding that made local TPM or session
counts a pre-session admission gate. Account selection now treats both as
observations; the provider decides whether a request is over quota.

## Account selection

`Store.SelectAccount` selects an enabled account without excluding it because
its rolling-minute token count reached `tpm_limit` or its session-start count
reached `session_limit`. The request still goes to the provider, and the
provider response is authoritative. `least_tpm` may still prefer the account
with lower current utilization; it does not exclude an over-limit account.

`ErrNoAccountQuota` is no longer returned. `NO_ACCOUNT_QUOTA` rows already in
`model_tpm_events` are historical; the current code does not create them.

The model-account screen lists provider quota refusals only. A provider
refusal is recorded as `PROVIDER_QUOTA_EXCEEDED`, with the call ID and the
selected account. Local `ACCOUNT_TPM_LIMIT` rows remain for diagnostics but
are not shown there.

## What is recorded

`Store.RecordUsage` maintains the process-local rolling-minute token count and
writes one `ACCOUNT_TPM_LIMIT` row when an account crosses its configured TPM
limit. Session starts and active sessions remain visible through the account
usage snapshot and metrics.

A TPM crossing during a live call changes nothing about that call: its model
session and responses continue.

## Provider refusal

A provider refusal (HTTP 429, `CLOSE_1007`, vendor quota text) remains
authoritative. It takes the existing `rescue` path: an inbound call can be
transferred to the number's fallback queue, and a call with no fallback queue
follows its dialplan or prompt.

## Campaign pacing

The separate campaign admission rate meter is not account selection. It still
paces campaign calls; that control can be revisited independently if the
deployment wants every campaign start sent without local pacing.
