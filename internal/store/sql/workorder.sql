-- SPDX-License-Identifier: Apache-2.0

-- name: EnqueueWorkOrderGeneration :exec
INSERT INTO work_order_generation_jobs (call_id)
VALUES ($1)
ON CONFLICT (call_id) DO NOTHING;

-- name: EnqueueMissingWorkOrderGenerations :execrows
INSERT INTO work_order_generation_jobs (call_id)
SELECT c.call_id
FROM callbacks c
JOIN cdrs d ON d.call_id = c.call_id
WHERE c.call_id IS NOT NULL
  AND d.ended_at IS NOT NULL
  AND btrim(c.message) <> ''
  AND NOT EXISTS (
      SELECT 1 FROM callback_reconcile_jobs r
      WHERE r.call_id = c.call_id AND r.status IN ('PENDING', 'RUNNING', 'RETRY')
  )
  AND (
      d.flow_id IS NULL
      OR d.bot_sec = 0
      OR EXISTS (
          SELECT 1 FROM callback_reconcile_jobs r
          WHERE r.call_id = c.call_id AND r.status IN ('DONE', 'FAILED')
      )
  )
GROUP BY c.call_id
ON CONFLICT (call_id) DO NOTHING;

-- name: ClaimWorkOrderGeneration :one
WITH candidate AS (
    SELECT call_id
    FROM work_order_generation_jobs
    WHERE ((status IN ('PENDING', 'RETRY') AND next_attempt_at <= now())
        OR (status = 'RUNNING' AND lease_until <= now()))
      AND work_order_generation_jobs.attempts < sqlc.arg('max_attempts')
    ORDER BY work_order_generation_jobs.next_attempt_at, work_order_generation_jobs.created_at
    FOR UPDATE SKIP LOCKED
    LIMIT 1
)
UPDATE work_order_generation_jobs AS j
SET status = 'RUNNING', attempts = j.attempts + 1,
    worker_id = sqlc.arg('worker_id'), claim_token = sqlc.arg('claim_token'),
    started_at = now(), lease_until = sqlc.arg('lease_until'), last_error = ''
FROM candidate
WHERE j.call_id = candidate.call_id
RETURNING j.*;

-- name: FailExhaustedWorkOrderGenerations :execrows
UPDATE work_order_generation_jobs
SET status = 'FAILED', worker_id = '', claim_token = NULL, lease_until = NULL,
    last_error = 'the last worker disappeared after the final allowed attempt',
    completed_at = now()
WHERE status = 'RUNNING' AND lease_until <= now()
  AND attempts >= sqlc.arg('max_attempts');

-- name: LockWorkOrderGeneration :one
SELECT *
FROM work_order_generation_jobs
WHERE call_id = $1
FOR UPDATE;

-- name: FinishWorkOrderGeneration :execrows
UPDATE work_order_generation_jobs
SET status = 'DONE', worker_id = '', claim_token = NULL, lease_until = NULL,
    prompt_version = sqlc.arg('prompt_version'), model = sqlc.arg('model'),
    last_error = '', completed_at = now()
WHERE call_id = sqlc.arg('call_id') AND status = 'RUNNING'
  AND claim_token = sqlc.arg('claim_token');

-- name: FailWorkOrderGeneration :execrows
UPDATE work_order_generation_jobs
SET status = sqlc.arg('status')::varchar(16), worker_id = '', claim_token = NULL,
    lease_until = NULL, next_attempt_at = sqlc.arg('next_attempt_at'),
    last_error = sqlc.arg('last_error'),
    completed_at = CASE WHEN sqlc.arg('status')::varchar(16) = 'FAILED'
                        THEN now() ELSE NULL END
WHERE call_id = sqlc.arg('call_id') AND status = 'RUNNING'
  AND claim_token = sqlc.arg('claim_token');

-- name: SetWorkOrderGenerationTaskStatus :execrows
UPDATE work_order_generation_jobs
SET task_status = sqlc.arg('task_status')
WHERE call_id = sqlc.arg('call_id');

-- name: SetWorkOrdersTaskStatusByCall :execrows
UPDATE work_orders
SET task_status = sqlc.arg('task_status')
WHERE call_id = sqlc.arg('call_id');

-- name: InsertWorkOrder :exec
INSERT INTO work_orders (
    id, call_id, platform_id, queue_id, phone_number, message, category, task_status,
    robot_delivery_status
) VALUES (
    sqlc.arg('id'), sqlc.arg('call_id'), sqlc.narg('platform_id'), sqlc.narg('queue_id'),
    sqlc.arg('phone_number'), sqlc.arg('message'), sqlc.arg('category'),
    sqlc.arg('task_status'), sqlc.narg('robot_delivery_status')
);

-- name: GetRobotDeliveryStatusForCall :one
SELECT status
FROM hotel_delivery_orders
WHERE call_id = $1
FOR UPDATE;

-- name: LockWorkOrderRobotSync :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg('call_id')::text, 0));

-- name: ListWorkOrders :many
SELECT *
FROM work_orders
WHERE (sqlc.arg('category')::text = '' OR category = sqlc.arg('category'))
  AND (sqlc.arg('task_status')::text = '' OR task_status = sqlc.arg('task_status'))
  AND (sqlc.narg('call_id')::uuid IS NULL OR call_id = sqlc.narg('call_id'))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg('page_limit') OFFSET sqlc.arg('page_offset');

-- name: GetWorkOrderByID :one
SELECT *
FROM work_orders
WHERE id = $1;

-- name: ListWorkOrderMessagesForCall :many
SELECT message
FROM work_orders
WHERE call_id = $1
ORDER BY created_at, id;

-- name: ListDeliveryWorkOrderMessagesForCall :many
SELECT message
FROM work_orders
WHERE call_id = $1 AND category = 'DELIVERY'
ORDER BY created_at, id;

-- name: CountWorkOrders :one
SELECT count(*)
FROM work_orders
WHERE (sqlc.arg('category')::text = '' OR category = sqlc.arg('category'))
  AND (sqlc.arg('task_status')::text = '' OR task_status = sqlc.arg('task_status'))
  AND (sqlc.narg('call_id')::uuid IS NULL OR call_id = sqlc.narg('call_id'));
