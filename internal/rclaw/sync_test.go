// SPDX-License-Identifier: Apache-2.0

package rclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

func TestMergeMessages(t *testing.T) {
	for _, tc := range []struct {
		name     string
		messages []string
		want     string
		count    int
		ok       bool
	}{
		{"live and repaired", []string{"0801房，送两瓶水", "0801房间：空调不制冷"}, "1. 送两瓶水\n2. 空调不制冷", 2, true},
		{"keep unprefixed", []string{"  送两瓶水  ", "0801 room: add a towel"}, "1.   送两瓶水  \n2. add a towel", 2, true},
		{"empty subjects", []string{"", "0801房。", " "}, "", 0, true},
		{"different room", []string{"送水", "1801房，送毛巾"}, "", 0, false},
		{"leading zero is identity", []string{"801房，送水"}, "", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, count, ok := mergeMessages("0801", tc.messages)
			if got != tc.want || count != tc.count || ok != tc.ok {
				t.Fatalf("merge = %q, %d, %t", got, count, ok)
			}
		})
	}
}

type callLedger struct {
	messages []string
	platform *string
	cdr      store.CDR
}

func (l callLedger) GetCDR(context.Context, uuid.UUID) (store.CDR, error) {
	return l.cdr, nil
}
func (l callLedger) CallPlatformID(context.Context, uuid.UUID) (*string, error) {
	return l.platform, nil
}
func (l callLedger) ListCallbackMessagesForCall(context.Context, uuid.UUID) ([]string, error) {
	return l.messages, nil
}

func TestSyncSkipsWithoutCompleteContext(t *testing.T) {
	platform := "hotel-1"
	cases := []struct {
		ledger callLedger
		reason string
	}{
		{callLedger{}, "NO_CALLBACKS"},
		{callLedger{messages: []string{"send water"}}, "NO_PLATFORM"},
		{callLedger{messages: []string{"send water"}, platform: &platform, cdr: store.CDR{CallType: "INBOUND", FromNumber: "13800138000"}}, "NO_ROOM"},
		{callLedger{messages: []string{"send water"}, platform: &platform, cdr: store.CDR{CallType: "OUTBOUND", ToNumber: "0801"}}, "NO_ROOM"},
		{callLedger{messages: []string{"0810房，送水"}, platform: &platform, cdr: store.CDR{CallType: "INBOUND", FromNumber: "0801"}}, "ROOM_MISMATCH"},
	}
	for _, tc := range cases {
		t.Run(tc.reason+tc.ledger.cdr.CallType, func(t *testing.T) {
			s := &Syncer{ledger: tc.ledger}
			if _, result, reason, _ := s.deliver(t.Context(), uuid.New()); result != "SKIPPED" || reason != tc.reason {
				t.Fatalf("result = %s, %s", result, reason)
			}
		})
	}
}

func TestSyncRecordIncludesTheRclawSessionID(t *testing.T) {
	callID := uuid.MustParse("01a2974a-3d04-7100-afa3-e233c0c7135d")
	var output bytes.Buffer
	s := &Syncer{log: slog.New(slog.NewJSONHandler(&output, nil))}

	s.record(callID, 0, "SKIPPED", "NO_CALLBACKS", "")

	var got struct {
		Msg       string `json:"msg"`
		CallID    string `json:"callId"`
		SessionID string `json:"sessionId"`
		Result    string `json:"result"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(output.Bytes(), &got); err != nil {
		t.Fatalf("decode log: %v (%s)", err, output.String())
	}
	if got.Msg != "RClaw callback sync" || got.CallID != callID.String() ||
		got.SessionID != "01a2974a3d047100afa3e233c0c7135d" ||
		got.Result != "SKIPPED" || got.Reason != "NO_CALLBACKS" {
		t.Fatalf("log = %+v", got)
	}
}
