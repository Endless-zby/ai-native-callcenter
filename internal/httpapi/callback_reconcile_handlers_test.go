// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

func TestCallbackReconciliationAPIShapes(t *testing.T) {
	callID := uuid.MustParse("0199f3a2-7c41-7d22-9b1e-000000000001")
	callbackID := uuid.MustParse("0199f3a2-7c41-7d22-9b1e-000000000002")
	now := time.Date(2026, 12, 8, 11, 40, 51, 0, time.UTC)
	rawOutput := `{"missingCallbacks":[{"message":"2人足疗"}]}`
	row := store.CallbackReconciliation{
		CallID:             callID,
		Status:             "DONE",
		Attempts:           2,
		NextAttemptAt:      now,
		PromptVersion:      "callback-reconcile-v1",
		Model:              "qwen-plus",
		ExpectedCount:      2,
		ExistingCount:      1,
		CreatedCount:       1,
		CreatedCallbackIDs: []uuid.UUID{callbackID},
		ModelInput:         map[string]any{"model": "qwen-plus"},
		ModelOutput:        map[string]any{"expectedCount": float64(2)},
		CreatedAt:          now,
		CompletedAt:        &now,
		ModelAttempts: []store.CallbackReconcileAttempt{{
			CallID: callID, Attempt: 1, Status: "FAILED", WorkerID: "worker-a",
			StartedAt: now, CompletedAt: now, ModelInput: []byte(`{"model":"qwen-plus"}`),
			RawOutput: &rawOutput, Error: `callback message contains unsupported number "2"`,
		}},
	}

	summary := callbackReconciliationSummaryOf(row)
	if summary.CallID != callID || summary.Status != "DONE" || summary.CreatedCount != 1 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	detail := callbackReconciliationDetailOf(row)
	if detail.ModelInput == nil || detail.ModelOutput == nil || detail.CompletedAt == nil || len(detail.CreatedCallbackIDs) != 1 {
		t.Fatalf("detail lost stored fields: %+v", detail)
	}
	if len(detail.ModelAttempts) != 1 || detail.ModelAttempts[0].ModelInput == nil ||
		detail.ModelAttempts[0].RawOutput == nil || *detail.ModelAttempts[0].RawOutput != rawOutput ||
		detail.ModelAttempts[0].Error != `callback message contains unsupported number "2"` ||
		detail.ModelAttempts[0].Status != "FAILED" {
		t.Fatalf("detail lost model attempts: %+v", detail.ModelAttempts)
	}
}

func TestCallbackReconciliationRejectsAnInvertedTimeRange(t *testing.T) {
	from := time.Date(2026, 12, 8, 11, 40, 0, 0, time.UTC)
	to := from.Add(-time.Minute)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/callback-reconciliations", nil)

	new(Server).ListCallbackReconciliations(w, r, api.ListCallbackReconciliationsParams{From: &from, To: &to})
	if w.Code != 400 {
		t.Fatalf("status = %d, want 400; body = %s", w.Code, w.Body.String())
	}
}
