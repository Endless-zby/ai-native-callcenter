-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
ALTER TABLE scheduled_tasks
    ADD COLUMN sms_content text NOT NULL DEFAULT '' CHECK (char_length(sms_content) <= 300);

ALTER TABLE scheduled_task_deliveries
    ADD COLUMN sms_content text NOT NULL DEFAULT '' CHECK (char_length(sms_content) <= 300);

-- +goose Down
ALTER TABLE scheduled_task_deliveries DROP COLUMN sms_content;
ALTER TABLE scheduled_tasks DROP COLUMN sms_content;
