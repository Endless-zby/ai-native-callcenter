-- SPDX-License-Identifier: Apache-2.0

-- A finished AI call is audited once, after callback reconciliation has
-- settled the call's callbacks. The job row is the durable queue; the result
-- columns are what the admin pages read back by call id.
-- The auditor discovers reconciled calls itself, so reconciliation's own
-- transactions never touch these tables.

-- +goose Up
CREATE TABLE call_audit_settings (
    id                 smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    is_audit_enabled   boolean NOT NULL DEFAULT true,
    -- Only calls reconciled from here on are audited.
    audit_since        timestamptz NOT NULL DEFAULT now(),
    is_notify_enabled  boolean NOT NULL DEFAULT false,
    channel_code       text NOT NULL DEFAULT '',
    target_type        text NOT NULL DEFAULT 'USER'
        CHECK (target_type IN ('USER', 'DEPARTMENT', 'ALL')),
    recipients         text[] NOT NULL DEFAULT '{}',
    updated_at         timestamptz NOT NULL DEFAULT now()
);

INSERT INTO call_audit_settings (id) VALUES (1);

CREATE TABLE call_audit_jobs (
    call_id            uuid PRIMARY KEY,
    status             varchar(16) NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'RUNNING', 'RETRY', 'DONE', 'FAILED', 'SKIPPED')),
    attempts           int NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at    timestamptz NOT NULL DEFAULT now(),
    worker_id          text NOT NULL DEFAULT '',
    claim_token        uuid,
    lease_until        timestamptz,
    flow_revision_id   uuid,
    model              text NOT NULL DEFAULT '',
    from_number        text NOT NULL DEFAULT '',
    started_at_call    timestamptz,
    model_input        jsonb,
    model_output       jsonb,
    answers            jsonb,
    issues             jsonb NOT NULL DEFAULT '[]'::jsonb,
    next_action        text NOT NULL DEFAULT '',
    next_action_label  text NOT NULL DEFAULT '',
    priority           text NOT NULL DEFAULT '',
    emotion            text NOT NULL DEFAULT '',
    is_quality_passed  boolean,
    duration_ms        int,
    skip_reason        text NOT NULL DEFAULT '',
    last_error         text NOT NULL DEFAULT '',
    notify_status      text NOT NULL DEFAULT ''
        CHECK (notify_status IN ('', 'SKIPPED', 'PENDING', 'SENDING', 'SENT', 'FAILED', 'DISABLED')),
    notify_error       text NOT NULL DEFAULT '',
    notify_title       text NOT NULL DEFAULT '',
    notify_text        text NOT NULL DEFAULT '',
    notify_attempts    int NOT NULL DEFAULT 0 CHECK (notify_attempts >= 0),
    notify_next_at     timestamptz NOT NULL DEFAULT now(),
    notify_claim_token uuid,
    notify_lease_until timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    started_at         timestamptz,
    completed_at       timestamptz,
    CONSTRAINT call_audit_jobs_running_lease_check CHECK (
        (status = 'RUNNING' AND claim_token IS NOT NULL AND lease_until IS NOT NULL)
        OR status <> 'RUNNING'
    )
);

CREATE INDEX idx_call_audit_jobs_queue
    ON call_audit_jobs (next_attempt_at, created_at)
    WHERE status IN ('PENDING', 'RETRY');

CREATE INDEX idx_call_audit_jobs_expired_lease
    ON call_audit_jobs (lease_until)
    WHERE status = 'RUNNING';

CREATE INDEX idx_call_audit_jobs_completed
    ON call_audit_jobs (completed_at DESC, call_id DESC);

CREATE INDEX idx_call_audit_jobs_call_time
    ON call_audit_jobs ((coalesce(started_at_call, created_at)) DESC, call_id DESC);

CREATE INDEX idx_call_audit_jobs_notify
    ON call_audit_jobs (notify_next_at, call_id)
    WHERE notify_status IN ('PENDING', 'SENDING');

-- +goose Down
DROP TABLE call_audit_jobs;
DROP TABLE call_audit_settings;
