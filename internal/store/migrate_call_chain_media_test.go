// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
)

func TestMigrationReclassifiesMediaNeverStartedEvents(t *testing.T) {
	dsn := scratchDB(t)
	db := openScratch(t, dsn)
	gooseFor(t)
	ctx := context.Background()

	if err := goose.UpToContext(ctx, db, "migrations", 68); err != nil {
		t.Fatalf("migrating to 68 failed: %v", err)
	}
	callID := uuid.Must(uuid.NewV7())
	if _, err := db.ExecContext(ctx, `INSERT INTO call_chain_events
		(call_id, event_key, occurred_at, stage, event_code, source, actor,
		 source_role, target_role, transport, status, attributes)
		VALUES
		($1, 'migration:media', now(), 'CALL', 'AICC_WARNING', 'AICC', 'AICC',
		 'AICC', 'CALL', 'INTERNAL', 'WARN', '{"message":"media never started"}'::jsonb),
		($1, 'migration:other', now(), 'CALL', 'AICC_WARNING', 'AICC', 'AICC',
		 'AICC', 'CALL', 'INTERNAL', 'WARN', '{"message":"other warning"}'::jsonb)`,
		callID); err != nil {
		t.Fatalf("seed events: %v", err)
	}

	if err := goose.UpToContext(ctx, db, "migrations", 69); err != nil {
		t.Fatalf("migrating a database that holds media-never-started events failed: %v", err)
	}
	check := func(mediaCode, otherCode, mediaStage, mediaTransport, mediaStatus string) {
		t.Helper()
		var code, stage, transport, status string
		if err := db.QueryRowContext(ctx, `SELECT event_code, stage, transport, status
			FROM call_chain_events WHERE event_key = 'migration:media'`).
			Scan(&code, &stage, &transport, &status); err != nil {
			t.Fatal(err)
		}
		if code != mediaCode || stage != mediaStage || transport != mediaTransport || status != mediaStatus {
			t.Fatalf("media event = %s/%s/%s/%s, want %s/%s/%s/%s",
				code, stage, transport, status, mediaCode, mediaStage, mediaTransport, mediaStatus)
		}
		if err := db.QueryRowContext(ctx, `SELECT event_code
			FROM call_chain_events WHERE event_key = 'migration:other'`).Scan(&code); err != nil {
			t.Fatal(err)
		}
		if code != otherCode {
			t.Fatalf("other event code = %s, want %s", code, otherCode)
		}
	}
	check("MEDIA_NEVER_STARTED", "AICC_WARNING", "MEDIA", "RTP", "NO_AUDIO")

	if err := goose.DownToContext(ctx, db, "migrations", 68); err != nil {
		t.Fatalf("rolling 00069 back failed: %v", err)
	}
	check("AICC_WARNING", "AICC_WARNING", "CALL", "INTERNAL", "WARN")

	if err := goose.UpToContext(ctx, db, "migrations", 69); err != nil {
		t.Fatalf("re-applying 00069 failed: %v", err)
	}
	check("MEDIA_NEVER_STARTED", "AICC_WARNING", "MEDIA", "RTP", "NO_AUDIO")
}
