# Model account pool — open findings (2026-12-07)

This note records a decision pending implementation; it is not a finished design
and it does not change the behaviour described in the code.

## Exhausted quota still enters the AI path

When every enabled account is at its rolling-minute TPM or session limit,
`Store.SelectAccount` returns `ErrNoAccountQuota`. The orchestrator currently
logs the condition and records a `NO_ACCOUNT_QUOTA` event, then continues with
the startup provider profile. With no environment API key left in a deployment
(the intended account-pool setup) the provider session cannot start, so the
call fails and `rescue` transfers it to the DID's fallback queue.

That means a new call is admitted to the bot flow and attempts a model
connection before it is sent to the human fallback. It does not play the AI
opening, but it can leave the caller in silence while the failed session is
torn down.

The intended behaviour is to make this a pre-session decision:

```text
SelectAccount returns no quota
→ record the TPM event
→ skip provider.New / provider session.Start
→ rescue (or transfer) to the fallback queue immediately
```

Two follow-up points belong with that change:

- The account-pool path must not fall back to a provider key from the
  environment when no account has quota. A residual `ALIYUN_API_KEY` would
  otherwise bypass the pool limit.
- The caller should reach the fallback queue without waiting for a provider
  dial or session timeout.

Status: recorded, not implemented. Existing calls keep the current
"attempt then rescue" behaviour until this is changed.
