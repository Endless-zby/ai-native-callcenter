// SPDX-License-Identifier: Apache-2.0

package serverusage

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

type fakeAlertStore struct {
	config           AlertConfig
	saved            []AlertConfig
	recordRevisions  []int64
	recordBreached   [][]AlertMetric
	recordDeliveries [][]AlertDelivery
	conflictOnce     bool
	configErr        error
	testErr          error
	deliveries       []AlertDelivery
	claimed          AlertDelivery
	claimErr         error
	finished         []AlertDelivery
	finishErr        error
}

func (s *fakeAlertStore) AlertConfig(context.Context) (AlertConfig, error) {
	if s.configErr != nil {
		return AlertConfig{}, s.configErr
	}
	return s.config, nil
}

func (s *fakeAlertStore) SaveAlertConfig(_ context.Context, cfg AlertConfig) (AlertConfig, error) {
	cfg.BreachedMetrics = nil
	cfg.Revision = s.config.Revision + 1
	s.saved = append(s.saved, cfg)
	s.config = cfg
	return cfg, nil
}

func (s *fakeAlertStore) RecordAlertState(_ context.Context, revision int64, breached []AlertMetric, deliveries []AlertDelivery) error {
	if s.conflictOnce {
		s.conflictOnce = false
		s.config.Revision++
		s.config.BreachedMetrics = nil
		return ErrAlertConflict
	}
	s.recordRevisions = append(s.recordRevisions, revision)
	s.recordBreached = append(s.recordBreached, append([]AlertMetric{}, breached...))
	s.recordDeliveries = append(s.recordDeliveries, append([]AlertDelivery{}, deliveries...))
	s.config.BreachedMetrics = append([]AlertMetric{}, breached...)
	return nil
}

func (s *fakeAlertStore) AlertDeliveries(context.Context) ([]AlertDelivery, error) {
	return s.deliveries, nil
}

func (s *fakeAlertStore) EnqueueAlertTest(_ context.Context, _ int64, deliveries []AlertDelivery, _ time.Time) error {
	if s.testErr != nil {
		return s.testErr
	}
	s.deliveries = append(deliveries, s.deliveries...)
	return nil
}

func (s *fakeAlertStore) ClaimAlertDelivery(context.Context, time.Time) (AlertDelivery, error) {
	if s.claimErr != nil {
		return AlertDelivery{}, s.claimErr
	}
	return s.claimed, nil
}

func (s *fakeAlertStore) FinishAlertDelivery(_ context.Context, delivery AlertDelivery) error {
	s.finished = append(s.finished, delivery)
	return s.finishErr
}

type fakeAlertSender struct {
	notices []tasknotify.Notice
	message string
	err     error
}

func (s *fakeAlertSender) Send(_ context.Context, notice tasknotify.Notice) (string, error) {
	s.notices = append(s.notices, notice)
	return s.message, s.err
}

func alertTestChannels() map[AlertChannel]tasknotify.Sender {
	return map[AlertChannel]tasknotify.Sender{
		AlertChannelSMS:          &fakeAlertSender{},
		AlertChannelDSHWorkbench: &fakeAlertSender{},
	}
}

func alertTestConfig() AlertConfig {
	return AlertConfig{
		Revision: 2, IsEnabled: true,
		CPUThresholdPct: 80, MemThresholdPct: 90, DiskThresholdPct: 0,
		Channels:        []AlertChannel{AlertChannelSMS, AlertChannelDSHWorkbench},
		SMSRecipients:   []string{"13800138000"},
		DSHRecipients:   []string{"2078974"},
		DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"},
	}
}

func TestEvaluateAlertsOnCrossingOnceUntilCleared(t *testing.T) {
	store := &fakeAlertStore{config: alertTestConfig()}
	service := NewAlerts(store, alertTestChannels())
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return at }
	sample := Sample{SampledAt: at, CPUUsagePct: 85, MemoryUsagePct: 50, DiskUsagePct: 99}

	if err := service.Evaluate(context.Background(), sample); err != nil {
		t.Fatalf("Evaluate crossing: %v", err)
	}
	if len(store.recordRevisions) != 1 || store.recordRevisions[0] != 2 {
		t.Fatalf("record revisions = %v, want [2]", store.recordRevisions)
	}
	if got := store.recordBreached[0]; len(got) != 1 || got[0] != AlertMetricCPU {
		t.Fatalf("breached = %v, want [CPU]; disk threshold 0 must stay off", got)
	}
	deliveries := store.recordDeliveries[0]
	if len(deliveries) != 2 {
		t.Fatalf("deliveries = %+v, want one SMS and one DSH", deliveries)
	}
	sms, dsh := deliveries[0], deliveries[1]
	if sms.Channel != AlertChannelSMS || sms.Recipient != "13800138000" || sms.Metric != AlertMetricCPU {
		t.Fatalf("SMS delivery = %+v", sms)
	}
	if sms.UsagePct != 85 || sms.ThresholdPct != 80 || sms.SampledAt == nil || !sms.SampledAt.Equal(at) {
		t.Fatalf("SMS metric fields = %+v", sms)
	}
	if !strings.Contains(sms.SMSContent, "CPU 使用率 85.00%") || !strings.Contains(sms.SMSContent, "阈值 80%") {
		t.Fatalf("SMS content = %q", sms.SMSContent)
	}
	if dsh.Channel != AlertChannelDSHWorkbench || dsh.Recipient != "2078974" || dsh.SMSContent != "" {
		t.Fatalf("DSH delivery = %+v", dsh)
	}
	if dsh.DSHNotification.ChannelCode != "10190" || dsh.DSHNotification.TargetType != tasknotify.DSHTargetUser {
		t.Fatalf("DSH destination = %+v", dsh.DSHNotification)
	}
	if !strings.Contains(dsh.DSHNotification.Title, "CPU 使用率") || !strings.Contains(dsh.DSHNotification.Text, "采样时间：") {
		t.Fatalf("DSH content = %q / %q", dsh.DSHNotification.Title, dsh.DSHNotification.Text)
	}

	// Still above the threshold: no repeat notification.
	stillBreached := sample
	stillBreached.CPUUsagePct = 82
	if err := service.Evaluate(context.Background(), stillBreached); err != nil {
		t.Fatalf("Evaluate still breached: %v", err)
	}
	if len(store.recordRevisions) != 1 {
		t.Fatalf("record calls = %d, want 1 while the metric stays breached", len(store.recordRevisions))
	}

	// Back below the threshold: clears the breached state without notifying.
	recovered := sample
	recovered.CPUUsagePct = 40
	if err := service.Evaluate(context.Background(), recovered); err != nil {
		t.Fatalf("Evaluate recovered: %v", err)
	}
	if len(store.recordRevisions) != 2 || len(store.recordBreached[1]) != 0 || len(store.recordDeliveries[1]) != 0 {
		t.Fatalf("recovery record = %v / %v", store.recordBreached, store.recordDeliveries)
	}

	// Crossing again notifies again.
	if err := service.Evaluate(context.Background(), sample); err != nil {
		t.Fatalf("Evaluate second crossing: %v", err)
	}
	if len(store.recordRevisions) != 3 || len(store.recordDeliveries[2]) != 2 {
		t.Fatalf("second crossing deliveries = %d, want 2", len(store.recordDeliveries[2]))
	}
}

func TestEvaluateAlertsEveryNewlyBreachedMetricAndRetriesConflict(t *testing.T) {
	cfg := alertTestConfig()
	cfg.MemThresholdPct = 90
	cfg.DiskThresholdPct = 80
	store := &fakeAlertStore{config: cfg, conflictOnce: true}
	service := NewAlerts(store, alertTestChannels())
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return at }
	sample := Sample{SampledAt: at, CPUUsagePct: 90, MemoryUsagePct: 95, DiskUsagePct: 50}

	if err := service.Evaluate(context.Background(), sample); err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if len(store.recordRevisions) != 1 || store.recordRevisions[0] != 3 {
		t.Fatalf("record revisions = %v, want retry at revision 3", store.recordRevisions)
	}
	deliveries := store.recordDeliveries[0]
	if len(deliveries) != 4 {
		t.Fatalf("deliveries = %d, want 2 metrics × 2 channels", len(deliveries))
	}
	metrics := []AlertMetric{deliveries[0].Metric, deliveries[1].Metric, deliveries[2].Metric, deliveries[3].Metric}
	want := []AlertMetric{AlertMetricCPU, AlertMetricCPU, AlertMetricMemory, AlertMetricMemory}
	for index := range want {
		if metrics[index] != want[index] {
			t.Fatalf("delivery metrics = %v, want %v", metrics, want)
		}
	}
}

func TestEvaluateSkipsDisabledConfig(t *testing.T) {
	cfg := alertTestConfig()
	cfg.IsEnabled = false
	store := &fakeAlertStore{config: cfg}
	service := NewAlerts(store, alertTestChannels())
	sample := Sample{SampledAt: time.Now().UTC(), CPUUsagePct: 100}
	if err := service.Evaluate(context.Background(), sample); err != nil {
		t.Fatalf("Evaluate: %v", err)
	}
	if len(store.recordRevisions) != 0 {
		t.Fatalf("record calls = %d, want 0 while disabled", len(store.recordRevisions))
	}
}

func TestSaveAlertConfigValidation(t *testing.T) {
	valid := AlertConfig{
		IsEnabled: true, CPUThresholdPct: 90, MemThresholdPct: 90, DiskThresholdPct: 90,
		Channels:      []AlertChannel{AlertChannelSMS},
		SMSRecipients: []string{"+86 13800138000"},
	}
	// The valid config normalizes the number and stores it.
	store := &fakeAlertStore{config: AlertConfig{Revision: 1}}
	senders := map[AlertChannel]tasknotify.Sender{AlertChannelSMS: &fakeAlertSender{}}
	service := NewAlerts(store, senders)
	saved, err := service.SaveConfig(context.Background(), valid)
	if err != nil {
		t.Fatalf("SaveConfig valid: %v", err)
	}
	if len(store.saved) != 1 || saved.Revision != 2 {
		t.Fatalf("saved = %+v", saved)
	}
	if got := store.saved[0].SMSRecipients; len(got) != 1 || got[0] != "13800138000" {
		t.Fatalf("normalized SMS recipients = %v", got)
	}

	cases := []struct {
		name   string
		mutate func(*AlertConfig)
		field  string
		rule   string
	}{
		{"no channels", func(c *AlertConfig) { c.Channels = nil }, "channels", "INVALID_CHANNEL"},
		{"unknown channel", func(c *AlertConfig) { c.Channels = []AlertChannel{"EMAIL"} }, "channels", "INVALID_CHANNEL"},
		{"cpu too low", func(c *AlertConfig) { c.CPUThresholdPct = -1 }, "cpuThresholdPct", "OUT_OF_RANGE"},
		{"memory too high", func(c *AlertConfig) { c.MemThresholdPct = 101 }, "memoryThresholdPct", "OUT_OF_RANGE"},
		{"disk too high", func(c *AlertConfig) { c.DiskThresholdPct = 101 }, "diskThresholdPct", "OUT_OF_RANGE"},
		{"thresholds all off", func(c *AlertConfig) {
			c.CPUThresholdPct, c.MemThresholdPct, c.DiskThresholdPct = 0, 0, 0
		}, "thresholds", "THRESHOLD_REQUIRED"},
		{"bad mobile", func(c *AlertConfig) { c.SMSRecipients = []string{"12345"} }, "smsRecipients", "INVALID_MOBILE_NUMBER"},
		{"duplicate sms", func(c *AlertConfig) { c.SMSRecipients = []string{"13800138000", "13800138000"} }, "smsRecipients", "INVALID_RECIPIENTS"},
		{"no sms recipients", func(c *AlertConfig) { c.SMSRecipients = nil }, "smsRecipients", "OUT_OF_RANGE"},
		{"sms recipients without channel", func(c *AlertConfig) {
			c.Channels = []AlertChannel{AlertChannelDSHWorkbench}
			c.DSHRecipients = []string{"2078974"}
			c.DSHNotification = tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"}
		}, "smsRecipients", "INVALID_RECIPIENTS"},
		{"bad dsh channel", func(c *AlertConfig) {
			c.Channels = []AlertChannel{AlertChannelDSHWorkbench}
			c.SMSRecipients = nil
			c.DSHRecipients = []string{"2078974"}
			c.DSHNotification = tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "hotel"}
		}, "dshNotification", "INVALID_DSH_CHANNEL"},
		{"dsh all needs ALL", func(c *AlertConfig) {
			c.Channels = []AlertChannel{AlertChannelDSHWorkbench}
			c.SMSRecipients = nil
			c.DSHRecipients = []string{"2078974"}
			c.DSHNotification = tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll, ChannelCode: "10190"}
		}, "dshRecipients", "INVALID_RECIPIENTS"},
		{"dsh user needs uid", func(c *AlertConfig) {
			c.Channels = []AlertChannel{AlertChannelDSHWorkbench}
			c.SMSRecipients = nil
			c.DSHRecipients = []string{"not-a-uid"}
			c.DSHNotification = tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"}
		}, "dshRecipients", "INVALID_DSH_UID"},
		{"channel not configured", func(c *AlertConfig) {
			c.Channels = []AlertChannel{AlertChannelSMS, AlertChannelDSHWorkbench}
			c.DSHRecipients = []string{"2078974"}
			c.DSHNotification = tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"}
		}, "channels", "CHANNEL_NOT_CONFIGURED"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := valid
			cfg.Channels = append([]AlertChannel{}, valid.Channels...)
			cfg.SMSRecipients = append([]string{}, valid.SMSRecipients...)
			testCase.mutate(&cfg)
			store := &fakeAlertStore{config: AlertConfig{Revision: 1}}
			service := NewAlerts(store, senders)
			_, err := service.SaveConfig(context.Background(), cfg)
			var invalid *ValidationError
			if !errors.As(err, &invalid) || invalid.Field != testCase.field || invalid.Rule != testCase.rule {
				t.Fatalf("SaveConfig error = %v, want %s/%s", err, testCase.field, testCase.rule)
			}
			if len(store.saved) != 0 {
				t.Fatalf("rejected config was saved: %+v", store.saved)
			}
		})
	}

	// Disabled with all thresholds off is allowed.
	disabled := valid
	disabled.IsEnabled = false
	disabled.CPUThresholdPct, disabled.MemThresholdPct, disabled.DiskThresholdPct = 0, 0, 0
	store = &fakeAlertStore{config: AlertConfig{Revision: 1}}
	if _, err := NewAlerts(store, senders).SaveConfig(context.Background(), disabled); err != nil {
		t.Fatalf("SaveConfig disabled with zero thresholds: %v", err)
	}
}

func TestTestNotificationValidatesAndEnqueues(t *testing.T) {
	store := &fakeAlertStore{config: alertTestConfig()}
	service := NewAlerts(store, alertTestChannels())
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return at }

	deliveries, err := service.Test(context.Background())
	if err != nil {
		t.Fatalf("Test: %v", err)
	}
	if len(deliveries) != 2 || len(store.deliveries) != 2 {
		t.Fatalf("test deliveries = %+v", deliveries)
	}
	if !deliveries[0].IsTest || deliveries[0].Metric != "" || deliveries[0].SampledAt != nil ||
		deliveries[0].SMSContent != alertTestSMSText {
		t.Fatalf("test SMS delivery = %+v", deliveries[0])
	}
	if !deliveries[1].IsTest || deliveries[1].DSHNotification.Title != alertTestDSHTitle ||
		deliveries[1].DSHNotification.Text != alertTestDSHText {
		t.Fatalf("test DSH delivery = %+v", deliveries[1])
	}

	store.testErr = ErrAlertRateLimited
	if _, err := service.Test(context.Background()); !errors.Is(err, ErrAlertRateLimited) {
		t.Fatalf("Test rate-limited error = %v", err)
	}

	store = &fakeAlertStore{config: AlertConfig{Revision: 1}}
	if _, err := NewAlerts(store, alertTestChannels()).Test(context.Background()); err == nil {
		t.Fatal("Test accepted an empty channel list")
	} else {
		var invalid *ValidationError
		if !errors.As(err, &invalid) || invalid.Rule != "INVALID_CHANNEL" {
			t.Fatalf("Test empty channels error = %v", err)
		}
	}

	store = &fakeAlertStore{config: alertTestConfig()}
	if _, err := NewAlerts(store, map[AlertChannel]tasknotify.Sender{}).Test(context.Background()); err == nil {
		t.Fatal("Test accepted unconfigured senders")
	} else {
		var invalid *ValidationError
		if !errors.As(err, &invalid) || invalid.Rule != "CHANNEL_NOT_CONFIGURED" {
			t.Fatalf("Test unconfigured error = %v", err)
		}
	}

	cfg := alertTestConfig()
	cfg.DSHNotification.ChannelCode = ""
	store = &fakeAlertStore{config: cfg}
	if _, err := NewAlerts(store, alertTestChannels()).Test(context.Background()); err == nil {
		t.Fatal("Test accepted a missing DSH channel code")
	} else {
		var invalid *ValidationError
		if !errors.As(err, &invalid) || invalid.Rule != "INVALID_DSH_CHANNEL" {
			t.Fatalf("Test missing channel code error = %v", err)
		}
	}
}

func TestAlertDeliverySendsAndRetries(t *testing.T) {
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	sender := &fakeAlertSender{message: "msg-1"}
	store := &fakeAlertStore{claimed: AlertDelivery{
		ID: uuidForTest(1), Channel: AlertChannelSMS, Recipient: "13800138000",
		Attempts: 1, Status: AlertDeliveryStatusSending, SMSContent: "alert",
	}}
	service := NewAlerts(store, map[AlertChannel]tasknotify.Sender{AlertChannelSMS: sender})
	service.now = func() time.Time { return at }

	if !service.deliverOne(context.Background(), discardLogger()) {
		t.Fatal("deliverOne returned false for a due delivery")
	}
	if len(sender.notices) != 1 || sender.notices[0].SMSContent != "alert" || sender.notices[0].Recipient != "13800138000" {
		t.Fatalf("sent notices = %+v", sender.notices)
	}
	if len(store.finished) != 1 {
		t.Fatalf("finished deliveries = %d, want 1", len(store.finished))
	}
	finished := store.finished[0]
	if finished.Status != AlertDeliveryStatusAccepted || finished.ProviderMessageID != "msg-1" || finished.LastError != "" {
		t.Fatalf("accepted delivery = %+v", finished)
	}

	sender.err = &tasknotify.Failure{Code: "SMS_HTTP_503", Retryable: true}
	store.claimed.Attempts, store.claimed.Status, store.claimed.ProviderMessageID = 1, AlertDeliveryStatusSending, ""
	if !service.deliverOne(context.Background(), discardLogger()) {
		t.Fatal("deliverOne returned false on retryable failure")
	}
	retried := store.finished[1]
	if retried.Status != AlertDeliveryStatusPending || retried.LastError != "SMS_HTTP_503" ||
		!retried.NextAttemptAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("retryable delivery = %+v", retried)
	}

	sender.err = &tasknotify.Failure{Code: "SMS_UNKNOWN", IsUnknown: true}
	store.claimed.Attempts, store.claimed.Status = 1, AlertDeliveryStatusSending
	if !service.deliverOne(context.Background(), discardLogger()) {
		t.Fatal("deliverOne returned false on unknown outcome")
	}
	if got := store.finished[2]; got.Status != AlertDeliveryStatusUnknown || got.LastError != "SMS_UNKNOWN" {
		t.Fatalf("unknown delivery = %+v", got)
	}

	store.claimErr = ErrNoAlertDelivery
	if service.deliverOne(context.Background(), discardLogger()) {
		t.Fatal("deliverOne claimed after ErrNoAlertDelivery")
	}
}

func uuidForTest(index byte) uuid.UUID {
	var id uuid.UUID
	id[15] = index
	return id
}
