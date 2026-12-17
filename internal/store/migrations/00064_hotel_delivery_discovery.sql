-- SPDX-License-Identifier: Apache-2.0
-- +goose Up
ALTER TABLE hotels ADD COLUMN delivery_enabled_at timestamptz;
UPDATE hotels SET delivery_enabled_at = now() WHERE is_delivery_enabled;
ALTER TABLE hotels ADD CONSTRAINT hotels_delivery_enabled_at
    CHECK (is_delivery_enabled = (delivery_enabled_at IS NOT NULL));

CREATE INDEX callback_reconcile_jobs_delivery_ready ON callback_reconcile_jobs (completed_at, call_id)
    WHERE status = 'DONE' AND model_output IS NOT NULL AND flow_revision_id IS NOT NULL;

-- +goose Down
DROP INDEX callback_reconcile_jobs_delivery_ready;
ALTER TABLE hotels DROP COLUMN delivery_enabled_at;
