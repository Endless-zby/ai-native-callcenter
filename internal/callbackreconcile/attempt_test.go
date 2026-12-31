// SPDX-License-Identifier: Apache-2.0

package callbackreconcile

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/catalog"
	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

type attemptLedger struct {
	Ledger
	cdr       store.CDR
	lines     []store.TranscriptLine
	attempts  []store.CallbackReconcileAttempt
	completed int
}

func (l *attemptLedger) GetCDR(context.Context, uuid.UUID) (store.CDR, error) {
	return l.cdr, nil
}

func (l *attemptLedger) ListTranscript(context.Context, uuid.UUID) ([]store.TranscriptLine, error) {
	return l.lines, nil
}

func (l *attemptLedger) ListCallbacks(context.Context, string, *uuid.UUID, int, int) ([]store.Callback, int64, error) {
	return []store.Callback{}, 0, nil
}

func (l *attemptLedger) PinCallbackReconcileFlow(context.Context, store.CallbackReconcileClaim,
	uuid.UUID, string, string) error {
	return nil
}

func (l *attemptLedger) CompleteCallbackReconcile(context.Context, store.CallbackReconcileClaim,
	store.CallbackReconcileResult) ([]store.Callback, error) {
	l.completed++
	return nil, nil
}

func (l *attemptLedger) RecordCallbackReconcileAttempt(_ context.Context, attempt store.CallbackReconcileAttempt) error {
	l.attempts = append(l.attempts, attempt)
	return nil
}

type attemptFlows struct {
	revisionID uuid.UUID
}

func (f attemptFlows) Summary(context.Context, uuid.UUID) (store.FlowSummary, error) {
	return store.FlowSummary{PublishedRevisionID: &f.revisionID}, nil
}

func (f attemptFlows) Revision(context.Context, uuid.UUID, uuid.UUID) (store.FlowRevision, error) {
	return store.FlowRevision{
		FlowRevisionSummary: store.FlowRevisionSummary{ID: f.revisionID},
		Spec:                []byte(`{"nodes":{"x":{"instruction":{"zh":"【可送物品】\n矿泉水"}}}}`),
	}, nil
}

type attemptNumbers struct{}

func (attemptNumbers) DIDs(context.Context) ([]catalog.DID, error) { return []catalog.DID{}, nil }

type attemptAccounts struct {
	account modelconfig.Account
}

func (a attemptAccounts) FirstEnabledAccount(context.Context, string) (modelconfig.Account, error) {
	return a.account, nil
}

func TestReconcileKeepsEveryAttemptInputRawOutputAndError(t *testing.T) {
	const firstAnswer = `{"expectedCount":1,"missingCallbacks":[{"message":"2瓶矿泉水","evidenceSeqs":[1],"policyEvidence":"矿泉水"}]}`
	const secondAnswer = `{"expectedCount":1,"missingCallbacks":[{"message":"两瓶矿泉水","evidenceSeqs":[1],"policyEvidence":"矿泉水"}]}`
	modelCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		modelCalls++
		content := secondAnswer
		if modelCalls == 1 {
			content = firstAnswer
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": content}}},
		})
	}))
	defer srv.Close()

	flowID, revisionID, callID := uuid.New(), uuid.New(), uuid.New()
	ledger := &attemptLedger{
		cdr: store.CDR{
			CallID: callID, CallType: "INBOUND", FromNumber: "913", DID: "8003",
			Status: store.CDRStatusAnswered, FlowID: &flowID, BotSec: 10,
		},
		lines: []store.TranscriptLine{{
			Seq: 1, Speaker: store.SpeakerCustomer, Kind: store.TranscriptKindText,
			Content: map[string]any{"text": "帮我送两瓶矿泉水"},
		}},
	}
	svc := New(
		ledger,
		attemptFlows{revisionID: revisionID},
		attemptNumbers{},
		attemptAccounts{account: modelconfig.Account{
			ID: uuid.New(), Endpoint: "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/api-ws/v1/realtime",
			APIKey: "key",
		}},
		nil, "", "", nil, nil,
	)

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	claim := store.CallbackReconcileClaim{CallID: callID, Attempts: 1, FlowRevisionID: &revisionID}
	if err := svc.reconcileAndNotify(ctx, claim); err == nil ||
		!strings.Contains(err.Error(), `callback message contains unsupported number "2"`) {
		t.Fatalf("first attempt error = %v, want unsupported number", err)
	}
	claim.Attempts = 2
	if err := svc.reconcileAndNotify(ctx, claim); err != nil {
		t.Fatalf("second attempt: %v", err)
	}
	if modelCalls != 2 || ledger.completed != 1 {
		t.Fatalf("model calls = %d, completed jobs = %d", modelCalls, ledger.completed)
	}
	if len(ledger.attempts) != 2 {
		t.Fatalf("recorded attempts = %d, want 2", len(ledger.attempts))
	}
	first, second := ledger.attempts[0], ledger.attempts[1]
	if first.Attempt != 1 || first.Status != "FAILED" ||
		!strings.Contains(first.Error, `callback message contains unsupported number "2"`) ||
		len(first.ModelInput) == 0 || first.RawOutput == nil || *first.RawOutput != firstAnswer {
		t.Fatalf("first attempt = %+v", first)
	}
	if !strings.Contains(string(first.ModelInput), "两瓶矿泉水") {
		t.Fatalf("first input lacks the transcript: %s", first.ModelInput)
	}
	var request map[string]any
	if err := json.Unmarshal(first.ModelInput, &request); err != nil {
		t.Fatalf("first input is not JSON: %v", err)
	}
	if enabled, ok := request["enable_thinking"]; !ok || enabled != false {
		t.Fatalf("first input enable_thinking = %v (present %t), want false", enabled, ok)
	}
	if second.Attempt != 2 || second.Status != "DONE" || second.Error != "" ||
		len(second.ModelInput) == 0 || second.RawOutput == nil || *second.RawOutput != secondAnswer {
		t.Fatalf("second attempt = %+v", second)
	}
}
