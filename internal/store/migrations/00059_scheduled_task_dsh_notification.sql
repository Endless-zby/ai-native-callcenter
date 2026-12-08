-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
ALTER TABLE scheduled_tasks DROP CONSTRAINT scheduled_tasks_channel_check;
ALTER TABLE scheduled_tasks ADD CONSTRAINT scheduled_tasks_channel_check
    CHECK (channel IN ('SMS', 'WEBHOOK', 'DSH_WORKBENCH'));
ALTER TABLE scheduled_task_deliveries DROP CONSTRAINT scheduled_task_deliveries_channel_check;
ALTER TABLE scheduled_task_deliveries ADD CONSTRAINT scheduled_task_deliveries_channel_check
    CHECK (channel IN ('SMS', 'WEBHOOK', 'DSH_WORKBENCH'));
ALTER TABLE scheduled_tasks ADD COLUMN dsh_notification jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE scheduled_task_deliveries ADD COLUMN dsh_notification jsonb NOT NULL DEFAULT '{}'::jsonb;

-- +goose Down
DELETE FROM scheduled_task_deliveries WHERE channel = 'DSH_WORKBENCH';
DELETE FROM scheduled_tasks WHERE channel = 'DSH_WORKBENCH';
ALTER TABLE scheduled_tasks DROP COLUMN dsh_notification;
ALTER TABLE scheduled_task_deliveries DROP COLUMN dsh_notification;
ALTER TABLE scheduled_tasks DROP CONSTRAINT scheduled_tasks_channel_check;
ALTER TABLE scheduled_tasks ADD CONSTRAINT scheduled_tasks_channel_check CHECK (channel IN ('SMS', 'WEBHOOK'));
ALTER TABLE scheduled_task_deliveries DROP CONSTRAINT scheduled_task_deliveries_channel_check;
ALTER TABLE scheduled_task_deliveries ADD CONSTRAINT scheduled_task_deliveries_channel_check CHECK (channel IN ('SMS', 'WEBHOOK'));
