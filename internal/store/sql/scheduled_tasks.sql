-- SPDX-License-Identifier: Apache-2.0

-- name: ListScheduledTasks :many
SELECT * FROM scheduled_tasks ORDER BY name, id;

-- name: LockScheduledTask :one
SELECT * FROM scheduled_tasks WHERE id = $1 FOR UPDATE;

-- name: ScheduledTaskExists :one
SELECT EXISTS (SELECT 1 FROM scheduled_tasks WHERE id = $1);

-- name: InsertScheduledTask :one
INSERT INTO scheduled_tasks (id, name, did_id, queue_id, threshold_sec, is_enabled, "window",
                             channel, recipients, status, flow_id, queue_ids, sms_content, dsh_notification)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING *;

-- name: UpdateScheduledTask :one
UPDATE scheduled_tasks
SET name = $2, did_id = $3, queue_id = $4, threshold_sec = $5, is_enabled = $6,
    "window" = $7, channel = $8, recipients = $9, status = $10, revision = revision + 1,
    flow_id = $11, queue_ids = $12, sms_content = $13, dsh_notification = $14,
    available_agent_count = NULL, unavailable_since_at = NULL, last_checked_at = NULL, has_alerted = false
WHERE id = $1
RETURNING *;

-- name: RenameScheduledTask :one
UPDATE scheduled_tasks SET name = $2, revision = revision + 1
WHERE id = $1
RETURNING *;

-- name: DeleteScheduledTask :execrows
DELETE FROM scheduled_tasks WHERE id = $1;

-- name: ObserveScheduledTask :execrows
UPDATE scheduled_tasks
SET status = $3, available_agent_count = $4, unavailable_since_at = $5,
    last_checked_at = $6, has_alerted = $7, queue_id = $8, queue_ids = $9
WHERE id = $1 AND revision = $2
  AND last_checked_at IS NOT DISTINCT FROM sqlc.narg(previous_checked_at)::timestamptz;

-- name: SetScheduledTaskTestAt :exec
UPDATE scheduled_tasks SET last_test_at = $2 WHERE id = $1;

-- name: InsertScheduledTaskDelivery :exec
INSERT INTO scheduled_task_deliveries (
    id, scheduled_task_id, channel, recipient, task_name, did_number, queue_name, threshold_sec,
    unavailable_since_at, is_test, created_at, updated_at, next_attempt_at, sms_content, dsh_notification)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11, $11, $12, $13);

-- name: CancelPendingScheduledTaskAlerts :exec
UPDATE scheduled_task_deliveries
SET is_retry_cancelled = true,
    status = CASE WHEN status = 'PENDING' THEN 'CANCELLED' ELSE status END,
    updated_at = CASE WHEN status = 'PENDING' THEN now() ELSE updated_at END,
    last_error = CASE WHEN status = 'PENDING' THEN '' ELSE last_error END
WHERE scheduled_task_id = $1 AND status IN ('PENDING', 'SENDING')
  AND NOT is_test AND NOT is_retry_cancelled;

-- name: ListScheduledTaskDeliveries :many
SELECT * FROM scheduled_task_deliveries
WHERE scheduled_task_id = $1
ORDER BY created_at DESC, id DESC
LIMIT 30;

-- An interrupted send may already have reached the gateway. Let the
-- operator see the uncertainty without repeating the message.
-- name: ExpireScheduledTaskDeliveries :exec
UPDATE scheduled_task_deliveries
SET status = 'UNKNOWN', updated_at = $1, last_error = 'SEND_INTERRUPTED'
WHERE status = 'SENDING' AND next_attempt_at <= $1;

-- name: ClaimScheduledTaskDelivery :one
UPDATE scheduled_task_deliveries AS delivery
SET status = 'SENDING', attempts = delivery.attempts + 1,
    updated_at = sqlc.arg(claimed_at), next_attempt_at = sqlc.arg(lease_until)
WHERE delivery.id = (
    SELECT pending.id FROM scheduled_task_deliveries AS pending
    JOIN scheduled_tasks AS task ON task.id = pending.scheduled_task_id
    WHERE pending.status = 'PENDING' AND pending.next_attempt_at <= sqlc.arg(claimed_at)
      AND (pending.is_test OR (
          task.id = ANY(sqlc.arg(alert_task_ids)::uuid[]) AND task.status = 'UNAVAILABLE'
          AND pending.unavailable_since_at = task.unavailable_since_at
          AND task.last_checked_at >= sqlc.arg(claimed_at) - interval '90 seconds'
          AND cardinality(task.queue_ids) > 0
          AND task.queue_ids = ARRAY(
              SELECT DISTINCT queue.id
              FROM dids AS did JOIN queues AS queue ON queue.id = did.fallback_queue_id
              WHERE did.flow_id = task.flow_id AND did.is_enabled AND did.allow_inbound AND queue.is_enabled
              ORDER BY queue.id
          )
      ))
    ORDER BY pending.next_attempt_at, pending.id
    LIMIT 1
    FOR UPDATE OF task, pending SKIP LOCKED
)
RETURNING delivery.*;

-- name: FinishScheduledTaskDelivery :execrows
UPDATE scheduled_task_deliveries
SET status = CASE WHEN is_retry_cancelled AND sqlc.arg(status)::text = 'PENDING'
                  THEN 'CANCELLED' ELSE sqlc.arg(status)::text END,
    updated_at = sqlc.arg(updated_at), next_attempt_at = sqlc.arg(next_attempt_at),
    provider_message_id = sqlc.arg(provider_message_id), last_error = sqlc.arg(last_error)
WHERE id = sqlc.arg(id) AND attempts = sqlc.arg(attempts) AND status = 'SENDING';
