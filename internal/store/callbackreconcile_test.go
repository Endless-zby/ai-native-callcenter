// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

func TestCallbackReconciliationCreatesCallbacksAndFinishesAtomically(t *testing.T) {
	_, _, pool := workspaceStore(t)
	ledger := &LedgerStore{q: queries.New(pool), pool: pool}
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV7())
	if err := ledger.EnqueueCallbackReconcile(ctx, callID); err != nil {
		t.Fatal(err)
	}
	claim, ok, err := ledger.ClaimCallbackReconcile(ctx, "worker-a", time.Now().Add(time.Minute), 3)
	if err != nil || !ok || claim.CallID != callID {
		t.Fatalf("claim = %+v, %v, %v", claim, ok, err)
	}
	revisionID := uuid.Must(uuid.NewV7())
	created, err := ledger.CompleteCallbackReconcile(ctx, claim, CallbackReconcileResult{
		FlowRevisionID: revisionID, PromptVersion: "V1", Model: "m", ExpectedCount: 2,
		ExistingCount: 0, ModelInput: []byte(`{"messages":[{"role":"user","content":"request"}]}`),
		ModelOutput: []byte(`{"expectedCount":2}`), PhoneNumber: "13800138000",
		MissingMessages: []string{"送一双拖鞋", "送一双拖鞋", "送两瓶水"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(created) != 2 {
		t.Fatalf("created %d callbacks, want two distinct messages", len(created))
	}
	if _, err := ledger.CompleteCallbackReconcile(ctx, claim, CallbackReconcileResult{}); !errors.Is(err, ErrCallbackReconcileClaimLost) {
		t.Fatalf("repeat completion error = %v, want claim lost", err)
	}
	var status, input string
	var count int
	if err := pool.QueryRow(ctx, `SELECT status, created_count, model_input::text FROM callback_reconcile_jobs WHERE call_id=$1`, callID).
		Scan(&status, &count, &input); err != nil || status != "DONE" || count != 2 || input == "" {
		t.Fatalf("job = %s/%d input=%q, err %v", status, count, input, err)
	}
}
