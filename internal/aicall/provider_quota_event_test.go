// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

type quotaEventSource struct {
	events []modelconfig.TpmEvent
}

func (s *quotaEventSource) SelectAccount(context.Context) (modelconfig.Account, error) {
	return modelconfig.Account{}, nil
}

func (s *quotaEventSource) Settings(context.Context) (modelconfig.Settings, error) {
	return modelconfig.Settings{}, nil
}

func (s *quotaEventSource) RecordTpmEvent(_ context.Context, event modelconfig.TpmEvent) error {
	s.events = append(s.events, event)
	return nil
}

func TestAProviderQuotaRefusalRecordsTheOfficialEventWithTheCallID(t *testing.T) {
	accountID := uuid.Must(uuid.NewV7())
	callID := uuid.Must(uuid.NewV7())
	source := &quotaEventSource{}
	o := &Orchestrator{cfg: OrchestratorConfig{ModelConfig: source}}
	failure := &provider.StartFailure{
		Status: "CLOSE_1007", Reason: provider.StartReasonQuotaExceeded,
		Detail: "Allocated quota exceeded, please increase your quota limit.",
		Err:    errors.New("session rejected"),
	}
	o.recordProviderQuota(provider.Profile{AccountID: accountID.String()}, callID, "hotel", "8888", failure)
	if len(source.events) != 1 {
		t.Fatalf("recorded %d events, want one", len(source.events))
	}
	event := source.events[0]
	if event.Reason != modelconfig.TpmReasonProviderQuota {
		t.Fatalf("reason = %q, want %q", event.Reason, modelconfig.TpmReasonProviderQuota)
	}
	if event.AccountID == nil || *event.AccountID != accountID {
		t.Fatalf("accountId = %v, want %s", event.AccountID, accountID)
	}
	if event.CallID == nil || *event.CallID != callID {
		t.Fatalf("callId = %v, want %s", event.CallID, callID)
	}
	if event.FlowSlug != "hotel" || event.DID != "8888" {
		t.Fatalf("flow/did = %q/%q, want hotel/8888", event.FlowSlug, event.DID)
	}
}

func TestANonQuotaStartFailureRecordsNoProviderQuotaEvent(t *testing.T) {
	source := &quotaEventSource{}
	o := &Orchestrator{cfg: OrchestratorConfig{ModelConfig: source}}
	failure := &provider.StartFailure{Status: "CLOSE_1006", Reason: provider.StartReasonOther, Err: errors.New("net")}
	o.recordProviderQuota(provider.Profile{}, uuid.Must(uuid.NewV7()), "hotel", "8888", failure)
	if len(source.events) != 0 {
		t.Fatalf("recorded %d events, want none", len(source.events))
	}
}
