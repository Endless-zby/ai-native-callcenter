-- SPDX-License-Identifier: Apache-2.0

-- name: ListScheduledTasks :many
SELECT * FROM scheduled_tasks ORDER BY name, id;

-- name: LockScheduledTask :one
SELECT * FROM scheduled_tasks WHERE id = $1 FOR UPDATE;

-- name: ScheduledTaskExists :one
SELECT EXISTS (SELECT 1 FROM scheduled_tasks WHERE id = $1);

-- name: InsertScheduledTask :one
INSERT INTO scheduled_tasks (id, name, task_type, did_id, queue_id, threshold_sec, is_enabled, "window",
                             channel, channels, recipients, status, flow_id, queue_ids, sms_content,
                             dsh_notification, dsh_recipients, scan_interval_sec, last_checked_at,
                             scan_cursor_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
RETURNING *;

-- name: UpdateScheduledTask :one
UPDATE scheduled_tasks
SET name = $2, task_type = $3, did_id = $4, queue_id = $5, threshold_sec = $6, is_enabled = $7,
    "window" = $8, channel = $9, channels = $10, recipients = $11, status = $12, revision = revision + 1,
    flow_id = $13, queue_ids = $14, sms_content = $15, dsh_notification = $16,
    dsh_recipients = $17, scan_interval_sec = $18, last_checked_at = $19, scan_cursor_at = $20,
    available_agent_count = NULL, unavailable_since_at = NULL, has_alerted = false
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

-- name: SetScheduledTaskScan :execrows
UPDATE scheduled_tasks
SET status = 'ACTIVE', last_checked_at = sqlc.arg(checked_at),
    scan_cursor_at = sqlc.arg(cursor_at)
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(revision)
  AND task_type = 'CALL_CHAIN_MONITOR' AND is_enabled;

-- name: InsertScheduledTaskDelivery :exec
INSERT INTO scheduled_task_deliveries (
    id, scheduled_task_id, channel, recipient, task_name, did_number, queue_name, threshold_sec,
    unavailable_since_at, is_test, created_at, updated_at, next_attempt_at, sms_content,
    dsh_notification, call_id, from_number, to_number, anomaly_severity, anomaly_code,
    anomaly_title, anomaly_summary, anomaly_occurred_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11, $11, $12, $13, $14, $15, $16,
        $17, $18, $19, $20, $21);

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
          task.is_enabled AND (
              (task.task_type = 'BOT_QUEUE_UNAVAILABLE'
                  AND task.id = ANY(sqlc.arg(alert_task_ids)::uuid[]) AND task.status = 'UNAVAILABLE'
                  AND pending.unavailable_since_at = task.unavailable_since_at
                  AND task.last_checked_at >= sqlc.arg(claimed_at) - interval '90 seconds'
                  AND cardinality(task.queue_ids) > 0
                  AND task.queue_ids = ARRAY(
                      SELECT DISTINCT queue.id
                      FROM dids AS did JOIN queues AS queue ON queue.id = did.fallback_queue_id
                      WHERE did.flow_id = task.flow_id AND did.is_enabled AND did.allow_inbound AND queue.is_enabled
                      ORDER BY queue.id
                  ))
              OR task.task_type = 'CALL_CHAIN_MONITOR'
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

-- name: ListCallChainAnomaliesForTask :many
SELECT s.call_id, s.from_number, s.to_number, a.code, a.severity, a.title, a.summary, a.occurred_at
FROM call_chain_summary AS s
JOIN call_chain_anomalies AS a ON a.call_id = s.call_id
WHERE s.updated_at > sqlc.arg(from_at) AND s.updated_at <= sqlc.arg(to_at)
  AND a.severity IN ('WARN', 'ERROR', 'CRITICAL')
  AND NOT EXISTS (
      SELECT 1 FROM scheduled_task_deliveries AS delivery
      WHERE delivery.scheduled_task_id = sqlc.arg(task_id)
        AND delivery.call_id = a.call_id
        AND delivery.anomaly_code = a.code
        AND delivery.anomaly_occurred_at = a.occurred_at
  )
ORDER BY s.updated_at, a.call_id, a.occurred_at, a.code, a.id;
