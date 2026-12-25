-- SPDX-License-Identifier: Apache-2.0

-- name: GetServerUsageAlertConfig :one
SELECT * FROM server_usage_alert_config WHERE id = 1;

-- name: LockServerUsageAlertConfig :one
SELECT * FROM server_usage_alert_config WHERE id = 1 FOR UPDATE;

-- name: UpdateServerUsageAlertConfig :one
UPDATE server_usage_alert_config
SET is_enabled = $1, cpu_threshold_pct = $2, memory_threshold_pct = $3,
    disk_threshold_pct = $4, channels = $5, sms_recipients = $6,
    dsh_recipients = $7, dsh_notification = $8,
    breached_metrics = '{}'::text[], revision = revision + 1, updated_at = now()
WHERE id = 1
RETURNING *;

-- name: SetServerUsageAlertBreached :execrows
UPDATE server_usage_alert_config
SET breached_metrics = sqlc.arg(breached_metrics)::text[], updated_at = now()
WHERE id = 1 AND revision = sqlc.arg(revision);

-- name: SetServerUsageAlertTestAt :exec
UPDATE server_usage_alert_config SET last_test_at = $1 WHERE id = 1;

-- name: InsertServerUsageAlertDelivery :exec
INSERT INTO server_usage_alert_deliveries (
    id, channel, recipient, is_test, is_retry_cancelled, status, attempts,
    created_at, updated_at, next_attempt_at, provider_message_id, last_error,
    sms_content, dsh_notification, metric, usage_pct, threshold_pct, sampled_at)
VALUES ($1, $2, $3, $4, false, $5, 0, $6, $6, $6, '', '', $7, $8, $9, $10, $11, $12);

-- name: CancelPendingServerUsageAlertDeliveries :exec
UPDATE server_usage_alert_deliveries
SET is_retry_cancelled = true,
    status = CASE WHEN status = 'PENDING' THEN 'CANCELLED' ELSE status END,
    updated_at = CASE WHEN status = 'PENDING' THEN now() ELSE updated_at END,
    last_error = CASE WHEN status = 'PENDING' THEN '' ELSE last_error END
WHERE status IN ('PENDING', 'SENDING') AND NOT is_test AND NOT is_retry_cancelled;

-- name: ListServerUsageAlertDeliveries :many
SELECT * FROM server_usage_alert_deliveries
ORDER BY created_at DESC, id DESC
LIMIT 30;

-- name: ExpireServerUsageAlertDeliveries :exec
UPDATE server_usage_alert_deliveries
SET status = 'UNKNOWN', updated_at = $1, last_error = 'SEND_INTERRUPTED'
WHERE status = 'SENDING' AND next_attempt_at <= $1;

-- name: ClaimServerUsageAlertDelivery :one
UPDATE server_usage_alert_deliveries AS delivery
SET status = 'SENDING', attempts = delivery.attempts + 1,
    updated_at = sqlc.arg(claimed_at), next_attempt_at = sqlc.arg(lease_until)
WHERE delivery.id = (
    SELECT pending.id
    FROM server_usage_alert_deliveries AS pending
    JOIN server_usage_alert_config AS config ON config.id = 1
    WHERE pending.status = 'PENDING' AND pending.next_attempt_at <= sqlc.arg(claimed_at)
      AND (pending.is_test OR config.is_enabled)
    ORDER BY pending.next_attempt_at, pending.id
    LIMIT 1
    FOR UPDATE OF config, pending SKIP LOCKED
)
RETURNING delivery.*;

-- name: FinishServerUsageAlertDelivery :execrows
UPDATE server_usage_alert_deliveries
SET status = CASE WHEN is_retry_cancelled AND sqlc.arg(status)::text = 'PENDING'
                  THEN 'CANCELLED' ELSE sqlc.arg(status)::text END,
    updated_at = sqlc.arg(updated_at), next_attempt_at = sqlc.arg(next_attempt_at),
    provider_message_id = sqlc.arg(provider_message_id), last_error = sqlc.arg(last_error)
WHERE id = sqlc.arg(id) AND attempts = sqlc.arg(attempts) AND status = 'SENDING';
