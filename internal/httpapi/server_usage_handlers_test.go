// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/serverusage"
)

type serverUsageStore struct {
	latest  *serverusage.Sample
	samples []serverusage.Sample
	from    []time.Time
}

func (s *serverUsageStore) Insert(context.Context, serverusage.Sample) error { return nil }

func (s *serverUsageStore) ListSince(_ context.Context, from time.Time) ([]serverusage.Sample, error) {
	s.from = append(s.from, from)
	return s.samples, nil
}

func (s *serverUsageStore) Latest(context.Context) (*serverusage.Sample, error) {
	return s.latest, nil
}

func (s *serverUsageStore) DeleteBefore(context.Context, time.Time) (int64, error) {
	return 0, nil
}

func TestServerUsageHandlerReturnsSnapshot(t *testing.T) {
	now := time.Now().UTC()
	sample := serverusage.Sample{
		SampledAt: now.Add(-30 * time.Second), CPUUsagePct: 12.5, Load1: 0.4, Load5: 0.5, Load15: 0.6,
		MemoryUsedBytes: 100, MemoryTotalBytes: 200, MemoryUsagePct: 50,
		DiskUsedBytes: 300, DiskTotalBytes: 600, DiskUsagePct: 50,
	}
	store := &serverUsageStore{latest: &sample, samples: []serverusage.Sample{sample}}
	server := &Server{serverUsage: serverusage.New(store, nil)}
	window := 3600
	recorder := httptest.NewRecorder()
	server.GetServerUsage(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/server-usage", nil), api.GetServerUsageParams{WindowSec: &window})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var body api.ServerUsageSnapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.WindowSec != 3600 || body.SampleIntervalSec != 30 || body.RetentionSec != 259200 {
		t.Fatalf("snapshot metadata = %+v", body)
	}
	if body.Latest == nil || body.Latest.CPUUsagePct != 12.5 || body.Latest.MemoryUsagePct != 50 {
		t.Fatalf("latest = %+v", body.Latest)
	}
	if len(body.Samples) != 1 || body.Samples[0].DiskUsagePct != 50 {
		t.Fatalf("samples = %+v", body.Samples)
	}
}

func TestServerUsageHandlerDefaultsWindowAndHandlesMissingService(t *testing.T) {
	store := &serverUsageStore{}
	server := &Server{serverUsage: serverusage.New(store, nil)}
	recorder := httptest.NewRecorder()
	server.GetServerUsage(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/server-usage", nil), api.GetServerUsageParams{})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var body api.ServerUsageSnapshot
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.WindowSec != 3600 || body.Latest != nil || body.Samples == nil {
		t.Fatalf("default snapshot = %+v", body)
	}

	recorder = httptest.NewRecorder()
	(&Server{}).GetServerUsage(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/server-usage", nil), api.GetServerUsageParams{})
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing service status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}
