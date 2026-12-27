// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/callchain"
)

func TestCallChainFilterCombinesThePrimaryIssueParameters(t *testing.T) {
	plural := []string{"MEDIA_NO_INBOUND_BEFORE_OPENING", "SIP_UPSTREAM_FAILURE"}
	singular := "QUEUE_NO_OFFER"
	filter := callChainFilter(api.ListCallChainParams{
		PrimaryIssueCodes: &plural,
		PrimaryIssueCode:  &singular,
	})
	want := append([]string(nil), plural...)
	want = append(want, singular)
	if !slices.Equal(filter.PrimaryIssueCodes, want) {
		t.Fatalf("primary issue codes = %v, want %v", filter.PrimaryIssueCodes, want)
	}
}

func TestCallChainStatsFilterCarriesTheStatPresets(t *testing.T) {
	hasError := true
	hasWarningOnly := false
	category := "MEDIA"
	filter := callChainStatsFilter(api.GetCallChainStatsParams{
		HasError: &hasError, HasWarningOnly: &hasWarningOnly, AnomalyCategory: &category,
	})
	if filter.HasError == nil || !*filter.HasError ||
		filter.HasWarningOnly == nil || *filter.HasWarningOnly ||
		filter.AnomalyCategory != category {
		t.Fatalf("filter = %+v, want the stat preset filters", filter)
	}
}

type fakeCallChainReader struct {
	eventsLoaded int
}

func (f *fakeCallChainReader) ListSummaries(context.Context, callchain.Filter) ([]callchain.Summary, int64, error) {
	return nil, 0, nil
}

func (f *fakeCallChainReader) GetSummary(context.Context, uuid.UUID) (callchain.Summary, error) {
	return callchain.Summary{CallID: uuid.New()}, nil
}

func (f *fakeCallChainReader) ListAnomalies(context.Context, uuid.UUID) ([]callchain.Anomaly, error) {
	return nil, nil
}

func (f *fakeCallChainReader) Stats(context.Context, callchain.Filter) (callchain.Stats, error) {
	return callchain.Stats{}, nil
}

func (f *fakeCallChainReader) LoadEvents(context.Context, uuid.UUID) ([]callchain.Event, error) {
	f.eventsLoaded++
	return []callchain.Event{{
		CallID: uuid.New(), OccurredAt: time.Now().UTC(), Stage: callchain.StageMedia,
		Code: callchain.EventFirstMedia,
	}}, nil
}

type fakePortFlowLoader struct {
	loads int
}

func (f *fakePortFlowLoader) Load(context.Context, uuid.UUID) (callchain.PortFlow, error) {
	f.loads++
	return callchain.PortFlow{Rows: []callchain.PortRow{{
		OccurredAt: time.Now().UTC(), Leg: callchain.PortLegCaller,
		Protocol: callchain.PortProtocolSIP, Content: "INVITE",
	}}}, nil
}

func TestGetCallChainSkipsEventsAndPortFlowWhenDisabled(t *testing.T) {
	reader := &fakeCallChainReader{}
	ports := &fakePortFlowLoader{}
	server := &Server{callChain: reader, callChainPortFlow: ports}
	disabled := false
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/call-chain/x?includeEvents=false&includePortFlow=false", nil)
	server.GetCallChain(recorder, request, uuid.New(), api.GetCallChainParams{
		IncludeEvents: &disabled, IncludePortFlow: &disabled,
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var detail api.CallChainDetail
	if err := json.Unmarshal(recorder.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Events) != 0 || detail.PortFlow != nil {
		t.Fatalf("detail = %+v, want no events and no portFlow", detail)
	}
	if reader.eventsLoaded != 0 || ports.loads != 0 {
		t.Fatalf("eventsLoaded = %d, portFlowLoads = %d, want 0", reader.eventsLoaded, ports.loads)
	}
}

func TestGetCallChainIncludesEventsAndPortFlowByDefault(t *testing.T) {
	reader := &fakeCallChainReader{}
	ports := &fakePortFlowLoader{}
	server := &Server{callChain: reader, callChainPortFlow: ports}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/call-chain/x", nil)
	server.GetCallChain(recorder, request, uuid.New(), api.GetCallChainParams{})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", recorder.Code)
	}
	var detail api.CallChainDetail
	if err := json.Unmarshal(recorder.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Events) != 1 || detail.PortFlow == nil || len(detail.PortFlow.Rows) != 1 {
		t.Fatalf("detail = %+v, want one event and one port row", detail)
	}
	if reader.eventsLoaded != 1 || ports.loads != 1 {
		t.Fatalf("eventsLoaded = %d, portFlowLoads = %d, want 1 each", reader.eventsLoaded, ports.loads)
	}
}
