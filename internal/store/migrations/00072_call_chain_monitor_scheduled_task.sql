-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
ALTER TABLE scheduled_tasks
    ADD COLUMN task_type text NOT NULL DEFAULT 'BOT_QUEUE_UNAVAILABLE',
    ADD COLUMN channels text[] NOT NULL DEFAULT '{}',
    ADD COLUMN scan_interval_sec integer,
    ADD COLUMN scan_cursor_at timestamptz,
    ADD COLUMN dsh_recipients text[] NOT NULL DEFAULT '{}';

-- Existing availability tasks select one channel. The array is authoritative
-- for call-chain monitors, which may send through SMS and DSH workbench.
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

-- One finding alerts every selected channel and recipient exactly once, even
-- when a later call-chain rebuild recreates the same anomaly row.
CREATE UNIQUE INDEX idx_scheduled_task_callchain_delivery_once
    ON scheduled_task_deliveries
       (scheduled_task_id, call_id, anomaly_code, anomaly_occurred_at, channel, recipient)
    WHERE call_id IS NOT NULL AND anomaly_code <> ''
      AND anomaly_occurred_at IS NOT NULL AND NOT is_test;

CREATE INDEX idx_call_chain_summary_updated
    ON call_chain_summary (updated_at);

-- +goose Down
DROP INDEX idx_call_chain_summary_updated;
DROP INDEX idx_scheduled_task_callchain_delivery_once;

DELETE FROM scheduled_tasks WHERE task_type = 'CALL_CHAIN_MONITOR';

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

ALTER TABLE scheduled_task_deliveries
    DROP COLUMN call_id,
    DROP COLUMN from_number,
    DROP COLUMN to_number,
    DROP COLUMN anomaly_severity,
    DROP COLUMN anomaly_code,
    DROP COLUMN anomaly_title,
    DROP COLUMN anomaly_summary,
    DROP COLUMN anomaly_occurred_at;
