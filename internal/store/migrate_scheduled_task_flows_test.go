// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
)

func TestMigrationKeepsScheduledTaskHistoryWhenBindingItToABot(t *testing.T) {
	ctx := context.Background()
	db := openScratch(t, scratchDB(t))
	gooseFor(t)
	if err := goose.UpToContext(ctx, db, "migrations", 53); err != nil {
		t.Fatalf("migrate to legacy tasks: %v", err)
	}

	flowID, queueID, didID := uuid.New(), uuid.New(), uuid.New()
	legacyTaskID, orphanTaskID := uuid.New(), uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO flows (id, slug, name, draft_spec)
		VALUES ($1, 'legacy-flow', 'Legacy bot', '{}')`, flowID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO queues (id, name, ext_number)
		VALUES ($1, 'Legacy queue', '6001')`, queueID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO dids (id, number, flow_id, fallback_queue_id)
		VALUES ($1, '95001', $2, $3)`, didID, flowID, queueID); err != nil {
		t.Fatal(err)
	}
	for taskID, legacyDID := range map[uuid.UUID]uuid.UUID{legacyTaskID: didID, orphanTaskID: uuid.New()} {
		if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_tasks (
			id, name, did_id, queue_id, threshold_sec, channel, recipients, status,
			is_enabled, has_alerted, unavailable_since_at, last_checked_at)
			VALUES ($1, 'Legacy alert', $2, $3, 60, 'SMS', '{13800000000}', 'UNAVAILABLE',
			        true, true, now() - interval '1 minute', now())`, taskID, legacyDID, queueID); err != nil {
			t.Fatal(err)
		}
	}
	deliveryID := uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_task_deliveries (
		id, scheduled_task_id, channel, recipient, task_name, did_number, queue_name,
		threshold_sec, is_test, status)
		VALUES ($1, $2, 'SMS', '13800000000', 'Legacy alert', '95001', 'Legacy queue',
		        60, false, 'ACCEPTED')`, deliveryID, legacyTaskID); err != nil {
		t.Fatal(err)
	}

	if err := goose.UpToContext(ctx, db, "migrations", 54); err != nil {
		t.Fatalf("migrate task binding: %v", err)
	}
	var preserved bool
	if err := db.QueryRowContext(ctx, `SELECT did_id = $2 AND flow_id = $3 AND queue_ids = ARRAY[$4]::uuid[]
			AND has_alerted AND status = 'UNAVAILABLE' AND unavailable_since_at IS NOT NULL
		FROM scheduled_tasks WHERE id = $1`, legacyTaskID, didID, flowID, queueID).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("legacy alert preserved = %t, %v", preserved, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT flow_id IS NULL AND queue_ids = ARRAY[$2]::uuid[]
		FROM scheduled_tasks WHERE id = $1`, orphanTaskID, queueID).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("orphaned task preserved = %t, %v", preserved, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT scheduled_task_id = $2 AND status = 'ACCEPTED'
		FROM scheduled_task_deliveries WHERE id = $1`, deliveryID, legacyTaskID).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("notification history preserved = %t, %v", preserved, err)
	}

	botTaskID := uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_tasks (
		id, name, flow_id, queue_id, queue_ids, threshold_sec, channel, recipients, status)
		VALUES ($1, 'New task', $2, $3, ARRAY[$3]::uuid[], 60, 'SMS', '{13800000000}', 'UNKNOWN')`,
		botTaskID, flowID, queueID); err != nil {
		t.Fatal(err)
	}
	if err := goose.DownToContext(ctx, db, "migrations", 53); err != nil {
		t.Fatalf("restore legacy task binding: %v", err)
	}
	var restoredDID uuid.UUID
	if err := db.QueryRowContext(ctx, "SELECT did_id FROM scheduled_tasks WHERE id = $1", botTaskID).Scan(&restoredDID); err != nil || restoredDID != didID {
		t.Fatalf("restored DID = %v, %v; want %v", restoredDID, err, didID)
	}
}
