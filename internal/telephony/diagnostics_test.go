// SPDX-License-Identifier: Apache-2.0

package telephony

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/esl"
	"github.com/rasonyang/ai-native-callcenter/internal/events"
)

func TestSwitchDiagnosticsPreserveCommandsAndOmitValues(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	adapter, commander := newTestAdapter()
	commander.err = esl.ErrTimeout
	err := adapter.SendDTMF("channel-123", "123456789-secret-sentinel")
	if err == nil || len(commander.sent) != 1 || commander.sent[0] != "uuid_send_dtmf channel-123 123456789-secret-sentinel" {
		t.Fatalf("command changed: %v, %v", commander.sent, err)
	}
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
		t.Fatal(err)
	}
	if record["outcome"] != "UNCONFIRMED" || record["channelId"] != "channel-123" || strings.Contains(output.String(), "secret-sentinel") {
		t.Fatalf("unsafe or misleading command record: %v", record)
	}
}

func TestStateDiagnosticsPreserveTransitionAndNoOp(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	callID, partyID := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	callActor := &actor{registry: NewRegistry(nil), call: NewCall(callID, events.CallTypeInbound, time.Now())}
	party := &Party{PartyID: partyID, ChannelID: partyID.String(), State: PartyRinging}
	callActor.establish(party, SwitchEvent{OccurredAt: time.Now()})
	callActor.establish(party, SwitchEvent{OccurredAt: time.Now()})
	if party.State != PartyTalking || bytes.Count(output.Bytes(), []byte("PARTY_STATE_CHANGED")) != 1 {
		t.Fatalf("transition/no-op changed: %s", output.String())
	}
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
		t.Fatal(err)
	}
	if record["callId"] != callID.String() || record["partyId"] != partyID.String() || record["fromState"] != "RINGING" || record["state"] != "TALKING" {
		t.Fatalf("state correlation = %v", record)
	}
}

func TestPartyStateLogCarriesTheSwitchSIPStatus(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	callID, partyID := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	callActor := &actor{registry: NewRegistry(nil), call: NewCall(callID, events.CallTypeInbound, time.Now())}
	party := &Party{
		PartyID: partyID, ChannelID: partyID.String(), State: PartyTalking,
		ReleaseCause: "NORMAL_TEMPORARY_FAILURE", SIPStatus: 503, EndedBy: EndedByPeer,
	}
	callActor.transition(party, TriggerRelease, SwitchEvent{OccurredAt: time.Now()}, events.TypePartyReleased)
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
		t.Fatal(err)
	}
	if record["cause"] != "NORMAL_TEMPORARY_FAILURE" ||
		record["sipStatus"] != float64(503) || record["endedBy"] != "PEER" {
		t.Fatalf("switch release fields = %v", record)
	}
}
