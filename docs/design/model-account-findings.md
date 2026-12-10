# Model account pool — TPM is observational (2026-12-10)

This note replaces the earlier open finding that made local TPM a pre-session
admission gate. The code now separates the two limits:

```text
TPM       observed and recorded; never blocks a request
sessions  still a local admission gate (starts per period)
```

## TPM

`Store.RecordUsage` feeds a process-local rolling-minute token count and writes
one `ACCOUNT_TPM_LIMIT` row when an account crosses its configured limit. That
row is tracing only. `Store.SelectAccount` does not skip an account because
`tokens >= tpm_limit`; the request still goes to the provider, and the provider
response decides whether the account is over quota.

A TPM crossing during a live call therefore changes nothing about that call:
its model session and responses continue.

## Session starts

`Store.SelectAccount` still skips an account whose rolling-minute session-start
count reached `SessionLimit`. That is a local concurrency/start control, not a
TPM claim. When every enabled account is at that gate, the selector returns
`ErrNoAccountQuota`; the orchestrator records `NO_ACCOUNT_QUOTA` and follows the
existing startup-profile / fallback-queue path.

Keeping this gate means `NO_ACCOUNT_QUOTA` can still occur from session starts,
but never from the local token count.

## Consequences

- A local TPM event no longer prevents a new call from reaching the provider.
- A provider refusal (429, `CLOSE_1007`, etc.) remains authoritative and takes
  the existing `rescue` path to the number's fallback queue.
- `least_tpm` selection may still prefer the account with the lower current
  utilization, but it does not exclude an account that is over its TPM limit.
