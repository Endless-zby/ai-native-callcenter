-- SPDX-License-Identifier: Apache-2.0

-- The administrative reconciliation ledger is read newest first and may be
-- bounded by created_at. call_id keeps equal timestamps stable across pages.

-- +goose Up
CREATE INDEX idx_callback_reconcile_jobs_created
    ON callback_reconcile_jobs (created_at DESC, call_id DESC);

-- +goose Down
DROP INDEX idx_callback_reconcile_jobs_created;
