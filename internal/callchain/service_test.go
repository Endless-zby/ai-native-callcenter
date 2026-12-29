// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fakeChainStore struct {
	events    map[string]Event
	summaries map[uuid.UUID]Summary
	anomalies map[uuid.UUID][]Anomaly
	states    map[string]string
}

func newFakeChainStore() *fakeChainStore {
	return &fakeChainStore{
		events: map[string]Event{}, summaries: map[uuid.UUID]Summary{},
		anomalies: map[uuid.UUID][]Anomaly{}, states: map[string]string{},
	}
}

func (f *fakeChainStore) IngestEvents(_ context.Context, events []Event) error {
	for _, event := range events {
		f.events[event.Key] = event
	}
	return nil
}

func (f *fakeChainStore) LoadEvents(_ context.Context, callID uuid.UUID) ([]Event, error) {
	var out []Event
	for _, event := range f.events {
		if event.CallID == callID {
			out = append(out, event)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OccurredAt.Before(out[j].OccurredAt) })
	return out, nil
}

func (f *fakeChainStore) SaveResult(_ context.Context, summary Summary, anomalies []Anomaly) error {
	f.summaries[summary.CallID] = summary
	f.anomalies[summary.CallID] = append([]Anomaly(nil), anomalies...)
	return nil
}

func (f *fakeChainStore) GetState(_ context.Context, key string) (string, bool, error) {
	value, ok := f.states[key]
	return value, ok, nil
}

func (f *fakeChainStore) SetState(_ context.Context, key, value string) error {
	f.states[key] = value
	return nil
}

type fakeChainLedger struct {
	cdrs map[uuid.UUID]CDR
}

func (f *fakeChainLedger) CallChainCDR(_ context.Context, callID uuid.UUID) (CDR, bool, error) {
	cdr, ok := f.cdrs[callID]
	return cdr, ok, nil
}

func (f *fakeChainLedger) CallChainCDRIDsSince(_ context.Context, from, to time.Time) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for id, cdr := range f.cdrs {
		if cdr.EndedAt.After(from) && !cdr.EndedAt.After(to) {
			out = append(out, id)
		}
	}
	return out, nil
}

func (f *fakeChainLedger) CallChainQueueEvents(_ context.Context, _ uuid.UUID) ([]QueueEvent, error) {
	return nil, nil
}

func TestServiceImportsLogsIncrementally(t *testing.T) {
	dir := t.TempDir()
	callID := uuid.Must(uuid.NewV7())
	base := time.Date(2026, 12, 23, 9, 5, 53, 0, time.UTC)
	cdr := CDR{
		CallID: callID, StartedAt: base, AnsweredAt: base, EndedAt: base.Add(35 * time.Second),
		CallType: "INBOUND", FromNumber: "2123", ToNumber: "8003", Status: "ANSWERED",
		HangupCause: "NORMAL_CLEARING", BotSec: 30, TotalSec: 30,
	}
	store := newFakeChainStore()
	ledger := &fakeChainLedger{cdrs: map[uuid.UUID]CDR{callID: cdr}}
	svc := NewService(store, ledger, dir, "", time.Hour, time.Second,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.now = func() time.Time { return base.Add(time.Hour) }

	line1 := fmt.Sprintf(`{"time":%q,"level":"INFO","msg":"first media","callId":%q,"answerToFirstMediaMs":7204}`+"\n",
		base.Add(time.Second).Format(time.RFC3339Nano), callID)
	line2 := fmt.Sprintf(`{"time":%q,"level":"INFO","msg":"first bot audio","callId":%q,"answerToFirstAudioMs":1346}`,
		base.Add(2*time.Second).Format(time.RFC3339Nano), callID)
	if err := os.WriteFile(filepath.Join(dir, "aicc-test.log"), []byte(line1+line2), 0o600); err != nil {
		t.Fatal(err)
	}

	svc.cycle(context.Background())
	if got := len(store.events); got != 1 {
		t.Fatalf("after first cycle events = %d, want only the complete line", got)
	}
	if summary, ok := store.summaries[callID]; !ok || summary.EventCount != 1 {
		t.Fatalf("summary = %+v, exists %v; want one imported event", summary, ok)
	}

	file, err := os.OpenFile(filepath.Join(dir, "aicc-test.log"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("\n"); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()

	svc.cycle(context.Background())
	if got := len(store.events); got != 2 {
		t.Fatalf("after completing the second line events = %d, want 2", got)
	}
	summary := store.summaries[callID]
	if summary.FirstMediaMs == nil || *summary.FirstMediaMs != 7204 ||
		summary.OpeningAudioMs == nil || *summary.OpeningAudioMs != 1346 {
		t.Fatalf("summary metrics = %+v", summary)
	}
}

func TestServiceRebuildsTheLookbackWhenTheRuleVersionChanges(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 5, 53, 0, time.UTC)
	callID := uuid.Must(uuid.NewV7())
	store := newFakeChainStore()
	ledger := &fakeChainLedger{cdrs: map[uuid.UUID]CDR{
		callID: {
			CallID: callID, StartedAt: base, AnsweredAt: base, EndedAt: base.Add(30 * time.Second),
			CallType: "INBOUND", FromNumber: "2123", ToNumber: "8003", Status: "ANSWERED",
			HangupCause: "NORMAL_CLEARING", TotalSec: 30,
		},
	}}
	store.states[stateCDR] = base.Add(time.Hour).Format(time.RFC3339Nano)
	svc := NewService(store, ledger, "", "", time.Hour, time.Second,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.now = func() time.Time { return base.Add(time.Hour) }

	svc.cycle(context.Background())

	if _, ok := store.summaries[callID]; !ok {
		t.Fatal("the stale CDR cursor was not reset for the rule upgrade")
	}
	if got := store.states[stateRule]; got != RuleVersion {
		t.Fatalf("rule state = %q, want %q", got, RuleVersion)
	}
}

func TestServiceReparsesRecentLogsWhenTheRuleVersionChanges(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 5, 53, 0, time.UTC)
	callID := uuid.Must(uuid.NewV7())
	dir := t.TempDir()
	line := fmt.Sprintf(`{"time":%q,"level":"INFO","msg":"RClaw callback sync","callId":%q,"workOrderCount":2,"httpStatus":200,"result":"UNKNOWN","reason":"READ_RESPONSE"}`+"\n",
		base.Add(2*time.Second).Format(time.RFC3339Nano), callID)
	path := filepath.Join(dir, "aicc-test.log")
	if err := os.WriteFile(path, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	store := newFakeChainStore()
	// An event stored by an older parser: no httpStatus and a failed status.
	store.events["aicc:aicc-test.log:1"] = Event{
		CallID: callID, Key: "aicc:aicc-test.log:1", OccurredAt: base.Add(2 * time.Second),
		Stage: StagePostCall, Code: EventRClawSync, Status: "FAILED",
		Attributes: map[string]any{"result": "UNKNOWN", "reason": "READ_RESPONSE"},
	}
	store.states[stateLog+path] = fmt.Sprintf("%d:2", len(line))
	store.states[stateCDR] = base.Add(time.Hour).Format(time.RFC3339Nano)
	store.states[stateRule] = "11"
	ledger := &fakeChainLedger{cdrs: map[uuid.UUID]CDR{
		callID: {
			CallID: callID, StartedAt: base, AnsweredAt: base, EndedAt: base.Add(30 * time.Second),
			CallType: "INBOUND", FromNumber: "2123", ToNumber: "8003", Status: "ANSWERED",
			HangupCause: "NORMAL_CLEARING", TotalSec: 30,
		},
	}}
	svc := NewService(store, ledger, dir, "", time.Hour, time.Second,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.now = func() time.Time { return base.Add(time.Hour) }

	svc.cycle(context.Background())

	event := store.events["aicc:aicc-test.log:1"]
	if event.Status != "SUCCEEDED" || event.Attributes["httpStatus"] != 200 {
		t.Fatalf("re-parsed event = %+v, want SUCCEEDED with httpStatus 200", event)
	}
	if got := event.Attributes["workOrderCount"]; got != 2 {
		t.Fatalf("workOrderCount = %v, want 2", got)
	}
	if anomalies := store.anomalies[callID]; len(anomalies) != 0 {
		t.Fatalf("anomalies = %+v, want none for an HTTP 200 sync", anomalies)
	}
	if got := store.states[stateRule]; got != RuleVersion {
		t.Fatalf("rule state = %q, want %q", got, RuleVersion)
	}
}

func TestServicePersistsPostCallStageForWarningsAfterTheCall(t *testing.T) {
	base := time.Date(2026, 12, 26, 7, 0, 0, 0, time.UTC)
	callID := uuid.Must(uuid.NewV7())
	store := newFakeChainStore()
	store.events["aicc:aicc-test.log:1"] = Event{
		CallID: callID, Key: "aicc:aicc-test.log:1", OccurredAt: base.Add(40 * time.Second),
		Code: EventAICWarning, Stage: StageCall, Source: "AICC", Status: "WARN",
		Attributes: map[string]any{
			"level": "WARN", "message": "removed explicitly refused callback requests",
		},
	}
	ledger := &fakeChainLedger{cdrs: map[uuid.UUID]CDR{
		callID: {
			CallID: callID, StartedAt: base, AnsweredAt: base, EndedAt: base.Add(35 * time.Second),
			CallType: "INBOUND", FromNumber: "2123", ToNumber: "8003", Status: "ANSWERED",
			HangupCause: "NORMAL_CLEARING", TotalSec: 30,
		},
	}}
	svc := NewService(store, ledger, "", "", time.Hour, time.Second,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.now = func() time.Time { return base.Add(time.Hour) }

	if err := svc.rebuild(context.Background(), callID); err != nil {
		t.Fatal(err)
	}
	event := store.events["aicc:aicc-test.log:1"]
	if event.Stage != StagePostCall {
		t.Fatalf("stored event stage = %q, want %q", event.Stage, StagePostCall)
	}
	summary := store.summaries[callID]
	if summary.PrimaryIssueCode != CodePostCallWarning ||
		summary.PrimaryProblemDomain != DomainPostCall ||
		summary.Verdict != VerdictBackofficeOnly {
		t.Fatalf("summary = primary %q domain %q verdict %s",
			summary.PrimaryIssueCode, summary.PrimaryProblemDomain, summary.Verdict)
	}
}
