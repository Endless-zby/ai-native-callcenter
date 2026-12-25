-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
CREATE TABLE server_usage_alert_config (
    id                    smallint PRIMARY KEY CHECK (id = 1),
    revision              bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    is_enabled            boolean NOT NULL DEFAULT false,
    cpu_threshold_pct     integer NOT NULL DEFAULT 90 CHECK (cpu_threshold_pct BETWEEN 0 AND 100),
    memory_threshold_pct  integer NOT NULL DEFAULT 90 CHECK (memory_threshold_pct BETWEEN 0 AND 100),
    disk_threshold_pct    integer NOT NULL DEFAULT 90 CHECK (disk_threshold_pct BETWEEN 0 AND 100),
    channels              text[] NOT NULL DEFAULT '{}'
        CHECK (channels <@ ARRAY['SMS', 'DSH_WORKBENCH']::text[]),
    sms_recipients        text[] NOT NULL DEFAULT '{}' CHECK (cardinality(sms_recipients) <= 10),
    dsh_recipients        text[] NOT NULL DEFAULT '{}' CHECK (cardinality(dsh_recipients) <= 10),
    dsh_notification      jsonb NOT NULL DEFAULT '{}'::jsonb,
    breached_metrics      text[] NOT NULL DEFAULT '{}'
        CHECK (breached_metrics <@ ARRAY['CPU', 'MEMORY', 'DISK']::text[]),
    last_test_at          timestamptz,
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT server_usage_alert_config_sms_required_check
        CHECK (NOT ('SMS' = ANY (channels)) OR cardinality(sms_recipients) BETWEEN 1 AND 10),
    CONSTRAINT server_usage_alert_config_dsh_required_check
        CHECK (NOT ('DSH_WORKBENCH' = ANY (channels)) OR cardinality(dsh_recipients) BETWEEN 1 AND 10)
);

INSERT INTO server_usage_alert_config (id) VALUES (1);

CREATE TABLE server_usage_alert_deliveries (
    id                  uuid PRIMARY KEY,
    channel             text NOT NULL CHECK (channel IN ('SMS', 'DSH_WORKBENCH')),
    recipient           text NOT NULL CHECK (char_length(recipient) BETWEEN 1 AND 120),
    is_test             boolean NOT NULL,
    is_retry_cancelled  boolean NOT NULL DEFAULT false,
    status              text NOT NULL DEFAULT 'PENDING'
        CHECK (status IN ('PENDING', 'SENDING', 'ACCEPTED', 'FAILED', 'UNKNOWN', 'CANCELLED')),
    attempts            integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    next_attempt_at     timestamptz NOT NULL DEFAULT now(),
    provider_message_id text NOT NULL DEFAULT '',
    last_error          text NOT NULL DEFAULT '',
    sms_content         text NOT NULL DEFAULT '' CHECK (char_length(sms_content) <= 300),
    dsh_notification    jsonb NOT NULL DEFAULT '{}'::jsonb,
    metric              text NOT NULL DEFAULT '' CHECK (metric IN ('', 'CPU', 'MEMORY', 'DISK')),
    usage_pct           double precision NOT NULL DEFAULT 0,
    threshold_pct       integer NOT NULL DEFAULT 0 CHECK (threshold_pct BETWEEN 0 AND 100),
    sampled_at          timestamptz
);

CREATE INDEX idx_server_usage_alert_deliveries_recent
    ON server_usage_alert_deliveries (created_at DESC, id DESC);

CREATE INDEX idx_server_usage_alert_deliveries_due
    ON server_usage_alert_deliveries (next_attempt_at, id)
    WHERE status IN ('PENDING', 'SENDING');

-- +goose Down
DROP TABLE server_usage_alert_deliveries;
DROP TABLE server_usage_alert_config;
