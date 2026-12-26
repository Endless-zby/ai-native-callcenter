// SPDX-License-Identifier: Apache-2.0

package workorder

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
	"github.com/rasonyang/ai-native-callcenter/internal/textllm"
)

type fakeModel struct {
	mu       sync.Mutex
	requests []textllm.Request
	answer   string
	err      error
	onCall   func(textllm.Request) string
}

func (f *fakeModel) Complete(_ context.Context, req textllm.Request) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, req)
	if f.err != nil {
		return "", f.err
	}
	if f.onCall != nil {
		return f.onCall(req), nil
	}
	return f.answer, nil
}

func (f *fakeModel) requestsSnapshot() []textllm.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]textllm.Request(nil), f.requests...)
}

type fakeLedger struct {
	callbacks    []store.Callback
	lines        []store.TranscriptLine
	completed    int
	drafts       []store.WorkOrderDraft
	failures     []string
	completeErr  error
	listErr      error
	listPageSize int
}

func (f *fakeLedger) EnqueueWorkOrderGeneration(context.Context, uuid.UUID) error { return nil }

func (f *fakeLedger) EnqueueMissingWorkOrderGenerations(context.Context) (int64, error) {
	return 0, nil
}

func (f *fakeLedger) ListTranscript(context.Context, uuid.UUID) ([]store.TranscriptLine, error) {
	return append([]store.TranscriptLine(nil), f.lines...), nil
}

func (f *fakeLedger) ListCallbacks(_ context.Context, _ string, _ *uuid.UUID, limit, offset int) ([]store.Callback, int64, error) {
	if f.listErr != nil {
		return nil, 0, f.listErr
	}
	if f.listPageSize > 0 {
		limit = f.listPageSize
	}
	if offset >= len(f.callbacks) {
		return nil, int64(len(f.callbacks)), nil
	}
	end := offset + limit
	if end > len(f.callbacks) {
		end = len(f.callbacks)
	}
	return append([]store.Callback(nil), f.callbacks[offset:end]...), int64(len(f.callbacks)), nil
}

func (f *fakeLedger) ClaimWorkOrderGeneration(context.Context, string, time.Time, int) (store.WorkOrderGenerationClaim, bool, error) {
	return store.WorkOrderGenerationClaim{}, false, nil
}

func (f *fakeLedger) FailExhaustedWorkOrderGenerations(context.Context, int) (int64, error) {
	return 0, nil
}

func (f *fakeLedger) FailWorkOrderGeneration(_ context.Context, _ store.WorkOrderGenerationClaim,
	status string, _ time.Time, reason string) error {
	f.failures = append(f.failures, status+":"+reason)
	return nil
}

func (f *fakeLedger) CompleteWorkOrderGeneration(_ context.Context, _ store.WorkOrderGenerationClaim,
	drafts []store.WorkOrderDraft, _, _ string) (int, error) {
	if f.completeErr != nil {
		return 0, f.completeErr
	}
	f.completed++
	f.drafts = append([]store.WorkOrderDraft(nil), drafts...)
	return len(drafts), nil
}

type fakeAccounts struct {
	account modelconfig.Account
	err     error
}

func (f fakeAccounts) FirstEnabledAccount(context.Context, string) (modelconfig.Account, error) {
	return f.account, f.err
}

func testService(ledger Ledger, accounts Accounts, model textllm.Client) *Service {
	s := New(ledger, accounts, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)
	if model != nil {
		s.newModel = func(modelconfig.Account) (textllm.Client, error) { return model, nil }
	}
	return s
}

func textLine(seq int, speaker, text string) store.TranscriptLine {
	return store.TranscriptLine{Seq: seq, Speaker: speaker, Kind: store.TranscriptKindText,
		Content: map[string]any{"text": text}}
}

func TestParseWorkOrdersAcceptsAllSixCategories(t *testing.T) {
	categories := []string{"DELIVERY", "ROOM_SERVICE", "FACILITY_REPAIR", "COMPLAINT", "BOOKING_INQUIRY", "OTHER"}
	rows := make([]map[string]string, 0, len(categories))
	for _, category := range categories {
		rows = append(rows, map[string]string{"message": "任务-" + category, "category": category})
	}
	raw, _ := json.Marshal(map[string]any{"workOrders": rows})
	got, err := parseWorkOrders(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(categories) {
		t.Fatalf("parsed %d rows, want %d", len(got), len(categories))
	}
}

func TestParseWorkOrdersRejectsUnknownCategoryAndEmptyMessage(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown category": `{"workOrders":[{"message":"送水","category":"UNKNOWN"}]}`,
		"empty message":    `{"workOrders":[{"message":" ","category":"DELIVERY"}]}`,
		"unknown field":    `{"workOrders":[{"message":"送水","category":"DELIVERY","reason":"x"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseWorkOrders(raw); err == nil {
				t.Fatalf("accepted %s", raw)
			}
		})
	}
}

func TestParseWorkOrdersGroupsAllItemsByCategory(t *testing.T) {
	got, err := parseWorkOrders(`{"workOrders":[
		{"message":"送一瓶矿泉水","category":"DELIVERY"},
		{"message":"送一条毛巾","category":"DELIVERY"},
		{"message":"送一瓶矿泉水","category":"DELIVERY"},
		{"message":"打扫房间卫生","category":"ROOM_SERVICE"},
		{"message":"清理地毯","category":"ROOM_SERVICE"},
		{"message":"空调不制冷","category":"FACILITY_REPAIR"}
	]}`)
	if err != nil {
		t.Fatal(err)
	}
	want := []store.WorkOrderDraft{
		{Message: "送一瓶矿泉水；送一条毛巾", Category: "DELIVERY"},
		{Message: "打扫房间卫生；清理地毯", Category: "ROOM_SERVICE"},
		{Message: "空调不制冷", Category: "FACILITY_REPAIR"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("drafts = %#v, want %#v", got, want)
	}
}

func TestParseWorkOrdersRejectsAnOverlongMergedCategory(t *testing.T) {
	raw, err := json.Marshal(map[string]any{"workOrders": []map[string]string{
		{"message": strings.Repeat("送水", 300), "category": "DELIVERY"},
		{"message": strings.Repeat("送毛巾", 300), "category": "DELIVERY"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseWorkOrders(string(raw)); err == nil {
		t.Fatal("accepted a merged work order over the message limit")
	}
}

func TestPromptGroupsEveryCategoryIntoOneWorkOrder(t *testing.T) {
	for _, want := range []string{
		"每个 category 最多生成一张工单",
		"不得因为物品不同或需求不同而拆成多张",
		"不同类别可以各自生成一张",
		"确保每个类别最多一条",
	} {
		if !strings.Contains(systemPrompt, want) {
			t.Errorf("system prompt lacks %q", want)
		}
	}
}

func TestReconstructMergesThe0913CallIntoTwoCategoryWorkOrders(t *testing.T) {
	ledger := &fakeLedger{
		callbacks: []store.Callback{{ID: uuid.Must(uuid.NewV7()), PhoneNumber: "0913",
			Message: "0913房｜送一瓶矿泉水、打扫房间卫生、送一条毛巾"}},
	}
	model := &fakeModel{answer: `{"workOrders":[
		{"message":"0913房送一瓶矿泉水","category":"DELIVERY"},
		{"message":"0913房打扫房间卫生","category":"ROOM_SERVICE"},
		{"message":"0913房送一条毛巾","category":"DELIVERY"}
	]}`}
	s := testService(ledger, fakeAccounts{}, model)
	claim := store.WorkOrderGenerationClaim{CallID: uuid.Must(uuid.NewV7()),
		ClaimToken: uuid.Must(uuid.NewV7()), Attempts: 1}
	if err := s.reconstruct(context.Background(), claim); err != nil {
		t.Fatal(err)
	}
	want := []store.WorkOrderDraft{
		{Message: "0913房送一瓶矿泉水；0913房送一条毛巾", Category: "DELIVERY"},
		{Message: "0913房打扫房间卫生", Category: "ROOM_SERVICE"},
	}
	if ledger.completed != 1 || !reflect.DeepEqual(ledger.drafts, want) {
		t.Fatalf("completed=%d drafts=%#v, want %#v", ledger.completed, ledger.drafts, want)
	}
}

func TestPromptContainsTheWholeConversationAndCallbacks(t *testing.T) {
	ledger := &fakeLedger{
		callbacks: []store.Callback{{ID: uuid.Must(uuid.NewV7()), PhoneNumber: "13800138000",
			Message: "送两瓶水，后来客户取消了"}},
		lines: []store.TranscriptLine{
			textLine(1, store.SpeakerCustomer, "先送两瓶水到713"),
			textLine(2, store.SpeakerBot, "好的"),
			textLine(3, store.SpeakerCustomer, "算了，水不要了"),
		},
	}
	model := &fakeModel{answer: `{"workOrders":[]}`}
	s := testService(ledger, fakeAccounts{}, model)
	claim := store.WorkOrderGenerationClaim{CallID: uuid.Must(uuid.NewV7()), ClaimToken: uuid.Must(uuid.NewV7()), Attempts: 1}
	if err := s.reconstruct(context.Background(), claim); err != nil {
		t.Fatal(err)
	}
	reqs := model.requestsSnapshot()
	if len(reqs) != 1 {
		t.Fatalf("made %d model calls, want 1", len(reqs))
	}
	for _, fact := range []string{"先送两瓶水到713", "算了，水不要了", "送两瓶水，后来客户取消了"} {
		if !strings.Contains(reqs[0].User, fact) {
			t.Errorf("model input lacks %q", fact)
		}
	}
}

func TestLongConversationIsChunkedWithoutDroppingLines(t *testing.T) {
	ledger := &fakeLedger{callbacks: []store.Callback{{ID: uuid.Must(uuid.NewV7()),
		PhoneNumber: "13800138000", Message: "处理对话中的需求"}}}
	for i := 1; i <= 120; i++ {
		ledger.lines = append(ledger.lines, textLine(i, store.SpeakerCustomer,
			"第"+strings.Repeat("长", 160)+"句，客户说了一个仍然有效的需求"))
	}
	seen := map[int]bool{}
	model := &fakeModel{onCall: func(req textllm.Request) string {
		var input promptInput
		if err := json.Unmarshal([]byte(req.User), &input); err != nil {
			t.Fatalf("model input is not JSON: %v", err)
		}
		for _, line := range input.Transcript {
			seen[line.Seq] = true
		}
		return `{"workOrders":[{"message":"累计需求","category":"OTHER"}]}`
	}}
	s := testService(ledger, fakeAccounts{}, model)
	s.budget = len([]rune(systemPrompt)) + 3200
	claim := store.WorkOrderGenerationClaim{CallID: uuid.Must(uuid.NewV7()), ClaimToken: uuid.Must(uuid.NewV7()), Attempts: 1}
	if err := s.reconstruct(context.Background(), claim); err != nil {
		t.Fatal(err)
	}
	if len(model.requestsSnapshot()) < 2 {
		t.Fatalf("long transcript was one call; budget did not force chunking")
	}
	if len(seen) != 120 {
		t.Fatalf("model saw %d distinct transcript lines, want 120", len(seen))
	}
	if ledger.completed != 1 || len(ledger.drafts) != 1 {
		t.Fatalf("completion = %d calls, %d drafts", ledger.completed, len(ledger.drafts))
	}
}

func TestNoCallbacksCompletesWithoutAModelCall(t *testing.T) {
	ledger := &fakeLedger{}
	model := &fakeModel{}
	s := testService(ledger, fakeAccounts{err: errors.New("no account")}, model)
	claim := store.WorkOrderGenerationClaim{CallID: uuid.Must(uuid.NewV7()), ClaimToken: uuid.Must(uuid.NewV7()), Attempts: 1}
	if err := s.reconstruct(context.Background(), claim); err != nil {
		t.Fatal(err)
	}
	if ledger.completed != 1 || len(ledger.drafts) != 0 || len(model.requestsSnapshot()) != 0 {
		t.Fatalf("no-callback path: completed=%d drafts=%d modelCalls=%d",
			ledger.completed, len(ledger.drafts), len(model.requestsSnapshot()))
	}
}

func TestGeneratedCallbackOnlyFiresAfterWorkOrdersAreCommitted(t *testing.T) {
	cases := []struct {
		name      string
		ledger    *fakeLedger
		answer    string
		wantCalls int
	}{
		{"no callbacks", &fakeLedger{}, `{"workOrders":[]}`, 0},
		{"model rejected", &fakeLedger{callbacks: []store.Callback{{ID: uuid.Must(uuid.NewV7()),
			PhoneNumber: "13800138000", Message: "送水"}}}, `{"workOrders":[{"message":"送水","category":"UNKNOWN"}]}`, 0},
		{"work orders committed", &fakeLedger{callbacks: []store.Callback{{ID: uuid.Must(uuid.NewV7()),
			PhoneNumber: "13800138000", Message: "送水"}}}, `{"workOrders":[{"message":"送水","category":"DELIVERY"}]}`, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := testService(tc.ledger, fakeAccounts{}, &fakeModel{answer: tc.answer})
			callID := uuid.Must(uuid.NewV7())
			called := 0
			s.onGenerated = func(got uuid.UUID) {
				called++
				if got != callID {
					t.Errorf("generated callback = %s, want %s", got, callID)
				}
			}
			claim := store.WorkOrderGenerationClaim{CallID: callID, ClaimToken: uuid.Must(uuid.NewV7()), Attempts: 1}
			_ = s.reconstruct(context.Background(), claim)
			if called != tc.wantCalls {
				t.Fatalf("generated callback calls = %d, want %d", called, tc.wantCalls)
			}
		})
	}
}

func TestInvalidModelOutputIsNotCompleted(t *testing.T) {
	ledger := &fakeLedger{callbacks: []store.Callback{{ID: uuid.Must(uuid.NewV7()),
		PhoneNumber: "13800138000", Message: "送水"}}}
	s := testService(ledger, fakeAccounts{}, &fakeModel{answer: `{"workOrders":[{"message":"送水","category":"UNKNOWN"}]}`})
	claim := store.WorkOrderGenerationClaim{CallID: uuid.Must(uuid.NewV7()), ClaimToken: uuid.Must(uuid.NewV7()), Attempts: 1}
	if err := s.reconstruct(context.Background(), claim); err == nil {
		t.Fatal("invalid category was accepted")
	}
	if ledger.completed != 0 {
		t.Fatal("invalid output was committed")
	}
}

func TestRunJobRecordsRetryAndFinalFailure(t *testing.T) {
	for _, tc := range []struct {
		attempts int
		status   string
	}{
		{attempts: 1, status: "RETRY"},
		{attempts: defaultAttempts, status: "FAILED"},
	} {
		ledger := &fakeLedger{callbacks: []store.Callback{{ID: uuid.Must(uuid.NewV7()),
			PhoneNumber: "13800138000", Message: "送水"}}}
		s := testService(ledger, fakeAccounts{}, &fakeModel{answer: `{"workOrders":[{"message":"送水","category":"UNKNOWN"}]}`})
		s.runJob(store.WorkOrderGenerationClaim{
			CallID: uuid.Must(uuid.NewV7()), ClaimToken: uuid.Must(uuid.NewV7()), Attempts: tc.attempts,
		})
		if len(ledger.failures) != 1 || !strings.HasPrefix(ledger.failures[0], tc.status+":") {
			t.Fatalf("attempt %d failures = %v, want %s", tc.attempts, ledger.failures, tc.status)
		}
		if ledger.completed != 0 {
			t.Fatalf("attempt %d completed invalid output", tc.attempts)
		}
	}
}
