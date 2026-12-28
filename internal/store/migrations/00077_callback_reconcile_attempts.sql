-- SPDX-License-Identifier: Apache-2.0

-- Keep every completed reconciliation attempt's model input, raw reply and
-- error. Previously a failed attempt survived only as the job's last_error,
-- which hid the inputs and outputs needed to diagnose validation failures.

-- +goose Up
CREATE TABLE callback_reconcile_attempts (
    call_id       uuid NOT NULL REFERENCES callback_reconcile_jobs(call_id) ON DELETE CASCADE,
    attempt       integer NOT NULL CHECK (attempt > 0),
    status        varchar(16) NOT NULL CHECK (status IN ('DONE', 'FAILED', 'SKIPPED')),
    worker_id     text NOT NULL DEFAULT '',
    started_at    timestamptz NOT NULL,
    completed_at  timestamptz NOT NULL,
    model_input   jsonb,
    raw_output    text,
    error         text NOT NULL DEFAULT '',
    PRIMARY KEY (call_id, attempt)
);

COMMENT ON TABLE callback_reconcile_attempts IS '每次回访对账尝试的模型输入、原始输出和报错，供管理页面排障。';

-- Existing terminal jobs only retain the data of their last attempt. Keep that
-- attempt visible; earlier attempts cannot be reconstructed from the old row.
INSERT INTO callback_reconcile_attempts (
    call_id, attempt, status, worker_id, started_at, completed_at,
    model_input, raw_output, error
)
SELECT j.call_id,
       j.attempts,
       CASE WHEN j.status = 'DONE' AND j.model_output IS NULL THEN 'SKIPPED' ELSE j.status END,
       '',
       COALESCE(j.started_at, j.created_at),
       COALESCE(j.completed_at, j.started_at, j.created_at),
       j.model_input,
       j.model_output::text,
       j.last_error
FROM callback_reconcile_jobs j
WHERE j.status IN ('DONE', 'FAILED')
  AND j.attempts > 0
ON CONFLICT (call_id, attempt) DO NOTHING;

-- +goose Down
DROP TABLE callback_reconcile_attempts;
