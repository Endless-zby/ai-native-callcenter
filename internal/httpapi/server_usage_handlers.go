// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"net/http"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/serverusage"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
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

// GetServerUsageAlertConfig returns the alert thresholds, channels, recipients
// and breached metrics, plus the channels this deployment can send with.
func (s *Server) GetServerUsageAlertConfig(w http.ResponseWriter, r *http.Request) {
	if !s.hasServerUsageAlerts(w) {
		return
	}
	cfg, err := s.serverUsageAlerts.Config(r.Context())
	if err != nil {
		writeServerUsageAlertError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiServerUsageAlertConfig(cfg, s.serverUsageAlerts.AvailableChannels()))
}

// UpdateServerUsageAlertConfig saves the alert configuration.
func (s *Server) UpdateServerUsageAlertConfig(w http.ResponseWriter, r *http.Request) {
	if !s.hasServerUsageAlerts(w) {
		return
	}
	var body api.ServerUsageAlertConfigWrite
	if !decode(w, r, &body) {
		return
	}
	cfg := serverusage.AlertConfig{
		IsEnabled:        body.IsEnabled != nil && *body.IsEnabled,
		CPUThresholdPct:  body.CPUThresholdPct,
		MemThresholdPct:  body.MemoryThresholdPct,
		DiskThresholdPct: body.DiskThresholdPct,
	}
	if body.Revision != nil {
		cfg.Revision = int64(*body.Revision)
	}
	for _, channel := range body.Channels {
		cfg.Channels = append(cfg.Channels, serverusage.AlertChannel(channel))
	}
	if body.SMSRecipients != nil {
		cfg.SMSRecipients = append([]string(nil), (*body.SMSRecipients)...)
	}
	if body.DSHRecipients != nil {
		cfg.DSHRecipients = append([]string(nil), (*body.DSHRecipients)...)
	}
	if body.DSHNotification != nil {
		cfg.DSHNotification = tasknotify.DSHNotification{
			TargetType:  tasknotify.DSHTarget(body.DSHNotification.TargetType),
			ChannelCode: body.DSHNotification.ChannelCode,
		}
	}
	saved, err := s.serverUsageAlerts.SaveConfig(r.Context(), cfg)
	if err != nil {
		writeServerUsageAlertError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiServerUsageAlertConfig(saved, s.serverUsageAlerts.AvailableChannels()))
}

// TestServerUsageAlertNotification enqueues one synthetic alert per configured
// channel and recipient.
func (s *Server) TestServerUsageAlertNotification(w http.ResponseWriter, r *http.Request) {
	if !s.hasServerUsageAlerts(w) {
		return
	}
	deliveries, err := s.serverUsageAlerts.Test(r.Context())
	if err != nil {
		writeServerUsageAlertError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, apiServerUsageAlertDeliveries(deliveries))
}

// ListServerUsageAlertDeliveries returns the most recent alert deliveries.
func (s *Server) ListServerUsageAlertDeliveries(w http.ResponseWriter, r *http.Request) {
	if !s.hasServerUsageAlerts(w) {
		return
	}
	deliveries, err := s.serverUsageAlerts.Deliveries(r.Context())
	if err != nil {
		writeServerUsageAlertError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, apiServerUsageAlertDeliveries(deliveries))
}

func (s *Server) hasServerUsageAlerts(w http.ResponseWriter) bool {
	if s.serverUsageAlerts != nil {
		return true
	}
	writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "server usage alerts are unavailable", nil)
	return false
}

func apiServerUsageAlertConfig(cfg serverusage.AlertConfig, available []serverusage.AlertChannel) api.ServerUsageAlertConfig {
	out := api.ServerUsageAlertConfig{
		Revision:           int(cfg.Revision),
		IsEnabled:          cfg.IsEnabled,
		CPUThresholdPct:    cfg.CPUThresholdPct,
		MemoryThresholdPct: cfg.MemThresholdPct,
		DiskThresholdPct:   cfg.DiskThresholdPct,
		Channels:           make([]api.ServerUsageAlertChannel, 0, len(cfg.Channels)),
		SMSRecipients:      append([]string{}, cfg.SMSRecipients...),
		DSHRecipients:      append([]string{}, cfg.DSHRecipients...),
		BreachedMetrics:    make([]api.ServerUsageAlertMetric, 0, len(cfg.BreachedMetrics)),
		AvailableChannels:  make([]api.ServerUsageAlertChannel, 0, len(available)),
		LastTestAt:         cfg.LastTestAt,
		UpdatedAt:          cfg.UpdatedAt,
	}
	for _, channel := range cfg.Channels {
		out.Channels = append(out.Channels, api.ServerUsageAlertChannel(channel))
	}
	for _, metric := range cfg.BreachedMetrics {
		out.BreachedMetrics = append(out.BreachedMetrics, api.ServerUsageAlertMetric(metric))
	}
	for _, channel := range available {
		out.AvailableChannels = append(out.AvailableChannels, api.ServerUsageAlertChannel(channel))
	}
	if cfg.DSHNotification.TargetType != "" || cfg.DSHNotification.ChannelCode != "" {
		out.DSHNotification = &api.ServerUsageAlertDSHNotification{
			TargetType:  api.ServerUsageAlertDSHNotificationTargetType(cfg.DSHNotification.TargetType),
			ChannelCode: cfg.DSHNotification.ChannelCode,
		}
	}
	return out
}

func apiServerUsageAlertDeliveries(deliveries []serverusage.AlertDelivery) api.ServerUsageAlertDeliveryList {
	items := make([]api.ServerUsageAlertDelivery, 0, len(deliveries))
	for _, delivery := range deliveries {
		row := api.ServerUsageAlertDelivery{
			DeliveryID: delivery.ID,
			Channel:    api.ServerUsageAlertChannel(delivery.Channel),
			Recipient:  delivery.Recipient,
			IsTest:     delivery.IsTest,
			Status:     api.ServerUsageAlertDeliveryStatus(delivery.Status),
			Attempts:   delivery.Attempts,
			CreatedAt:  delivery.CreatedAt,
			UpdatedAt:  delivery.UpdatedAt,
		}
		if delivery.ProviderMessageID != "" {
			row.ProviderMessageID = &delivery.ProviderMessageID
		}
		if delivery.LastError != "" {
			row.LastError = &delivery.LastError
		}
		if delivery.Metric != "" {
			metric := api.ServerUsageAlertMetric(delivery.Metric)
			usage := float32(delivery.UsagePct)
			threshold := delivery.ThresholdPct
			row.Metric, row.UsagePct, row.ThresholdPct = &metric, &usage, &threshold
			row.SampledAt = delivery.SampledAt
		}
		items = append(items, row)
	}
	return api.ServerUsageAlertDeliveryList{Items: items}
}

func writeServerUsageAlertError(w http.ResponseWriter, err error) {
	var invalid *serverusage.ValidationError
	switch {
	case errors.As(err, &invalid):
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid server usage alert config", map[string]any{
			"field": invalid.Field, "rule": invalid.Rule,
		})
	case errors.Is(err, serverusage.ErrAlertRateLimited):
		writeError(w, http.StatusTooManyRequests, CodeRateLimited, "a test was recently requested", nil)
	case errors.Is(err, serverusage.ErrAlertConflict):
		writeError(w, http.StatusConflict, CodeConflict, "server usage alert config changed", nil)
	default:
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "server usage alert storage unavailable", nil)
	}
}
