// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
)

func TestMigrationReclassifiesNamedRuntimeWarnings(t *testing.T) {
	dsn := scratchDB(t)
	db := openScratch(t, dsn)
	gooseFor(t)
	ctx := context.Background()

	if err := goose.UpToContext(ctx, db, "migrations", 69); err != nil {
		t.Fatalf("migrating to 69 failed: %v", err)
	}
	callID := uuid.Must(uuid.NewV7())
	if _, err := db.ExecContext(ctx, `INSERT INTO call_chain_events
		(call_id, event_key, occurred_at, stage, event_code, source, actor,
		 source_role, target_role, transport, status, attributes)
		VALUES
		($1, 'migration:audio', now(), 'CALL', 'AICC_WARNING', 'AICC', 'AICC',
		 'AICC', 'CALL', 'INTERNAL', 'WARN',
		 '{"message":"dropped model audio: the send queue is full"}'::jsonb),
		($1, 'migration:stamp', now(), 'CALL', 'AICC_WARNING', 'AICC', 'AICC',
		 'AICC', 'CALL', 'INTERNAL', 'WARN',
		 '{"message":"could not stamp the caller''s channel"}'::jsonb),
		($1, 'migration:other', now(), 'CALL', 'AICC_WARNING', 'AICC', 'AICC',
		 'AICC', 'CALL', 'INTERNAL', 'WARN', '{"message":"other warning"}'::jsonb)`,
		callID); err != nil {
		t.Fatalf("seed events: %v", err)
	}

	if err := goose.UpToContext(ctx, db, "migrations", 70); err != nil {
		t.Fatalf("migrating a database that holds named runtime warnings failed: %v", err)
	}
	check := func(eventKey, wantCode, wantStage, wantSourceRole, wantTargetRole,
		wantTransport, wantStatus string) {
		t.Helper()
		var code, stage, sourceRole, targetRole, transport, status string
		if err := db.QueryRowContext(ctx, `SELECT event_code, stage, source_role, target_role,
			transport, status FROM call_chain_events WHERE event_key = $1`, eventKey).
			Scan(&code, &stage, &sourceRole, &targetRole, &transport, &status); err != nil {
			t.Fatal(err)
		}
		if code != wantCode || stage != wantStage || sourceRole != wantSourceRole ||
			targetRole != wantTargetRole || transport != wantTransport || status != wantStatus {
			t.Fatalf("%s = %s/%s/%s/%s/%s/%s, want %s/%s/%s/%s/%s/%s",
				eventKey, code, stage, sourceRole, targetRole, transport, status,
				wantCode, wantStage, wantSourceRole, wantTargetRole, wantTransport, wantStatus)
		}
	}
	check("migration:audio", "MODEL_AUDIO_DROPPED", "MEDIA", "AI_UAS", "CALLER", "RTP", "DROPPED")
	check("migration:stamp", "SERVICE_RESTART_CALL_INTERRUPTED", "CALL", "AICC", "FS", "ESL", "FAILED")
	check("migration:other", "AICC_WARNING", "CALL", "AICC", "CALL", "INTERNAL", "WARN")

	if err := goose.DownToContext(ctx, db, "migrations", 69); err != nil {
		t.Fatalf("rolling 00070 back failed: %v", err)
	}
	check("migration:audio", "AICC_WARNING", "CALL", "AICC", "CALL", "INTERNAL", "WARN")
	check("migration:stamp", "AICC_WARNING", "CALL", "AICC", "CALL", "INTERNAL", "WARN")

	if err := goose.UpToContext(ctx, db, "migrations", 70); err != nil {
		t.Fatalf("re-applying 00070 failed: %v", err)
	}
	check("migration:audio", "MODEL_AUDIO_DROPPED", "MEDIA", "AI_UAS", "CALLER", "RTP", "DROPPED")
}
