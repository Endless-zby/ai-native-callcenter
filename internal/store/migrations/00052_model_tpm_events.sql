-- SPDX-License-Identifier: Apache-2.0
-- Persisted TPM limit crossings and exhausted selections, for tracing a call
-- that could not be admitted to an account or that pushed one over its
-- rolling-minute limit. No API key is stored here.

-- +goose Up
CREATE TABLE model_tpm_events (
    id uuid PRIMARY KEY,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    account_id uuid,
    account_name text NOT NULL DEFAULT '',
    key_hint text NOT NULL DEFAULT '',
    call_id uuid,
    flow_slug text NOT NULL DEFAULT '',
    did text NOT NULL DEFAULT '',
    reason text NOT NULL,
    tpm_used bigint NOT NULL DEFAULT 0,
    tpm_limit integer NOT NULL DEFAULT 0,
    tokens integer NOT NULL DEFAULT 0
);
CREATE INDEX model_tpm_events_occurred ON model_tpm_events (occurred_at DESC, id DESC);
CREATE INDEX model_tpm_events_call ON model_tpm_events (call_id) WHERE call_id IS NOT NULL;

-- +goose Down
DROP TABLE model_tpm_events;
