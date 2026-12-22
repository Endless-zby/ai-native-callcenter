-- SPDX-License-Identifier: Apache-2.0

-- Task-status callbacks and robot-delivery synchronisation address every work
-- order of one call.  Without this index each such write scans the whole table,
-- which would turn the new feature into extra latency for existing delivery
-- and callback traffic as the table grows.

-- +goose Up
CREATE INDEX idx_work_orders_call_id ON work_orders (call_id);

-- +goose Down
DROP INDEX idx_work_orders_call_id;
