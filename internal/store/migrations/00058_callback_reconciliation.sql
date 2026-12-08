-- SPDX-License-Identifier: Apache-2.0

-- A finished AI call is checked once for callbacks the conversation promised
-- but did not persist. This row is both the durable work queue and its audit:
-- a process restart loses neither the work nor the model answer, and a lease
-- lets a later worker take over a job whose owner disappeared.

-- +goose Up
CREATE TABLE callback_reconcile_jobs (
    call_id               uuid PRIMARY KEY,
    status                varchar(16) NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'RUNNING', 'RETRY', 'DONE', 'FAILED')),
    attempts              int NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at       timestamptz NOT NULL DEFAULT now(),
    worker_id             text NOT NULL DEFAULT '',
    claim_token           uuid,
    lease_until           timestamptz,
    flow_revision_id      uuid,
    prompt_version        varchar(32) NOT NULL DEFAULT '',
    model                 text NOT NULL DEFAULT '',
    expected_count        int NOT NULL DEFAULT 0 CHECK (expected_count >= 0),
    existing_count        int NOT NULL DEFAULT 0 CHECK (existing_count >= 0),
    created_count         int NOT NULL DEFAULT 0 CHECK (created_count >= 0),
    created_callback_ids  uuid[] NOT NULL DEFAULT '{}',
    model_output          jsonb,
    last_error            text NOT NULL DEFAULT '',
    created_at            timestamptz NOT NULL DEFAULT now(),
    started_at            timestamptz,
    completed_at          timestamptz,
    CONSTRAINT callback_reconcile_jobs_running_lease_check CHECK (
        (status = 'RUNNING' AND claim_token IS NOT NULL AND lease_until IS NOT NULL)
        OR status <> 'RUNNING'
    )
);

CREATE INDEX idx_callback_reconcile_jobs_queue
    ON callback_reconcile_jobs (next_attempt_at, created_at)
    WHERE status IN ('PENDING', 'RETRY');

CREATE INDEX idx_callback_reconcile_jobs_expired_lease
    ON callback_reconcile_jobs (lease_until)
    WHERE status = 'RUNNING';

-- +goose Down
DROP TABLE callback_reconcile_jobs;
