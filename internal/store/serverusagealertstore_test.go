// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
	"github.com/rasonyang/ai-native-callcenter/internal/serverusage"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

func TestServerUsageAlertStorePersistsConfigDeliveriesAndRateLimit(t *testing.T) {
	ctx := context.Background()
	dsn := scratchDB(t)
	db := openScratch(t, dsn)
	gooseFor(t)
	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)

	alerts := st.ServerUsageAlerts()
	cfg, err := alerts.AlertConfig(ctx)
	if err != nil {
		t.Fatalf("default config: %v", err)
	}
	if cfg.Revision != 1 || cfg.IsEnabled || cfg.CPUThresholdPct != 90 || cfg.MemThresholdPct != 90 ||
		cfg.DiskThresholdPct != 90 || len(cfg.Channels) != 0 || len(cfg.BreachedMetrics) != 0 {
		t.Fatalf("default config = %+v", cfg)
	}

	cfg.IsEnabled = true
	cfg.CPUThresholdPct = 80
	cfg.Channels = []serverusage.AlertChannel{serverusage.AlertChannelSMS}
	cfg.SMSRecipients = []string{"13800138000"}
	saved, err := alerts.SaveAlertConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("save config: %v", err)
	}
	if saved.Revision != 2 || !saved.IsEnabled || saved.CPUThresholdPct != 80 ||
		len(saved.Channels) != 1 || saved.Channels[0] != serverusage.AlertChannelSMS ||
		len(saved.SMSRecipients) != 1 || saved.SMSRecipients[0] != "13800138000" {
		t.Fatalf("saved config = %+v", saved)
	}

	at := time.Now().UTC().Truncate(time.Second)
	sampledAt := at.Add(-time.Second)
	deliveryID := uuid.Must(uuid.NewV7())
	delivery := serverusage.AlertDelivery{
		ID: deliveryID, Channel: serverusage.AlertChannelSMS, Recipient: "13800138000",
		Status: serverusage.AlertDeliveryStatusPending, CreatedAt: at, UpdatedAt: at, NextAttemptAt: at,
		SMSContent: "服务器资源告警：CPU 使用率 85.00% 已达到阈值 80%，请及时处理。",
		Metric:     serverusage.AlertMetricCPU, UsagePct: 85, ThresholdPct: 80, SampledAt: &sampledAt,
	}
	if err := alerts.RecordAlertState(ctx, saved.Revision, []serverusage.AlertMetric{serverusage.AlertMetricCPU}, []serverusage.AlertDelivery{delivery}); err != nil {
		t.Fatalf("record alert state: %v", err)
	}
	updated, err := alerts.AlertConfig(ctx)
	if err != nil {
		t.Fatalf("read config after breach: %v", err)
	}
	if len(updated.BreachedMetrics) != 1 || updated.BreachedMetrics[0] != serverusage.AlertMetricCPU {
		t.Fatalf("breached metrics = %+v", updated.BreachedMetrics)
	}
	if err := alerts.RecordAlertState(ctx, saved.Revision-1, nil, nil); !errors.Is(err, serverusage.ErrAlertConflict) {
		t.Fatalf("stale record error = %v, want ErrAlertConflict", err)
	}

	saved.CPUThresholdPct = 85
	next, err := alerts.SaveAlertConfig(ctx, saved)
	if err != nil {
		t.Fatalf("update config: %v", err)
	}
	if next.Revision != 3 || len(next.BreachedMetrics) != 0 || next.CPUThresholdPct != 85 {
		t.Fatalf("updated config = %+v", next)
	}
	if _, err := alerts.SaveAlertConfig(ctx, saved); !errors.Is(err, serverusage.ErrAlertConflict) {
		t.Fatalf("stale save error = %v, want ErrAlertConflict", err)
	}
	deliveries, err := alerts.AlertDeliveries(ctx)
	if err != nil {
		t.Fatalf("list deliveries: %v", err)
	}
	if len(deliveries) != 1 || deliveries[0].ID != deliveryID ||
		deliveries[0].Status != serverusage.AlertDeliveryStatusCancelled ||
		deliveries[0].Metric != serverusage.AlertMetricCPU || deliveries[0].UsagePct != 85 ||
		deliveries[0].ThresholdPct != 80 || deliveries[0].SampledAt == nil ||
		!deliveries[0].SampledAt.Equal(sampledAt) {
		t.Fatalf("deliveries after config update = %+v", deliveries)
	}

	testDelivery := serverusage.AlertDelivery{
		ID: uuid.Must(uuid.NewV7()), Channel: serverusage.AlertChannelSMS, Recipient: "13800138000",
		IsTest: true, Status: serverusage.AlertDeliveryStatusPending,
		CreatedAt: at, UpdatedAt: at, NextAttemptAt: at, SMSContent: "test",
	}
	secondTestDelivery := testDelivery
	secondTestDelivery.ID = uuid.Must(uuid.NewV7())
	secondTestDelivery.NextAttemptAt = at.Add(2 * time.Minute)
	if err := alerts.EnqueueAlertTest(ctx, next.Revision, []serverusage.AlertDelivery{testDelivery}, at); err != nil {
		t.Fatalf("enqueue test: %v", err)
	}
	if err := alerts.EnqueueAlertTest(ctx, next.Revision, []serverusage.AlertDelivery{secondTestDelivery}, at.Add(30*time.Second)); !errors.Is(err, serverusage.ErrAlertRateLimited) {
		t.Fatalf("rate limited test error = %v, want ErrAlertRateLimited", err)
	}
	if err := alerts.EnqueueAlertTest(ctx, next.Revision, []serverusage.AlertDelivery{secondTestDelivery}, at.Add(2*time.Minute)); err != nil {
		t.Fatalf("enqueue test after rate limit: %v", err)
	}

	claimed, err := alerts.ClaimAlertDelivery(ctx, at.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("claim delivery: %v", err)
	}
	if claimed.ID != testDelivery.ID || claimed.Status != serverusage.AlertDeliveryStatusSending || claimed.Attempts != 1 {
		t.Fatalf("claimed delivery = %+v", claimed)
	}
	claimed.Status = serverusage.AlertDeliveryStatusAccepted
	claimed.ProviderMessageID = "msg-1"
	claimed.UpdatedAt = at.Add(2*time.Minute + time.Second)
	if err := alerts.FinishAlertDelivery(ctx, claimed); err != nil {
		t.Fatalf("finish delivery: %v", err)
	}
	done, err := alerts.ClaimAlertDelivery(ctx, at.Add(2*time.Minute+2*time.Second))
	if err != nil {
		t.Fatalf("claim next delivery: %v", err)
	}
	if done.ID != secondTestDelivery.ID || done.Attempts != 1 {
		t.Fatalf("second claimed delivery = %+v", done)
	}
	if _, err := alerts.ClaimAlertDelivery(ctx, at.Add(4*time.Minute)); !errors.Is(err, serverusage.ErrNoAlertDelivery) {
		t.Fatalf("empty claim error = %v, want ErrNoAlertDelivery", err)
	}

	// Enabling DSH requires its notification destination.
	dshConfig := next
	dshConfig.Revision = 0
	dshConfig.Channels = []serverusage.AlertChannel{serverusage.AlertChannelDSHWorkbench}
	dshConfig.SMSRecipients = nil
	dshConfig.DSHRecipients = []string{"ALL"}
	dshConfig.DSHNotification = tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll, ChannelCode: "10190"}
	dshSaved, err := alerts.SaveAlertConfig(ctx, dshConfig)
	if err != nil {
		t.Fatalf("save DSH config: %v", err)
	}
	if dshSaved.DSHNotification.TargetType != tasknotify.DSHTargetAll ||
		dshSaved.DSHNotification.ChannelCode != "10190" ||
		len(dshSaved.DSHRecipients) != 1 || dshSaved.DSHRecipients[0] != "ALL" {
		t.Fatalf("saved DSH config = %+v", dshSaved)
	}
}
