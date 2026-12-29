// SPDX-License-Identifier: Apache-2.0

package rclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

func TestNumberWorkOrdersKeepsEveryWorkOrderRow(t *testing.T) {
	for _, tc := range []struct {
		name     string
		messages []string
		want     string
		count    int
		ok       bool
	}{
		{"separate work orders", []string{"deliver water", "fix the AC"}, "1. deliver water\n2. fix the AC", 2, true},
		{"trim but keep wording", []string{"  deliver water  ", "fix the AC"}, "1. deliver water\n2. fix the AC", 2, true},
		{"room prefix stays", []string{"0801 room: deliver water"}, "1. 0801 room: deliver water", 1, true},
		{"no rows", nil, "", 0, true},
		{"different room", []string{"deliver water", "1801 room: fix the AC"}, "", 0, false},
		{"leading zero is identity", []string{"801 room: deliver water"}, "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, count, ok := numberWorkOrders("0801", tc.messages)
			if got != tc.want || count != tc.count || ok != tc.ok {
				t.Fatalf("number = %q, %d, %t", got, count, ok)
			}
		})
	}
}

type callLedger struct {
	workOrders []string
	platform   *string
	cdr        store.CDR
}

func (l callLedger) GetCDR(context.Context, uuid.UUID) (store.CDR, error) {
	return l.cdr, nil
}
func (l callLedger) CallPlatformID(context.Context, uuid.UUID) (*string, error) {
	return l.platform, nil
}
func (l callLedger) ListWorkOrderMessagesForCall(context.Context, uuid.UUID) ([]string, error) {
	return l.workOrders, nil
}

func TestSyncSkipsWithoutCompleteContext(t *testing.T) {
	platform := "hotel-1"
	cases := []struct {
		ledger callLedger
		reason string
	}{
		{callLedger{}, "NO_WORK_ORDERS"},
		{callLedger{workOrders: []string{"send water"}}, "NO_PLATFORM"},
		{callLedger{workOrders: []string{"send water"}, platform: &platform, cdr: store.CDR{CallType: "INBOUND", FromNumber: "13800138000"}}, "NO_ROOM"},
		{callLedger{workOrders: []string{"send water"}, platform: &platform, cdr: store.CDR{CallType: "OUTBOUND", ToNumber: "0801", FromNumber: "0801"}}, "NO_ROOM"},
		{callLedger{workOrders: []string{"0810 room, send water"}, platform: &platform, cdr: store.CDR{CallType: "INBOUND", FromNumber: "0801"}}, "ROOM_MISMATCH"},
	}
	for _, tc := range cases {
		t.Run(tc.reason+tc.ledger.cdr.CallType, func(t *testing.T) {
			s := &Syncer{ledger: tc.ledger}
			if _, result, reason, _, _, _, _ := s.deliver(t.Context(), uuid.New()); result != "SKIPPED" || reason != tc.reason {
				t.Fatalf("result = %s, %s", result, reason)
			}
		})
	}
}

func TestPrepareSkipsCallsWithoutAnInboundRoom(t *testing.T) {
	cases := []struct {
		name   string
		cdr    store.CDR
		reason string
	}{
		{"outbound call", store.CDR{CallType: "OUTBOUND", FromNumber: "13800138000", ToNumber: "0043"}, "NO_ROOM"},
		{"internal call", store.CDR{CallType: "INTERNAL", FromNumber: "0043"}, "NO_ROOM"},
		{"outside line", store.CDR{CallType: "INBOUND", FromNumber: "13800138000"}, "NO_ROOM"},
		{"room phone", store.CDR{CallType: "INBOUND", FromNumber: "0043"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, reason := Prepare(tc.cdr, []string{"send water"})
			if reason != tc.reason {
				t.Fatalf("reason = %q, want %q", reason, tc.reason)
			}
		})
	}
}

func TestDeliverSendsTheWorkOrderRowsAndCountsThem(t *testing.T) {
	platform := "hotel-1"
	client, sent, _ := chatClient(t, func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, `[{"id":"1","status":"created"},{"id":"2","status":"created"}]`), nil
	})
	s := &Syncer{
		ledger: callLedger{
			workOrders: []string{"send water", "fix the AC"},
			platform:   &platform,
			cdr:        store.CDR{CallType: "INBOUND", FromNumber: "0801"},
		},
		client: client,
	}
	count, result, reason, taskIDs, _, httpStatus, _ := s.deliver(t.Context(), uuid.MustParse("01a2974a-3d04-7100-afa3-e233c0c7135d"))
	if count != 2 || result != "SUCCEEDED" || reason != "" || len(taskIDs) != 2 || httpStatus != http.StatusOK {
		t.Fatalf("deliver = count %d, result %q, reason %q, tasks %v, status %d", count, result, reason, taskIDs, httpStatus)
	}
	content := sent.AdditionalMessages[0].Content
	if !strings.Contains(content, `"message":"1. send water\n2. fix the AC"`) {
		t.Fatalf("request message does not contain the two work orders:\n%s", content)
	}
}

func TestSyncRecord(t *testing.T) {
	callID := uuid.MustParse("01a2974a-3d04-7100-afa3-e233c0c7135d")
	for _, tc := range []struct {
		name       string
		count      int
		result     string
		reason     string
		taskIDs    []string
		httpStatus int
		wantLevel  string
		wantTask   string
		wantError  string
	}{
		{"skipped without a request", 0, "SKIPPED", "NO_WORK_ORDERS", nil, 0, "WARN", "", ""},
		{"200 created as many tasks as needs", 2, "SUCCEEDED", "", []string{"1", "2"}, 200, "INFO", "1, 2", ""},
		{"200 fewer tasks than needs", 2, "SUCCEEDED", "", []string{"1"}, 200, "INFO", "1", ""},
		{"200 task not created", 2, "FAILED", "TASK_NOT_CREATED", nil, 200, "INFO", "", ""},
		{"200 unknown answer", 2, "UNKNOWN", "NO_TASK_RECEIPT", nil, 200, "INFO", "", ""},
		{"other 2xx is warning", 2, "SUCCEEDED", "", []string{"1", "2"}, 201, "WARN", "1, 2", ""},
		{"500 is warning", 2, "UNKNOWN", "HTTP 500", nil, 500, "WARN", "", ""},
		{"transport failure is warning", 2, "UNKNOWN", "REQUEST", nil, 0, "WARN", "", "dial tcp: connection refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			s := &Syncer{log: slog.New(slog.NewJSONHandler(&output, nil))}

			s.record(callID, tc.count, tc.result, tc.reason, tc.taskIDs, "c-1", tc.httpStatus, tc.wantError)

			var got struct {
				Msg            string `json:"msg"`
				Level          string `json:"level"`
				CallID         string `json:"callId"`
				WorkOrderCount int    `json:"workOrderCount"`
				TaskIDCount    int    `json:"taskIdCount"`
				TaskID         string `json:"taskId"`
				HTTPStatus     int    `json:"httpStatus"`
				ConversationID string `json:"conversationId"`
				Result         string `json:"result"`
				Reason         string `json:"reason"`
				Error          string `json:"error"`
			}
			if err := json.Unmarshal(output.Bytes(), &got); err != nil {
				t.Fatalf("decode log: %v (%s)", err, output.String())
			}
			if got.Msg != "RClaw callback sync" || got.CallID != callID.String() || got.Level != tc.wantLevel ||
				got.WorkOrderCount != tc.count || got.TaskIDCount != len(tc.taskIDs) || got.TaskID != tc.wantTask ||
				got.ConversationID != "c-1" || got.Result != tc.result || got.Reason != tc.reason {
				t.Fatalf("log = %+v", got)
			}
			if got.HTTPStatus != tc.httpStatus {
				t.Fatalf("log = %+v", got)
			}
			if got.Error != tc.wantError {
				t.Fatalf("log = %+v", got)
			}
		})
	}
}
