-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
ALTER TABLE call_chain_summary
    ADD COLUMN warn_count integer NOT NULL DEFAULT 0,
    ADD COLUMN error_count integer NOT NULL DEFAULT 0,
    ADD COLUMN hangup_sip_status integer NOT NULL DEFAULT 0;

UPDATE call_chain_summary s
SET warn_count = counts.warn_count,
    error_count = counts.error_count
FROM (
    SELECT call_id,
           count(*) FILTER (WHERE severity = 'WARN') AS warn_count,
           count(*) FILTER (WHERE severity IN ('ERROR', 'CRITICAL')) AS error_count
    FROM call_chain_anomalies
    GROUP BY call_id
) counts
WHERE counts.call_id = s.call_id;

-- +goose Down
ALTER TABLE call_chain_summary
    DROP COLUMN hangup_sip_status,
    DROP COLUMN error_count,
    DROP COLUMN warn_count;
