-- 待确认需求：回访提交及兜底补录后同步 RClaw 酒店工单
-- 需求号确认后重命名，并据最终设计生成 goose migration。
-- SPDX-License-Identifier: Apache-2.0

CREATE TABLE rclaw_callback_deliveries (
    id uuid PRIMARY KEY,
    callback_id uuid NOT NULL,
    call_id uuid NOT NULL,
    origin text NOT NULL,
    request_id uuid NOT NULL,
    session_id text NOT NULL,
    hotel_id text,
    room_number text,
    message text NOT NULL,
    prompt text NOT NULL,
    message_metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
    status text NOT NULL DEFAULT 'PENDING',
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    worker_id text,
    claim_token uuid,
    lease_until timestamptz,
    conversation_created_at timestamptz,
    message_started_at timestamptz,
    turn_id text,
    tool_call_id text,
    task_id text,
    after_sequence bigint NOT NULL DEFAULT 0,
    last_http_status integer,
    last_error_code text,
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    CONSTRAINT fk_rclaw_callback_deliveries_callback
        FOREIGN KEY (callback_id) REFERENCES callbacks (id) ON DELETE RESTRICT,
    CONSTRAINT uq_rclaw_callback_deliveries_callback UNIQUE (callback_id),
    CONSTRAINT uq_rclaw_callback_deliveries_request UNIQUE (request_id),
    CONSTRAINT uq_rclaw_callback_deliveries_session UNIQUE (session_id),
    CONSTRAINT ck_rclaw_callback_deliveries_origin
        CHECK (origin IN ('LIVE_SUBMIT', 'AUTO_RECONCILE')),
    CONSTRAINT ck_rclaw_callback_deliveries_status
        CHECK (status IN ('PENDING', 'BLOCKED_CONTEXT', 'RUNNING', 'RECONCILING',
                          'RETRY', 'SUCCEEDED', 'FAILED')),
    CONSTRAINT ck_rclaw_callback_deliveries_attempts CHECK (attempts >= 0),
    CONSTRAINT ck_rclaw_callback_deliveries_after_sequence CHECK (after_sequence >= 0),
    CONSTRAINT ck_rclaw_callback_deliveries_lease
        CHECK ((status = 'RUNNING' AND worker_id IS NOT NULL AND claim_token IS NOT NULL
                AND lease_until IS NOT NULL) OR status <> 'RUNNING'),
    CONSTRAINT ck_rclaw_callback_deliveries_context
        CHECK (status = 'BLOCKED_CONTEXT' OR
               (hotel_id IS NOT NULL AND btrim(hotel_id) <> '' AND
                room_number IS NOT NULL AND btrim(room_number) <> '')),
    CONSTRAINT ck_rclaw_callback_deliveries_success
        CHECK (status <> 'SUCCEEDED' OR (task_id IS NOT NULL AND btrim(task_id) <> ''))
);

CREATE INDEX idx_rclaw_callback_deliveries_due
    ON rclaw_callback_deliveries (next_attempt_at, created_at, id)
    WHERE status IN ('PENDING', 'RETRY', 'RECONCILING', 'RUNNING');
CREATE INDEX idx_rclaw_callback_deliveries_call
    ON rclaw_callback_deliveries (call_id, created_at, id);

COMMENT ON TABLE rclaw_callback_deliveries IS
    'RClaw callback delivery outbox, worker queue and audit record';
COMMENT ON COLUMN rclaw_callback_deliveries.callback_id IS
    'Local callback; unique so one callback has at most one RClaw delivery intent';
COMMENT ON COLUMN rclaw_callback_deliveries.request_id IS
    'Stable id reused as client_turn_id and X-Trace-ID';
COMMENT ON COLUMN rclaw_callback_deliveries.session_id IS
    'Stable RClaw conversation id dedicated to this callback';
COMMENT ON COLUMN rclaw_callback_deliveries.hotel_id IS
    'Required trusted hotel id for deliverable rows; sent as message_metadata.platformId and required as create_task.channelCode';
COMMENT ON COLUMN rclaw_callback_deliveries.message_started_at IS
    'Set before the side-effecting message request; recovery afterwards is read-only';
COMMENT ON COLUMN rclaw_callback_deliveries.task_id IS
    'RClaw task number proven by a successful create_task result';

-- goose Down: DROP TABLE rclaw_callback_deliveries;
