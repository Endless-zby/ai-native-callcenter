// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
)

func TestMigrationSplitsCallChainMonitorOutOfScheduledTasks(t *testing.T) {
	ctx := context.Background()
	db := openScratch(t, scratchDB(t))
	gooseFor(t)
	if err := goose.UpToContext(ctx, db, "migrations", 72); err != nil {
		t.Fatalf("migrate to interim schema: %v", err)
	}
	availabilityID, monitorID, availabilityDeliveryID, monitorDeliveryID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	callID := uuid.New()
	scanAt := time.Date(2026, 12, 25, 4, 0, 0, 0, time.UTC)
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_tasks
		(id, name, queue_id, threshold_sec, is_enabled, channel, channels, recipients, status)
		VALUES ($1, 'Availability', $2, 60, false, 'SMS', ARRAY['SMS'], '{13800000000}', 'DISABLED')`,
		availabilityID, uuid.New()); err != nil {
		t.Fatalf("insert availability task: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_tasks
		(id, name, task_type, queue_id, threshold_sec, is_enabled, channel, channels, recipients,
		 status, dsh_notification, dsh_recipients, scan_interval_sec, last_checked_at, scan_cursor_at)
		VALUES ($1, 'Call chain', 'CALL_CHAIN_MONITOR', NULL, 0, true, 'SMS',
		        ARRAY['SMS', 'DSH_WORKBENCH'], '{13800138000}', 'ACTIVE',
		        '{"targetType":"USER","channelCode":"10190"}', '{2078974}', 300, $2, $2)`,
		monitorID, scanAt); err != nil {
		t.Fatalf("insert interim monitor task: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_task_deliveries
		(id, scheduled_task_id, channel, recipient, task_name, did_number, queue_name,
		 threshold_sec, is_test, status)
		VALUES ($1, $2, 'SMS', '13800000000', 'Availability', '95001', 'Front desk',
		        60, false, 'ACCEPTED')`, availabilityDeliveryID, availabilityID); err != nil {
		t.Fatalf("insert availability delivery: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_task_deliveries
		(id, scheduled_task_id, channel, recipient, task_name, did_number, queue_name,
		 threshold_sec, is_test, status, call_id, from_number, to_number,
		 anomaly_severity, anomaly_code, anomaly_title, anomaly_summary, anomaly_occurred_at)
		VALUES ($1, $2, 'SMS', '13800138000', 'Call chain', '', '', 0, false, 'ACCEPTED',
		        $3, '2123', '8003', 'ERROR', 'SIP_UPSTREAM_FAILURE', 'title', 'reason', $4)`,
		monitorDeliveryID, monitorID, callID, scanAt); err != nil {
		t.Fatalf("insert interim monitor delivery: %v", err)
	}

	if err := goose.UpToContext(ctx, db, "migrations", 73); err != nil {
		t.Fatalf("migrate independent monitor: %v", err)
	}
	var preserved bool
	if err := db.QueryRowContext(ctx, `SELECT name = 'Call chain' AND is_enabled AND status = 'ACTIVE'
			AND scan_interval_sec = 300 AND channels = ARRAY['SMS', 'DSH_WORKBENCH']
			AND sms_recipients = ARRAY['13800138000'] AND dsh_recipients = ARRAY['2078974']
			AND dsh_notification->>'targetType' = 'USER' AND dsh_notification->>'channelCode' = '10190'
			AND last_scanned_at = $2 AND scan_cursor_at = $2
		FROM call_chain_monitor_tasks WHERE id = $1`, monitorID, scanAt).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("migrated monitor = %t, %v", preserved, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT task_id = $2 AND call_id = $3 AND from_number = '2123'
			AND anomaly_code = 'SIP_UPSTREAM_FAILURE'
		FROM call_chain_monitor_deliveries WHERE id = $1`, monitorDeliveryID, monitorID, callID).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("migrated monitor delivery = %t, %v", preserved, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_tasks`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("queue tasks after split = %d, %v", count, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_task_deliveries`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("queue deliveries after split = %d, %v", count, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'scheduled_tasks'
		  AND column_name IN ('task_type', 'channels', 'scan_interval_sec', 'scan_cursor_at', 'dsh_recipients')`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("old task schema still has call-chain columns: %d, %v", count, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'scheduled_task_deliveries'
		  AND column_name IN ('call_id', 'from_number', 'anomaly_code', 'anomaly_occurred_at')`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("old delivery schema still has call-chain columns: %d, %v", count, err)
	}

	if err := goose.DownToContext(ctx, db, "migrations", 72); err != nil {
		t.Fatalf("roll back independent monitor: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('call_chain_monitor_tasks') IS NULL
		AND to_regclass('call_chain_monitor_deliveries') IS NULL`).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("monitor tables after rollback = %t, %v", preserved, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT task_type = 'CALL_CHAIN_MONITOR' AND threshold_sec = 0
			AND channels = ARRAY['SMS', 'DSH_WORKBENCH'] AND recipients = ARRAY['13800138000']
			AND dsh_recipients = ARRAY['2078974'] AND scan_interval_sec = 300
			AND last_checked_at IS NOT NULL AND scan_cursor_at IS NOT NULL
		FROM scheduled_tasks WHERE id = $1`, monitorID).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("restored interim monitor = %t, %v", preserved, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT scheduled_task_id = $2 AND call_id = $3
			AND anomaly_code = 'SIP_UPSTREAM_FAILURE'
		FROM scheduled_task_deliveries WHERE id = $1`, monitorDeliveryID, monitorID, callID).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("restored interim monitor delivery = %t, %v", preserved, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_task_deliveries`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("interim delivery count after rollback = %d, %v", count, err)
	}
	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		t.Fatalf("re-apply independent monitor: %v", err)
	}
}
