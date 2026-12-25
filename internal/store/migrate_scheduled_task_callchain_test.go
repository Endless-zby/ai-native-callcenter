// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
)

func TestMigrationAddsCallChainScheduledTaskFieldsWithoutRewritingLegacyTasks(t *testing.T) {
	ctx := context.Background()
	db := openScratch(t, scratchDB(t))
	gooseFor(t)
	if err := goose.UpToContext(ctx, db, "migrations", 71); err != nil {
		t.Fatalf("migrate before call-chain tasks: %v", err)
	}
	legacyID, callChainID := uuid.New(), uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_tasks
		(id, name, queue_id, threshold_sec, channel, recipients, status)
		VALUES ($1, 'Legacy task', $2, 60, 'SMS', '{13800138000}', 'DISABLED')`,
		legacyID, uuid.New()); err != nil {
		t.Fatalf("insert legacy task: %v", err)
	}

	if err := goose.UpToContext(ctx, db, "migrations", 72); err != nil {
		t.Fatalf("migrate call-chain task fields: %v", err)
	}
	var preserved bool
	if err := db.QueryRowContext(ctx, `SELECT task_type = 'BOT_QUEUE_UNAVAILABLE' AND channels = ARRAY['SMS']
			AND scan_interval_sec IS NULL AND scan_cursor_at IS NULL AND cardinality(dsh_recipients) = 0
		FROM scheduled_tasks WHERE id = $1`, legacyID).Scan(&preserved); err != nil || !preserved {
		t.Fatalf("legacy task after migration = %t, %v", preserved, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_tasks
		(id, name, task_type, queue_id, threshold_sec, channel, channels, recipients,
		 dsh_recipients, status, scan_interval_sec, is_enabled)
		VALUES ($1, 'Call chain', 'CALL_CHAIN_MONITOR', NULL, 0, 'SMS',
		        ARRAY['SMS', 'DSH_WORKBENCH'], '{13800138000}', '{2078974}',
		        'ACTIVE', 60, true)`, callChainID); err != nil {
		t.Fatalf("insert call-chain task: %v", err)
	}

	if err := goose.DownToContext(ctx, db, "migrations", 71); err != nil {
		t.Fatalf("roll back call-chain task fields: %v", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_tasks WHERE id = $1`, callChainID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("call-chain task after rollback = %d, %v", count, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_tasks WHERE id = $1`, legacyID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("legacy task after rollback = %d, %v", count, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_tasks
		(id, name, queue_id, threshold_sec, channel, recipients, status)
		VALUES ($1, 'Post rollback task', $2, 60, 'SMS', '{13800138000}', 'DISABLED')`,
		uuid.New(), uuid.New()); err != nil {
		t.Fatalf("legacy schema after rollback: %v", err)
	}
	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		t.Fatalf("re-apply call-chain task fields: %v", err)
	}
}
