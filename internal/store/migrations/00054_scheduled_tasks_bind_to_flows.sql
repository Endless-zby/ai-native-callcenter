-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
ALTER TABLE scheduled_tasks
    ADD COLUMN flow_id uuid,
    ADD COLUMN queue_ids uuid[] NOT NULL DEFAULT '{}',
    ALTER COLUMN did_id DROP NOT NULL;

UPDATE scheduled_tasks AS task
SET flow_id = (SELECT did.flow_id FROM dids AS did WHERE did.id = task.did_id),
    queue_ids = ARRAY[task.queue_id];

-- +goose Down
UPDATE scheduled_tasks AS task
SET did_id = coalesce((
    SELECT did.id
    FROM dids AS did
    WHERE did.flow_id = task.flow_id
    ORDER BY (did.fallback_queue_id = task.queue_id) DESC NULLS LAST,
             (did.is_enabled AND did.allow_inbound) DESC, did.id
    LIMIT 1
), '00000000-0000-0000-0000-000000000000'::uuid)
WHERE task.did_id IS NULL;

ALTER TABLE scheduled_tasks
    ALTER COLUMN did_id SET NOT NULL,
    DROP COLUMN queue_ids,
    DROP COLUMN flow_id;
