-- SPDX-License-Identifier: Apache-2.0

-- Keep the exact successful text-model request beside the validated answer.
-- Failed attempts intentionally leave this field empty.

-- +goose Up
ALTER TABLE callback_reconcile_jobs
    ADD COLUMN model_input jsonb;

COMMENT ON COLUMN callback_reconcile_jobs.model_input IS '成功补录时实际发送给文本模型的请求内容，不包含API密钥和Authorization请求头；失败任务为空';

-- +goose Down
ALTER TABLE callback_reconcile_jobs
    DROP COLUMN model_input;
