// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/serverusage"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

type handlerAlertStore struct {
	config     serverusage.AlertConfig
	saved      *serverusage.AlertConfig
	deliveries []serverusage.AlertDelivery
	testErr    error
}

func (s *handlerAlertStore) AlertConfig(context.Context) (serverusage.AlertConfig, error) {
	return s.config, nil
}

func (s *handlerAlertStore) SaveAlertConfig(_ context.Context, cfg serverusage.AlertConfig) (serverusage.AlertConfig, error) {
	s.saved = &cfg
	saved := cfg
	saved.Revision++
	saved.BreachedMetrics = nil
	s.config = saved
	return saved, nil
}

func (s *handlerAlertStore) RecordAlertState(context.Context, int64, []serverusage.AlertMetric, []serverusage.AlertDelivery) error {
	return nil
}

func (s *handlerAlertStore) AlertDeliveries(context.Context) ([]serverusage.AlertDelivery, error) {
	return s.deliveries, nil
}

func (s *handlerAlertStore) EnqueueAlertTest(_ context.Context, _ int64, deliveries []serverusage.AlertDelivery, _ time.Time) error {
	if s.testErr != nil {
		return s.testErr
	}
	s.deliveries = append(deliveries, s.deliveries...)
	return nil
}

func (s *handlerAlertStore) ClaimAlertDelivery(context.Context, time.Time) (serverusage.AlertDelivery, error) {
	return serverusage.AlertDelivery{}, serverusage.ErrNoAlertDelivery
}

func (s *handlerAlertStore) FinishAlertDelivery(context.Context, serverusage.AlertDelivery) error {
	return nil
}

type handlerAlertSender struct{}

func (handlerAlertSender) Send(context.Context, tasknotify.Notice) (string, error) { return "", nil }

func newAlertTestServer(store *handlerAlertStore) *Server {
	channels := map[serverusage.AlertChannel]tasknotify.Sender{
		serverusage.AlertChannelSMS:          handlerAlertSender{},
		serverusage.AlertChannelDSHWorkbench: handlerAlertSender{},
	}
	return &Server{serverUsageAlerts: serverusage.NewAlerts(store, channels)}
}

func TestServerUsageAlertConfigHandlers(t *testing.T) {
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	store := &handlerAlertStore{config: serverusage.AlertConfig{
		Revision: 3, IsEnabled: true,
		CPUThresholdPct: 85, MemThresholdPct: 90, DiskThresholdPct: 95,
		Channels:        []serverusage.AlertChannel{serverusage.AlertChannelSMS, serverusage.AlertChannelDSHWorkbench},
		SMSRecipients:   []string{"13800138000"},
		DSHRecipients:   []string{"2078974"},
		DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"},
		BreachedMetrics: []serverusage.AlertMetric{serverusage.AlertMetricCPU},
		LastTestAt:      &at, UpdatedAt: at,
	}}
	server := newAlertTestServer(store)

	recorder := httptest.NewRecorder()
	server.GetServerUsageAlertConfig(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/server-usage/alert-config", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var body api.ServerUsageAlertConfig
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Revision != 3 || !body.IsEnabled || body.CPUThresholdPct != 85 || body.MemoryThresholdPct != 90 ||
		body.DiskThresholdPct != 95 || len(body.Channels) != 2 || len(body.SMSRecipients) != 1 ||
		len(body.DSHRecipients) != 1 || body.DSHNotification == nil ||
		body.DSHNotification.ChannelCode != "10190" || len(body.BreachedMetrics) != 1 ||
		body.BreachedMetrics[0] != api.ServerUsageAlertMetricCPU ||
		len(body.AvailableChannels) != 2 || body.LastTestAt == nil || !body.LastTestAt.Equal(at) {
		t.Fatalf("config response = %s", recorder.Body.String())
	}

	putBody := `{"revision":3,"isEnabled":true,"cpuThresholdPct":80,"memoryThresholdPct":0,"diskThresholdPct":95,"channels":["SMS"],"smsRecipients":["13800138000","13900139000"]}`
	recorder = httptest.NewRecorder()
	server.UpdateServerUsageAlertConfig(recorder, httptest.NewRequest(http.MethodPut, "/api/v1/server-usage/alert-config", strings.NewReader(putBody)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if store.saved == nil || store.saved.Revision != 3 || !store.saved.IsEnabled ||
		store.saved.CPUThresholdPct != 80 || store.saved.MemThresholdPct != 0 ||
		store.saved.DiskThresholdPct != 95 || len(store.saved.Channels) != 1 ||
		store.saved.Channels[0] != serverusage.AlertChannelSMS ||
		len(store.saved.SMSRecipients) != 2 || len(store.saved.DSHRecipients) != 0 {
		t.Fatalf("saved config = %+v", store.saved)
	}
	var saved api.ServerUsageAlertConfig
	if err := json.Unmarshal(recorder.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode PUT response: %v", err)
	}
	if saved.Revision != 4 || len(saved.BreachedMetrics) != 0 || len(saved.Channels) != 1 {
		t.Fatalf("PUT response = %s", recorder.Body.String())
	}

	badBody := `{"cpuThresholdPct":90,"memoryThresholdPct":90,"diskThresholdPct":90,"channels":["SMS"],"smsRecipients":["12345"]}`
	recorder = httptest.NewRecorder()
	server.UpdateServerUsageAlertConfig(recorder, httptest.NewRequest(http.MethodPut, "/api/v1/server-usage/alert-config", strings.NewReader(badBody)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid PUT status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var failure errorEnvelope
	if err := json.Unmarshal(recorder.Body.Bytes(), &failure); err != nil {
		t.Fatalf("decode error: %v", err)
	}
	if failure.Error.Code != "VALIDATION_FAILED" || failure.Error.Params["field"] != "smsRecipients" ||
		failure.Error.Params["rule"] != "INVALID_MOBILE_NUMBER" {
		t.Fatalf("validation error = %+v", failure.Error)
	}
}

func TestServerUsageAlertTestAndDeliveriesHandlers(t *testing.T) {
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	store := &handlerAlertStore{config: serverusage.AlertConfig{
		Revision: 1, CPUThresholdPct: 90, MemThresholdPct: 90, DiskThresholdPct: 90,
		Channels:      []serverusage.AlertChannel{serverusage.AlertChannelSMS},
		SMSRecipients: []string{"13800138000"},
	}}
	server := newAlertTestServer(store)

	recorder := httptest.NewRecorder()
	server.TestServerUsageAlertNotification(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/server-usage/alert-config/test-notification", nil))
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("test status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var tested api.ServerUsageAlertDeliveryList
	if err := json.Unmarshal(recorder.Body.Bytes(), &tested); err != nil {
		t.Fatalf("decode test response: %v", err)
	}
	if len(tested.Items) != 1 || !tested.Items[0].IsTest || tested.Items[0].Channel != api.ServerUsageAlertChannelSMS ||
		tested.Items[0].Metric != nil || tested.Items[0].SampledAt != nil {
		t.Fatalf("test deliveries = %+v", tested.Items)
	}

	store.testErr = serverusage.ErrAlertRateLimited
	recorder = httptest.NewRecorder()
	server.TestServerUsageAlertNotification(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/server-usage/alert-config/test-notification", nil))
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("rate limited status = %d, body = %s", recorder.Code, recorder.Body.String())
	}

	deliveryID := uuid.New()
	threshold := 90
	usage := float32(95.5)
	metric := api.ServerUsageAlertMetricCPU
	store.deliveries = []serverusage.AlertDelivery{{
		ID: deliveryID, Channel: serverusage.AlertChannelDSHWorkbench, Recipient: "2078974",
		Status: serverusage.AlertDeliveryStatusFailed, Attempts: 2, CreatedAt: at, UpdatedAt: at,
		LastError: "DSH_MCP_HTTP_500", Metric: serverusage.AlertMetricCPU, UsagePct: 95.5,
		ThresholdPct: 90, SampledAt: &at,
	}}
	recorder = httptest.NewRecorder()
	server.ListServerUsageAlertDeliveries(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/server-usage/alert-config/deliveries", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("deliveries status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var listed api.ServerUsageAlertDeliveryList
	if err := json.Unmarshal(recorder.Body.Bytes(), &listed); err != nil {
		t.Fatalf("decode deliveries: %v", err)
	}
	if len(listed.Items) != 1 || listed.Items[0].DeliveryID != deliveryID ||
		listed.Items[0].Metric == nil || *listed.Items[0].Metric != metric ||
		listed.Items[0].UsagePct == nil || *listed.Items[0].UsagePct != usage ||
		listed.Items[0].ThresholdPct == nil || *listed.Items[0].ThresholdPct != threshold ||
		listed.Items[0].SampledAt == nil || !listed.Items[0].SampledAt.Equal(at) ||
		listed.Items[0].LastError == nil || *listed.Items[0].LastError != "DSH_MCP_HTTP_500" {
		t.Fatalf("delivery response = %+v", listed.Items)
	}

	recorder = httptest.NewRecorder()
	(&Server{}).GetServerUsageAlertConfig(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/server-usage/alert-config", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing service status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}
