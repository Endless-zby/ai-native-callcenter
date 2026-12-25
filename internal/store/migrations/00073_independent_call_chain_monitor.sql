-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
CREATE TABLE call_chain_monitor_tasks (
    id                  uuid PRIMARY KEY,
    revision            bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    name                text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    is_enabled          boolean NOT NULL DEFAULT false,
    status              text NOT NULL CHECK (status IN ('DISABLED', 'ACTIVE')),
    scan_interval_sec   integer NOT NULL CHECK (scan_interval_sec BETWEEN 60 AND 86400),
    channels            text[] NOT NULL CHECK (cardinality(channels) BETWEEN 1 AND 2),
    sms_recipients      text[] NOT NULL DEFAULT '{}' CHECK (cardinality(sms_recipients) <= 10),
    dsh_recipients      text[] NOT NULL DEFAULT '{}' CHECK (cardinality(dsh_recipients) <= 10),
    dsh_notification    jsonb NOT NULL DEFAULT '{}'::jsonb,
    last_scanned_at     timestamptz,
    scan_cursor_at      timestamptz,
    last_test_at        timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT call_chain_monitor_tasks_channels_allowed_check
        CHECK (channels <@ ARRAY['SMS', 'DSH_WORKBENCH']::text[]),
    CONSTRAINT call_chain_monitor_tasks_sms_required_check
        CHECK (NOT ('SMS' = ANY (channels)) OR cardinality(sms_recipients) BETWEEN 1 AND 10),
    CONSTRAINT call_chain_monitor_tasks_dsh_required_check
        CHECK (NOT ('DSH_WORKBENCH' = ANY (channels)) OR cardinality(dsh_recipients) BETWEEN 1 AND 10)
);

CREATE TABLE call_chain_monitor_deliveries (
    id                      uuid PRIMARY KEY,
    task_id                 uuid NOT NULL REFERENCES call_chain_monitor_tasks (id) ON DELETE CASCADE,
    channel                 text NOT NULL CHECK (channel IN ('SMS', 'DSH_WORKBENCH')),
    recipient               text NOT NULL CHECK (char_length(recipient) BETWEEN 1 AND 120),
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
    sms_content             text NOT NULL DEFAULT '' CHECK (char_length(sms_content) <= 300),
    dsh_notification        jsonb NOT NULL DEFAULT '{}'::jsonb,
    call_id                 uuid,
    from_number             text NOT NULL DEFAULT '',
    to_number               text NOT NULL DEFAULT '',
    anomaly_severity        text NOT NULL DEFAULT '',
    anomaly_code            text NOT NULL DEFAULT '',
    anomaly_title           text NOT NULL DEFAULT '',
    anomaly_summary         text NOT NULL DEFAULT '',
    anomaly_occurred_at     timestamptz
);

CREATE INDEX idx_call_chain_monitor_deliveries_recent
    ON call_chain_monitor_deliveries (task_id, created_at DESC, id DESC);

CREATE INDEX idx_call_chain_monitor_deliveries_due
    ON call_chain_monitor_deliveries (next_attempt_at, id)
    WHERE status IN ('PENDING', 'SENDING');

CREATE UNIQUE INDEX idx_call_chain_monitor_delivery_once
    ON call_chain_monitor_deliveries (task_id, call_id, anomaly_code, anomaly_occurred_at, channel, recipient)
    WHERE call_id IS NOT NULL AND anomaly_code <> ''
      AND anomaly_occurred_at IS NOT NULL AND NOT is_test;

-- Move the call-chain tasks that the interim scheduled-task type stored. The
-- old queue-task fields (bot, queue, threshold, window) are deliberately not
-- carried over; they do not describe this monitor.
INSERT INTO call_chain_monitor_tasks (
    id, revision, name, is_enabled, status, scan_interval_sec, channels,
    sms_recipients, dsh_recipients, dsh_notification, last_scanned_at,
    scan_cursor_at, last_test_at, created_at, updated_at
)
SELECT id, revision, name, is_enabled,
       CASE WHEN status = 'ACTIVE' THEN 'ACTIVE' ELSE 'DISABLED' END,
       COALESCE(scan_interval_sec, 300), channels, recipients, dsh_recipients,
       CASE WHEN 'DSH_WORKBENCH' = ANY (channels) THEN
           jsonb_build_object(
               'targetType', COALESCE(NULLIF(dsh_notification->>'targetType', ''), 'USER'),
               'channelCode', COALESCE(dsh_notification->>'channelCode', '')
           )
       ELSE '{}'::jsonb END,
       last_checked_at, scan_cursor_at, last_test_at, now(), now()
FROM scheduled_tasks
WHERE task_type = 'CALL_CHAIN_MONITOR';

INSERT INTO call_chain_monitor_deliveries (
    id, task_id, channel, recipient, is_test, is_retry_cancelled, status,
    attempts, created_at, updated_at, next_attempt_at, provider_message_id,
    last_error, sms_content, dsh_notification, call_id, from_number, to_number,
    anomaly_severity, anomaly_code, anomaly_title, anomaly_summary, anomaly_occurred_at
)
SELECT d.id, d.scheduled_task_id, d.channel, d.recipient, d.is_test,
       d.is_retry_cancelled, d.status, d.attempts, d.created_at, d.updated_at,
       d.next_attempt_at, d.provider_message_id, d.last_error, d.sms_content,
       d.dsh_notification, d.call_id, d.from_number, d.to_number,
       d.anomaly_severity, d.anomaly_code, d.anomaly_title, d.anomaly_summary,
       d.anomaly_occurred_at
FROM scheduled_task_deliveries AS d
JOIN scheduled_tasks AS t ON t.id = d.scheduled_task_id
WHERE t.task_type = 'CALL_CHAIN_MONITOR';

DELETE FROM scheduled_tasks WHERE task_type = 'CALL_CHAIN_MONITOR';

-- Restore the queue-availability schema. It must not carry the call-chain
-- monitor's fields or type.
ALTER TABLE scheduled_tasks
    DROP CONSTRAINT scheduled_tasks_task_type_check,
    DROP CONSTRAINT scheduled_tasks_channels_check,
    DROP CONSTRAINT scheduled_tasks_scan_interval_check,
    DROP CONSTRAINT scheduled_tasks_dsh_recipients_check,
    DROP CONSTRAINT scheduled_tasks_threshold_sec_check,
    DROP CONSTRAINT scheduled_tasks_recipients_check,
    DROP CONSTRAINT scheduled_tasks_status_check;

ALTER TABLE scheduled_tasks
    ADD CONSTRAINT scheduled_tasks_threshold_sec_check
        CHECK (threshold_sec BETWEEN 60 AND 86400),
    ADD CONSTRAINT scheduled_tasks_recipients_check
        CHECK (cardinality(recipients) BETWEEN 1 AND 10),
    ADD CONSTRAINT scheduled_tasks_status_check
        CHECK (status IN ('DISABLED', 'OUTSIDE_HOURS', 'UNKNOWN', 'AVAILABLE', 'UNAVAILABLE')),
    ALTER COLUMN queue_id SET NOT NULL;

ALTER TABLE scheduled_tasks
    DROP COLUMN task_type,
    DROP COLUMN channels,
    DROP COLUMN scan_interval_sec,
    DROP COLUMN scan_cursor_at,
    DROP COLUMN dsh_recipients;

DROP INDEX idx_scheduled_task_callchain_delivery_once;

ALTER TABLE scheduled_task_deliveries
    DROP COLUMN call_id,
    DROP COLUMN from_number,
    DROP COLUMN to_number,
    DROP COLUMN anomaly_severity,
    DROP COLUMN anomaly_code,
    DROP COLUMN anomaly_title,
    DROP COLUMN anomaly_summary,
    DROP COLUMN anomaly_occurred_at;

-- +goose Down
ALTER TABLE scheduled_tasks
    ADD COLUMN task_type text NOT NULL DEFAULT 'BOT_QUEUE_UNAVAILABLE',
    ADD COLUMN channels text[] NOT NULL DEFAULT '{}',
    ADD COLUMN scan_interval_sec integer,
    ADD COLUMN scan_cursor_at timestamptz,
    ADD COLUMN dsh_recipients text[] NOT NULL DEFAULT '{}';

UPDATE scheduled_tasks SET channels = ARRAY[channel];

ALTER TABLE scheduled_tasks
    DROP CONSTRAINT scheduled_tasks_threshold_sec_check,
    DROP CONSTRAINT scheduled_tasks_recipients_check,
    DROP CONSTRAINT scheduled_tasks_status_check,
    ALTER COLUMN queue_id DROP NOT NULL;

ALTER TABLE scheduled_tasks
    ADD CONSTRAINT scheduled_tasks_task_type_check
        CHECK (task_type IN ('BOT_QUEUE_UNAVAILABLE', 'CALL_CHAIN_MONITOR')),
    ADD CONSTRAINT scheduled_tasks_channels_check
        CHECK (cardinality(channels) BETWEEN 1 AND 2 AND channels[1] = channel),
    ADD CONSTRAINT scheduled_tasks_scan_interval_check
        CHECK ((task_type = 'CALL_CHAIN_MONITOR' AND scan_interval_sec BETWEEN 60 AND 86400)
            OR (task_type = 'BOT_QUEUE_UNAVAILABLE' AND scan_interval_sec IS NULL)),
    ADD CONSTRAINT scheduled_tasks_dsh_recipients_check
        CHECK (cardinality(dsh_recipients) <= 10),
    ADD CONSTRAINT scheduled_tasks_threshold_sec_check
        CHECK ((task_type = 'CALL_CHAIN_MONITOR' AND threshold_sec = 0)
            OR (task_type = 'BOT_QUEUE_UNAVAILABLE' AND threshold_sec BETWEEN 60 AND 86400)),
    ADD CONSTRAINT scheduled_tasks_recipients_check
        CHECK (cardinality(recipients) <= 10
            AND (task_type = 'CALL_CHAIN_MONITOR' OR cardinality(recipients) >= 1)),
    ADD CONSTRAINT scheduled_tasks_status_check
        CHECK (status IN ('DISABLED', 'OUTSIDE_HOURS', 'UNKNOWN', 'AVAILABLE', 'UNAVAILABLE', 'ACTIVE'));

ALTER TABLE scheduled_task_deliveries
    ADD COLUMN call_id uuid,
    ADD COLUMN from_number text NOT NULL DEFAULT '',
    ADD COLUMN to_number text NOT NULL DEFAULT '',
    ADD COLUMN anomaly_severity text NOT NULL DEFAULT '',
    ADD COLUMN anomaly_code text NOT NULL DEFAULT '',
    ADD COLUMN anomaly_title text NOT NULL DEFAULT '',
    ADD COLUMN anomaly_summary text NOT NULL DEFAULT '',
    ADD COLUMN anomaly_occurred_at timestamptz;

INSERT INTO scheduled_tasks (
    id, revision, name, task_type, did_id, queue_id, threshold_sec, is_enabled,
    "window", channel, channels, recipients, status, available_agent_count,
    unavailable_since_at, last_checked_at, has_alerted, last_test_at, flow_id,
    queue_ids, sms_content, dsh_notification, dsh_recipients,
    scan_interval_sec, scan_cursor_at
)
SELECT id, revision, name, 'CALL_CHAIN_MONITOR', NULL, NULL, 0, is_enabled,
       'null'::jsonb, channels[1], channels, sms_recipients, status, NULL,
       NULL, last_scanned_at, false, last_test_at, NULL, '{}'::uuid[], '',
       dsh_notification, dsh_recipients, scan_interval_sec, scan_cursor_at
FROM call_chain_monitor_tasks;

INSERT INTO scheduled_task_deliveries (
    id, scheduled_task_id, channel, recipient, task_name, did_number, queue_name,
    threshold_sec, unavailable_since_at, is_test, is_retry_cancelled, status,
    attempts, created_at, updated_at, next_attempt_at, provider_message_id,
    last_error, sms_content, dsh_notification, call_id, from_number, to_number,
    anomaly_severity, anomaly_code, anomaly_title, anomaly_summary, anomaly_occurred_at
)
SELECT d.id, d.task_id, d.channel, d.recipient, t.name, '', '', 0, NULL,
       d.is_test, d.is_retry_cancelled, d.status, d.attempts, d.created_at,
       d.updated_at, d.next_attempt_at, d.provider_message_id, d.last_error,
       d.sms_content, d.dsh_notification, d.call_id, d.from_number, d.to_number,
       d.anomaly_severity, d.anomaly_code, d.anomaly_title, d.anomaly_summary,
       d.anomaly_occurred_at
FROM call_chain_monitor_deliveries AS d
JOIN call_chain_monitor_tasks AS t ON t.id = d.task_id;

CREATE UNIQUE INDEX idx_scheduled_task_callchain_delivery_once
    ON scheduled_task_deliveries
       (scheduled_task_id, call_id, anomaly_code, anomaly_occurred_at, channel, recipient)
    WHERE call_id IS NOT NULL AND anomaly_code <> ''
      AND anomaly_occurred_at IS NOT NULL AND NOT is_test;

DROP TABLE call_chain_monitor_deliveries;
DROP TABLE call_chain_monitor_tasks;
