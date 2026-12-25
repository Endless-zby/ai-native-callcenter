-- SPDX-License-Identifier: Apache-2.0

-- Snapshot the platform of the call a work order was reconstructed from.
-- Existing work orders stay NULL; only newly generated rows are filled.

-- +goose Up
ALTER TABLE work_orders ADD COLUMN platform_id text;

-- +goose Down
ALTER TABLE work_orders DROP COLUMN platform_id;
