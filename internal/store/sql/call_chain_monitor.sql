-- SPDX-License-Identifier: Apache-2.0

-- name: ListCallChainMonitorTasks :many
SELECT * FROM call_chain_monitor_tasks ORDER BY name, id;

-- name: LockCallChainMonitorTask :one
SELECT * FROM call_chain_monitor_tasks WHERE id = $1 FOR UPDATE;

-- name: CallChainMonitorTaskExists :one
SELECT EXISTS (SELECT 1 FROM call_chain_monitor_tasks WHERE id = $1);

-- name: InsertCallChainMonitorTask :one
INSERT INTO call_chain_monitor_tasks (
    id, name, is_enabled, status, scan_interval_sec, channels, sms_recipients,
    dsh_recipients, dsh_notification, last_scanned_at, scan_cursor_at, anomaly_codes)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING *;

-- name: UpdateCallChainMonitorTask :one
UPDATE call_chain_monitor_tasks
SET name = $2, is_enabled = $3, status = $4, scan_interval_sec = $5,
    channels = $6, sms_recipients = $7, dsh_recipients = $8,
    dsh_notification = $9, last_scanned_at = $10, scan_cursor_at = $11,
    anomaly_codes = $12,
    revision = revision + 1, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: RenameCallChainMonitorTask :one
UPDATE call_chain_monitor_tasks
SET name = $2, revision = revision + 1, updated_at = now()
WHERE id = $1
RETURNING *;

-- name: DeleteCallChainMonitorTask :execrows
DELETE FROM call_chain_monitor_tasks WHERE id = $1;

-- name: SetCallChainMonitorTestAt :exec
UPDATE call_chain_monitor_tasks SET last_test_at = $2 WHERE id = $1;

-- name: SetCallChainMonitorScan :execrows
UPDATE call_chain_monitor_tasks
SET status = 'ACTIVE', last_scanned_at = sqlc.arg(scanned_at),
    scan_cursor_at = sqlc.arg(cursor_at), updated_at = now()
WHERE id = sqlc.arg(id) AND revision = sqlc.arg(revision) AND is_enabled;

-- name: InsertCallChainMonitorDelivery :exec
INSERT INTO call_chain_monitor_deliveries (
    id, task_id, channel, recipient, is_test, is_retry_cancelled, status, attempts,
    created_at, updated_at, next_attempt_at, provider_message_id, last_error,
    sms_content, dsh_notification, call_id, from_number, to_number, anomaly_severity,
    anomaly_code, anomaly_title, anomaly_summary, anomaly_occurred_at)
VALUES ($1, $2, $3, $4, $5, false, $6, 0, $7, $7, $7, '', '', $8, $9, $10, $11,
        $12, $13, $14, $15, $16, $17);

-- name: CancelPendingCallChainMonitorDeliveries :exec
UPDATE call_chain_monitor_deliveries
SET is_retry_cancelled = true,
    status = CASE WHEN status = 'PENDING' THEN 'CANCELLED' ELSE status END,
    updated_at = CASE WHEN status = 'PENDING' THEN now() ELSE updated_at END,
    last_error = CASE WHEN status = 'PENDING' THEN '' ELSE last_error END
WHERE task_id = $1 AND status IN ('PENDING', 'SENDING')
  AND NOT is_test AND NOT is_retry_cancelled;

-- name: ListCallChainMonitorDeliveries :many
SELECT * FROM call_chain_monitor_deliveries
WHERE task_id = $1
ORDER BY created_at DESC, id DESC
LIMIT 30;

-- name: ExpireCallChainMonitorDeliveries :exec
UPDATE call_chain_monitor_deliveries
SET status = 'UNKNOWN', updated_at = $1, last_error = 'SEND_INTERRUPTED'
WHERE status = 'SENDING' AND next_attempt_at <= $1;

-- name: ClaimCallChainMonitorDelivery :one
UPDATE call_chain_monitor_deliveries AS delivery
SET status = 'SENDING', attempts = delivery.attempts + 1,
    updated_at = sqlc.arg(claimed_at), next_attempt_at = sqlc.arg(lease_until)
WHERE delivery.id = (
    SELECT pending.id
    FROM call_chain_monitor_deliveries AS pending
    JOIN call_chain_monitor_tasks AS task ON task.id = pending.task_id
    WHERE pending.status = 'PENDING' AND pending.next_attempt_at <= sqlc.arg(claimed_at)
      AND (pending.is_test OR task.is_enabled)
    ORDER BY pending.next_attempt_at, pending.id
    LIMIT 1
    FOR UPDATE OF task, pending SKIP LOCKED
)
RETURNING delivery.*;

-- name: FinishCallChainMonitorDelivery :execrows
UPDATE call_chain_monitor_deliveries
SET status = CASE WHEN is_retry_cancelled AND sqlc.arg(status)::text = 'PENDING'
                  THEN 'CANCELLED' ELSE sqlc.arg(status)::text END,
    updated_at = sqlc.arg(updated_at), next_attempt_at = sqlc.arg(next_attempt_at),
    provider_message_id = sqlc.arg(provider_message_id), last_error = sqlc.arg(last_error)
WHERE id = sqlc.arg(id) AND attempts = sqlc.arg(attempts) AND status = 'SENDING';

-- name: ListCallChainMonitorAnomaliesForTask :many
SELECT s.call_id, s.from_number, s.to_number, a.code, a.severity, a.title, a.summary, a.occurred_at,
       COALESCE(s.started_at, a.occurred_at) AS call_started_at
FROM call_chain_summary AS s
JOIN call_chain_anomalies AS a ON a.call_id = s.call_id
WHERE s.updated_at > sqlc.arg(from_at) AND s.updated_at <= sqlc.arg(to_at)
  AND a.severity IN ('WARN', 'ERROR', 'CRITICAL')
  AND NOT EXISTS (
      SELECT 1 FROM call_chain_monitor_deliveries AS delivery
      WHERE delivery.task_id = sqlc.arg(task_id)
        AND delivery.call_id = a.call_id
        AND delivery.anomaly_code = a.code
        AND delivery.anomaly_occurred_at = a.occurred_at
  )
ORDER BY s.updated_at, a.call_id, a.occurred_at, a.code, a.id;
