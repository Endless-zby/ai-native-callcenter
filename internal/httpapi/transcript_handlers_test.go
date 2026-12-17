// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

func TestReadingAFinishedCallTranscript(t *testing.T) {
	fixture := newFixture(t)
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV7())
	if _, err := fixture.st.Pool.Exec(ctx,
		`INSERT INTO cdrs (call_id, call_type, from_number, to_number, started_at, ended_at, status, agent_ids)
		 VALUES ($1, 'INBOUND', '1', '95001', now() - interval '1 minute', now(), 'ANSWERED', ARRAY[$2]::uuid[])`,
		callID, fixture.agent.agentID); err != nil {
		t.Fatal(err)
	}
	if err := fixture.st.Ledger().InsertTranscriptLine(ctx, callID, store.TranscriptLine{
		Seq: 1, OccurredAt: time.Now().Add(-time.Second), Speaker: "CUSTOMER",
		Kind: store.TranscriptKindText, Content: map[string]any{"text": "hello"},
	}); err != nil {
		t.Fatal(err)
	}
	path := "/calls/" + callID.String() + "/transcript"
	for _, tc := range []struct {
		name, cookie string
	}{
		{name: "participant", cookie: fixture.agent.cookie},
		{name: "supervisor", cookie: fixture.seedSupervisor("supervisor", 1020)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := fixture.in(t).do(call{method: http.MethodGet, path: path, cookie: tc.cookie})
			if got.status != http.StatusOK {
				t.Fatalf("status %d (%s), want 200", got.status, got.code)
			}
			var body api.CallTranscript
			if err := json.Unmarshal(got.body, &body); err != nil {
				t.Fatal(err)
			}
			if body.IsLive || body.State != api.TranscriptionStateENDED || body.NextSinceSeq != 1 ||
				len(body.Items) != 1 || body.Items[0].Content["text"] != "hello" {
				t.Errorf("transcript = %+v", body)
			}
		})
	}
	if got := fixture.do(call{method: http.MethodGet, path: path, cookie: fixture.other.cookie}); got.status != http.StatusForbidden || got.code != string(CodeNotCallParty) {
		t.Errorf("colleague: status %d (%s), want 403 NOT_CALL_PARTY", got.status, got.code)
	}
}
