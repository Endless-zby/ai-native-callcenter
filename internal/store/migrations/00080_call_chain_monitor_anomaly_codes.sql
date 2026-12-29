-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
ALTER TABLE call_chain_monitor_tasks
    ADD COLUMN anomaly_codes text[] NOT NULL DEFAULT '{}'
        CHECK (cardinality(anomaly_codes) <= 100);

-- +goose Down
ALTER TABLE call_chain_monitor_tasks
    DROP COLUMN anomaly_codes;
