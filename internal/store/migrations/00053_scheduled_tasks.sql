-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
CREATE TABLE scheduled_tasks (
    id                      uuid PRIMARY KEY,
    revision                bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    name                    text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    -- A deleted DID or queue leaves the task's target unknown. It must not
    -- block changes to the call routing configuration or erase alert history.
    did_id                  uuid NOT NULL,
    queue_id                uuid NOT NULL,
    threshold_sec           int NOT NULL CHECK (threshold_sec BETWEEN 60 AND 86400),
    is_enabled              boolean NOT NULL DEFAULT false,
    "window"                jsonb NOT NULL DEFAULT 'null'::jsonb,
    channel                 text NOT NULL CHECK (channel IN ('SMS', 'WEBHOOK')),
    recipients              text[] NOT NULL CHECK (cardinality(recipients) BETWEEN 1 AND 10),
    status                  text NOT NULL
        CHECK (status IN ('DISABLED', 'OUTSIDE_HOURS', 'UNKNOWN', 'AVAILABLE', 'UNAVAILABLE')),
    available_agent_count   int CHECK (available_agent_count >= 0),
    unavailable_since_at    timestamptz,
    last_checked_at         timestamptz,
    has_alerted             boolean NOT NULL DEFAULT false,
    last_test_at            timestamptz
);

CREATE TABLE scheduled_task_deliveries (
    id                      uuid PRIMARY KEY,
    scheduled_task_id       uuid NOT NULL,
    channel                 text NOT NULL CHECK (channel IN ('SMS', 'WEBHOOK')),
    recipient               text NOT NULL CHECK (char_length(recipient) BETWEEN 1 AND 120),
    task_name               text NOT NULL,
    did_number              text NOT NULL,
    queue_name              text NOT NULL,
    threshold_sec           int NOT NULL,
    unavailable_since_at    timestamptz,
    is_test                 boolean NOT NULL,
    is_retry_cancelled      boolean NOT NULL DEFAULT false,
    status                  text NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'SENDING', 'ACCEPTED', 'FAILED', 'UNKNOWN', 'CANCELLED')),
    attempts                int NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    created_at              timestamptz NOT NULL DEFAULT now(),
    updated_at              timestamptz NOT NULL DEFAULT now(),
    next_attempt_at         timestamptz NOT NULL DEFAULT now(),
    provider_message_id     text NOT NULL DEFAULT '',
    last_error              text NOT NULL DEFAULT '',
    CONSTRAINT fk_scheduled_task_deliveries_scheduled_tasks
        FOREIGN KEY (scheduled_task_id) REFERENCES scheduled_tasks (id) ON DELETE CASCADE
);

CREATE INDEX idx_scheduled_task_deliveries_recent
    ON scheduled_task_deliveries (scheduled_task_id, created_at DESC, id DESC);

CREATE INDEX idx_scheduled_task_deliveries_due
    ON scheduled_task_deliveries (next_attempt_at, id)
    WHERE status IN ('PENDING', 'SENDING');

-- +goose Down
DROP TABLE scheduled_task_deliveries;
DROP TABLE scheduled_tasks;
