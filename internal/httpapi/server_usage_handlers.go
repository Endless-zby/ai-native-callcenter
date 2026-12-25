// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net/http"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/serverusage"
)

// GetServerUsage returns the latest server usage sample and the downsampled
// history for the requested window.
func (s *Server) GetServerUsage(w http.ResponseWriter, r *http.Request, params api.GetServerUsageParams) {
	if s.serverUsage == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "server usage is unavailable", nil)
		return
	}
	windowSec := 3600
	if params.WindowSec != nil {
		windowSec = *params.WindowSec
	}
	snapshot, err := s.serverUsage.Snapshot(r.Context(), windowSec)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "server usage storage unavailable", nil)
		return
	}
	writeJSON(w, http.StatusOK, apiServerUsageSnapshot(snapshot))
}

func apiServerUsageSnapshot(snapshot serverusage.Snapshot) api.ServerUsageSnapshot {
	out := api.ServerUsageSnapshot{
		WindowSec:         snapshot.WindowSec,
		SampleIntervalSec: snapshot.SampleIntervalSec,
		RetentionSec:      snapshot.RetentionSec,
		Samples:           make([]api.ServerUsageSample, 0, len(snapshot.Samples)),
	}
	if snapshot.Latest != nil {
		latest := apiServerUsageSample(*snapshot.Latest)
		out.Latest = &latest
	}
	for _, sample := range snapshot.Samples {
		out.Samples = append(out.Samples, apiServerUsageSample(sample))
	}
	return out
}

func apiServerUsageSample(sample serverusage.Sample) api.ServerUsageSample {
	return api.ServerUsageSample{
		SampledAt:        sample.SampledAt.UTC(),
		CPUUsagePct:      float32(sample.CPUUsagePct),
		Load1:            float32(sample.Load1),
		Load5:            float32(sample.Load5),
		Load15:           float32(sample.Load15),
		MemoryUsedBytes:  sample.MemoryUsedBytes,
		MemoryTotalBytes: sample.MemoryTotalBytes,
		MemoryUsagePct:   float32(sample.MemoryUsagePct),
		DiskUsedBytes:    sample.DiskUsedBytes,
		DiskTotalBytes:   sample.DiskTotalBytes,
		DiskUsagePct:     float32(sample.DiskUsagePct),
	}
}
