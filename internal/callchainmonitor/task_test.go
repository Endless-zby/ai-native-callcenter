// SPDX-License-Identifier: Apache-2.0

package callchainmonitor

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

type monitorTestSender struct{}

func (monitorTestSender) Send(context.Context, tasknotify.Notice) (string, error) {
	return "", nil
}

func TestMonitorValidation(t *testing.T) {
	service := New(nil, map[Channel]tasknotify.Sender{
		ChannelSMS: monitorTestSender{}, ChannelDSHWorkbench: monitorTestSender{},
	})

	both := Task{
		Name: "Call chain", Channels: []Channel{ChannelSMS, ChannelDSHWorkbench},
		AnomalyCodes:  []string{"SIP_UPSTREAM_FAILURE", "CALLER_AUDIO_TOO_QUIET", "SIP_UPSTREAM_FAILURE"},
		SMSRecipients: []string{"13800138000"}, DSHRecipients: []string{"2078974"},
		DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"},
		ScanIntervalSec: 60, IsEnabled: true,
	}
	if err := service.validate(&both); err != nil {
		t.Fatalf("validate both channels: %v", err)
	}
	if both.Status != StatusActive || both.ScanIntervalSec != 60 ||
		!slices.Equal(both.Channels, []Channel{ChannelSMS, ChannelDSHWorkbench}) ||
		!slices.Equal(both.AnomalyCodes, []string{"CALLER_AUDIO_TOO_QUIET", "SIP_UPSTREAM_FAILURE"}) {
		t.Fatalf("normalized monitor = %+v", both)
	}
	allTypes := Task{
		Name: "All types", Channels: []Channel{ChannelSMS},
		SMSRecipients: []string{"13800138000"}, AnomalyCodes: []string{},
	}
	if err := service.validate(&allTypes); err != nil || allTypes.AnomalyCodes != nil {
		t.Fatalf("validate empty anomaly codes = %+v, %v", allTypes, err)
	}

	dshOnly := Task{
		Name: "DSH chain", Channels: []Channel{ChannelDSHWorkbench},
		DSHRecipients: []string{"ALL"},
		DSHNotification: tasknotify.DSHNotification{
			TargetType: tasknotify.DSHTargetAll, ChannelCode: "10190",
		},
		IsEnabled: false,
	}
	if err := service.validate(&dshOnly); err != nil {
		t.Fatalf("validate DSH-only monitor: %v", err)
	}
	if dshOnly.Status != StatusDisabled || dshOnly.ScanIntervalSec != DefaultScanIntervalSec ||
		dshOnly.SMSRecipients != nil {
		t.Fatalf("normalized DSH-only monitor = %+v", dshOnly)
	}

	tests := []struct {
		name  string
		task  Task
		field string
		rule  string
	}{
		{
			name: "no channels", task: Task{Name: "No channel"},
			field: "channels", rule: "INVALID_CHANNEL",
		},
		{
			name:  "webhook is not a channel",
			task:  Task{Name: "Webhook", Channels: []Channel{Channel("WEBHOOK")}},
			field: "channels", rule: "INVALID_CHANNEL",
		},
		{
			name:  "interval is too short",
			task:  Task{Name: "Fast", Channels: []Channel{ChannelSMS}, ScanIntervalSec: 30},
			field: "scanIntervalSec", rule: "OUT_OF_RANGE",
		},
		{
			name: "unknown anomaly code",
			task: Task{Name: "Unknown anomaly", Channels: []Channel{ChannelSMS},
				SMSRecipients: []string{"13800138000"}, AnomalyCodes: []string{"NO_SUCH_ANOMALY"}},
			field: "anomalyCodes", rule: "INVALID_ANOMALY_CODE",
		},
		{
			name:  "SMS needs recipients",
			task:  Task{Name: "No SMS recipients", Channels: []Channel{ChannelSMS}},
			field: "smsRecipients", rule: "OUT_OF_RANGE",
		},
		{
			name: "DSH needs recipients",
			task: Task{Name: "No DSH recipients", Channels: []Channel{ChannelDSHWorkbench},
				DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"}},
			field: "dshRecipients", rule: "OUT_OF_RANGE",
		},
		{
			name: "DSH user must be numeric",
			task: Task{Name: "Bad DSH user", Channels: []Channel{ChannelDSHWorkbench},
				DSHRecipients:   []string{"user-1"},
				DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"}},
			field: "dshRecipients", rule: "INVALID_DSH_UID",
		},
		{
			name: "SMS is not selected",
			task: Task{Name: "Unused SMS recipient", Channels: []Channel{ChannelDSHWorkbench},
				SMSRecipients: []string{"13800138000"}, DSHRecipients: []string{"ALL"},
				DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll, ChannelCode: "10190"}},
			field: "smsRecipients", rule: "INVALID_RECIPIENTS",
		},
		{
			name: "DSH is not selected",
			task: Task{Name: "Unused DSH recipient", Channels: []Channel{ChannelSMS},
				SMSRecipients: []string{"13800138000"}, DSHRecipients: []string{"2078974"}},
			field: "dshRecipients", rule: "INVALID_RECIPIENTS",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := service.validate(&test.task)
			invalid, ok := err.(*ValidationError)
			if !ok || invalid.Field != test.field || invalid.Rule != test.rule {
				t.Fatalf("validate error = %v, want field %q rule %q", err, test.field, test.rule)
			}
		})
	}

	unconfigured := New(nil, nil)
	task := Task{Name: "Configured only", Channels: []Channel{ChannelSMS},
		SMSRecipients: []string{"13800138000"}, IsEnabled: true}
	err := unconfigured.validate(&task)
	if invalid, ok := err.(*ValidationError); !ok || invalid.Field != "channels" || invalid.Rule != "CHANNEL_NOT_CONFIGURED" {
		t.Fatalf("unconfigured channel = %v", err)
	}
}

func TestMonitorDeliveriesCarryTheCallAndIssue(t *testing.T) {
	service := New(nil, map[Channel]tasknotify.Sender{
		ChannelSMS: monitorTestSender{}, ChannelDSHWorkbench: monitorTestSender{},
	})
	at := time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC)
	callID := uuid.MustParse("01a2ab23-ceeb-76cc-a2fe-917a271c7d92")
	task := Task{
		ID: uuid.New(), Name: "Call chain", Channels: []Channel{ChannelSMS, ChannelDSHWorkbench},
		SMSRecipients: []string{"13800138000"}, DSHRecipients: []string{"2078974"},
		DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"},
	}
	finding := Finding{
		CallID: callID, FromNumber: "2123", ToNumber: "8003",
		Severity: "ERROR", Code: "SIP_UPSTREAM_FAILURE",
		Title:         "上游 SIP/FS 以异常原因结束",
		Summary:       "上游 SIP/FS 以 NORMAL_TEMPORARY_FAILURE（SIP 503）结束",
		OccurredAt:    at.Add(5 * time.Minute),
		CallStartedAt: at,
	}
	deliveries := service.newDeliveries(task, []Finding{finding}, at, false)
	if len(deliveries) != 2 {
		t.Fatalf("deliveries = %d, want one per selected channel", len(deliveries))
	}
	byChannel := map[Channel]Delivery{}
	for _, delivery := range deliveries {
		byChannel[delivery.Channel] = delivery
		if delivery.CallID != callID || delivery.FromNumber != "2123" || delivery.ToNumber != "8003" ||
			delivery.AnomalySeverity != "ERROR" || delivery.AnomalyCode != "SIP_UPSTREAM_FAILURE" {
			t.Fatalf("call snapshot = %+v", delivery)
		}
	}
	sms := byChannel[ChannelSMS]
	for _, want := range []string{"2123", "8003", callID.String(), finding.Title, finding.Summary, "通话时间:2026-12-25 11:00:00"} {
		if !strings.Contains(sms.SMSContent, want) {
			t.Errorf("SMS content %q does not contain %q", sms.SMSContent, want)
		}
	}
	if sms.Recipient != "13800138000" || utf8.RuneCountInString(sms.SMSContent) > tasknotify.MaxSMSContentLength {
		t.Errorf("SMS delivery = %+v", sms)
	}
	dsh := byChannel[ChannelDSHWorkbench]
	if dsh.Recipient != "2078974" || dsh.DSHNotification.ChannelCode != "10190" ||
		dsh.DSHNotification.TargetType != tasknotify.DSHTargetUser ||
		!strings.Contains(dsh.DSHNotification.Title, finding.Title) ||
		!strings.Contains(dsh.DSHNotification.Text, callID.String()) ||
		!strings.Contains(dsh.DSHNotification.Text, finding.Summary) ||
		!strings.Contains(dsh.DSHNotification.Text, "通话时间：2026-12-25 11:00:00") ||
		utf8.RuneCountInString(dsh.DSHNotification.Text) > dshTextLimit {
		t.Errorf("DSH delivery = %+v", dsh)
	}
}

func TestMonitorNotificationContentStaysWithinChannelLimits(t *testing.T) {
	service := New(nil, nil)
	at := time.Now().UTC()
	callID := uuid.MustParse("01a2ab23-ceeb-76cc-a2fe-917a271c7d92")
	task := Task{
		ID: uuid.New(), Channels: []Channel{ChannelSMS, ChannelDSHWorkbench},
		SMSRecipients: []string{"13800138000"}, DSHRecipients: []string{"ALL"},
		DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll, ChannelCode: "10190"},
	}
	finding := Finding{
		CallID: callID, FromNumber: "2123", ToNumber: "8003", Severity: "WARN",
		Code: "AI_UNBACKED_CLAIM", Title: strings.Repeat("类型", 80),
		Summary: strings.Repeat("原因", 1000), OccurredAt: at,
	}
	deliveries := service.newDeliveries(task, []Finding{finding}, at, false)
	if len(deliveries) != 2 {
		t.Fatalf("deliveries = %d, want 2", len(deliveries))
	}
	for _, delivery := range deliveries {
		switch delivery.Channel {
		case ChannelSMS:
			if utf8.RuneCountInString(delivery.SMSContent) > tasknotify.MaxSMSContentLength {
				t.Fatalf("SMS content is %d runes", utf8.RuneCountInString(delivery.SMSContent))
			}
			for _, want := range []string{"2123", "8003", callID.String()} {
				if !strings.Contains(delivery.SMSContent, want) {
					t.Errorf("truncated SMS lost %q: %q", want, delivery.SMSContent)
				}
			}
		case ChannelDSHWorkbench:
			if utf8.RuneCountInString(delivery.DSHNotification.Title) > dshTitleLimit ||
				utf8.RuneCountInString(delivery.DSHNotification.Text) > dshTextLimit {
				t.Fatalf("DSH content exceeds limits: %+v", delivery.DSHNotification)
			}
			for _, want := range []string{"2123", "8003", callID.String(), finding.Title} {
				if !strings.Contains(delivery.DSHNotification.Text, want) {
					t.Errorf("truncated DSH text lost %q", want)
				}
			}
		}
	}
}

type scanMonitorStore struct {
	Store
	tasks   []Task
	scanned []uuid.UUID
	cursors []time.Time
}

func (store *scanMonitorStore) List(context.Context) ([]Task, error) {
	return store.tasks, nil
}

func (store *scanMonitorStore) Scan(_ context.Context, task Task, _ time.Time, cursorTo time.Time, build func([]Finding) []Delivery) (Task, error) {
	store.scanned = append(store.scanned, task.ID)
	store.cursors = append(store.cursors, cursorTo)
	build([]Finding{{
		CallID: uuid.New(), FromNumber: "2123", ToNumber: "8003", Severity: "WARN",
		Code: "AI_TURN_LATENCY_HIGH", Title: "模型首音延迟偏高", Summary: "模型首音延迟 2.6s",
		OccurredAt: time.Now().UTC(),
	}})
	return task, nil
}

func TestMonitorScanOnlyProcessesDueEnabledTasks(t *testing.T) {
	now := time.Date(2026, 12, 25, 4, 0, 0, 0, time.UTC)
	twoMinutesAgo, halfMinuteAgo, tenMinutesAgo := now.Add(-2*time.Minute), now.Add(-30*time.Second), now.Add(-10*time.Minute)
	due, waiting, disabled, fresh := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	store := &scanMonitorStore{tasks: []Task{
		{ID: due, IsEnabled: true, Channels: []Channel{ChannelSMS},
			SMSRecipients: []string{"13800138000"}, ScanIntervalSec: 60, LastScannedAt: &twoMinutesAgo},
		{ID: waiting, IsEnabled: true, Channels: []Channel{ChannelSMS},
			SMSRecipients: []string{"13800138000"}, ScanIntervalSec: 60, LastScannedAt: &halfMinuteAgo},
		{ID: disabled, IsEnabled: false, Channels: []Channel{ChannelSMS},
			SMSRecipients: []string{"13800138000"}, ScanIntervalSec: 60, LastScannedAt: &tenMinutesAgo},
		{ID: fresh, IsEnabled: true, Channels: []Channel{ChannelSMS},
			SMSRecipients: []string{"13800138000"}, ScanIntervalSec: 60},
	}}
	service := New(store, nil)
	service.scan(context.Background(), now, slog.Default())
	if !slices.Equal(store.scanned, []uuid.UUID{due, fresh}) {
		t.Fatalf("scanned tasks = %v, want only due and freshly enabled tasks", store.scanned)
	}
	for _, cursor := range store.cursors {
		if !cursor.Equal(now.Add(-scanCursorOverlap)) {
			t.Fatalf("scan cursor = %s, want %s", cursor, now.Add(-scanCursorOverlap))
		}
	}
}
