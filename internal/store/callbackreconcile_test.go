// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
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

func TestCallbackReconciliationRecordsEveryAttempt(t *testing.T) {
	_, _, pool := workspaceStore(t)
	ledger := &LedgerStore{q: queries.New(pool), pool: pool}
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV7())
	if err := ledger.EnqueueCallbackReconcile(ctx, callID); err != nil {
		t.Fatal(err)
	}

	started := time.Now().UTC().Truncate(time.Microsecond)
	firstInput := []byte(`{"model":"m","messages":[{"role":"user","content":"first"}]}`)
	firstRaw := `{"missingCallbacks":[{"message":"2人足疗"}]}`
	if err := ledger.RecordCallbackReconcileAttempt(ctx, CallbackReconcileAttempt{
		CallID: callID, Attempt: 1, Status: "FAILED", WorkerID: "worker-a",
		StartedAt: started, CompletedAt: started.Add(time.Second),
		ModelInput: firstInput, RawOutput: &firstRaw,
		Error: `callback message contains unsupported number "2"`,
	}); err != nil {
		t.Fatal(err)
	}
	secondInput := []byte(`{"model":"m","messages":[{"role":"user","content":"second"}]}`)
	secondRaw := `{"missingCallbacks":[]}`
	if err := ledger.RecordCallbackReconcileAttempt(ctx, CallbackReconcileAttempt{
		CallID: callID, Attempt: 2, Status: "DONE", WorkerID: "worker-b",
		StartedAt: started.Add(2 * time.Second), CompletedAt: started.Add(3 * time.Second),
		ModelInput: secondInput, RawOutput: &secondRaw,
	}); err != nil {
		t.Fatal(err)
	}

	job, err := ledger.GetCallbackReconciliation(ctx, callID)
	if err != nil {
		t.Fatal(err)
	}
	if len(job.ModelAttempts) != 2 {
		t.Fatalf("recorded %d attempts, want 2", len(job.ModelAttempts))
	}
	first, second := job.ModelAttempts[0], job.ModelAttempts[1]
	if first.Attempt != 1 || first.Status != "FAILED" || first.WorkerID != "worker-a" {
		t.Fatalf("first attempt identity = %+v", first)
	}
	if first.Error != `callback message contains unsupported number "2"` {
		t.Fatalf("first attempt error = %q", first.Error)
	}
	if first.RawOutput == nil || *first.RawOutput != firstRaw {
		t.Fatalf("first attempt raw output = %v, want %q", first.RawOutput, firstRaw)
	}
	if !first.CompletedAt.Equal(started.Add(time.Second)) {
		t.Fatalf("first attempt completedAt = %s, want %s", first.CompletedAt, started.Add(time.Second))
	}
	var input map[string]any
	if err := json.Unmarshal(first.ModelInput, &input); err != nil || input["model"] != "m" {
		t.Fatalf("first input = %s, err %v", first.ModelInput, err)
	}
	if second.Attempt != 2 || second.Status != "DONE" || second.Error != "" ||
		second.RawOutput == nil || *second.RawOutput != secondRaw {
		t.Fatalf("second attempt = %+v", second)
	}
}
