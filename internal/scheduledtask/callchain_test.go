// SPDX-License-Identifier: Apache-2.0

package scheduledtask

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

type callChainTestSender struct{}

func (callChainTestSender) Send(context.Context, tasknotify.Notice) (string, error) {
	return "", nil
}

func TestCallChainTaskValidation(t *testing.T) {
	channels := map[Channel]tasknotify.Sender{
		ChannelSMS:          callChainTestSender{},
		ChannelDSHWorkbench: callChainTestSender{},
	}
	service := New(nil, nil, nil, channels, nil)
	ctx := context.Background()

	both := Task{
		Name: "Call chain", Type: TypeCallChainMonitor, Channel: ChannelSMS,
		Channels:   []Channel{ChannelSMS, ChannelDSHWorkbench},
		Recipients: []string{"13800138000"}, DSHRecipients: []string{"2078974"},
		DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"},
		ScanIntervalSec: 60, IsEnabled: true,
	}
	if err := service.validate(ctx, &both); err != nil {
		t.Fatalf("validate both channels: %v", err)
	}
	if both.Channel != ChannelSMS || both.Status != StatusActive || both.ThresholdSec != 0 ||
		both.QueueID != uuid.Nil || both.FlowID != uuid.Nil || both.Window != nil ||
		!slices.Equal(both.Channels, []Channel{ChannelSMS, ChannelDSHWorkbench}) {
		t.Fatalf("normalized call-chain task = %+v", both)
	}
	if both.ScanIntervalSec != 60 || both.LastCheckedAt != nil || both.ScanCursorAt != nil {
		t.Fatalf("call-chain scan settings = %+v", both)
	}

	dshOnly := Task{
		Name: "DSH call chain", Type: TypeCallChainMonitor, Channel: ChannelDSHWorkbench,
		Channels: []Channel{ChannelDSHWorkbench}, DSHRecipients: []string{"ALL"},
		DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll, ChannelCode: "10190"},
		IsEnabled:       false,
	}
	if err := service.validate(ctx, &dshOnly); err != nil {
		t.Fatalf("validate DSH-only call chain: %v", err)
	}
	if dshOnly.Channel != ChannelDSHWorkbench || dshOnly.Status != StatusDisabled ||
		dshOnly.ScanIntervalSec != DefaultScanIntervalSec || dshOnly.Recipients != nil {
		t.Fatalf("normalized DSH-only task = %+v", dshOnly)
	}

	tests := []struct {
		name  string
		task  Task
		field string
		rule  string
	}{
		{
			name: "no channels", task: Task{Name: "No channel", Type: TypeCallChainMonitor},
			field: "channels", rule: "INVALID_CHANNEL",
		},
		{
			name:  "webhook is not a call-chain channel",
			task:  Task{Name: "Webhook", Type: TypeCallChainMonitor, Channels: []Channel{ChannelWebhook}},
			field: "channels", rule: "INVALID_CHANNEL",
		},
		{
			name:  "interval is too short",
			task:  Task{Name: "Fast", Type: TypeCallChainMonitor, Channels: []Channel{ChannelSMS}, ScanIntervalSec: 30},
			field: "scanIntervalSec", rule: "OUT_OF_RANGE",
		},
		{
			name:  "SMS needs recipients",
			task:  Task{Name: "No SMS recipient", Type: TypeCallChainMonitor, Channels: []Channel{ChannelSMS}},
			field: "recipients", rule: "OUT_OF_RANGE",
		},
		{
			name: "DSH needs recipients",
			task: Task{Name: "No DSH recipient", Type: TypeCallChainMonitor,
				Channels: []Channel{ChannelDSHWorkbench}, DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"}},
			field: "dshRecipients", rule: "OUT_OF_RANGE",
		},
		{
			name: "DSH user must be numeric",
			task: Task{Name: "Bad DSH user", Type: TypeCallChainMonitor,
				Channels: []Channel{ChannelDSHWorkbench}, DSHRecipients: []string{"user-1"},
				DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"}},
			field: "dshRecipients", rule: "INVALID_DSH_UID",
		},
		{
			name: "SMS is not selected",
			task: Task{Name: "Unused SMS recipient", Type: TypeCallChainMonitor,
				Channels: []Channel{ChannelDSHWorkbench}, Recipients: []string{"13800138000"},
				DSHRecipients:   []string{"ALL"},
				DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll, ChannelCode: "10190"}},
			field: "recipients", rule: "INVALID_RECIPIENTS",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := service.validate(ctx, &test.task)
			invalid, ok := err.(*ValidationError)
			if !ok || invalid.Field != test.field || invalid.Rule != test.rule {
				t.Fatalf("validate error = %v, want field %q rule %q", err, test.field, test.rule)
			}
		})
	}

	unconfigured := New(nil, nil, nil, nil, nil)
	task := Task{
		Name: "Configured only", Type: TypeCallChainMonitor, Channels: []Channel{ChannelSMS},
		Recipients: []string{"13800138000"}, IsEnabled: true,
	}
	err := unconfigured.validate(ctx, &task)
	if invalid, ok := err.(*ValidationError); !ok || invalid.Field != "channels" || invalid.Rule != "CHANNEL_NOT_CONFIGURED" {
		t.Fatalf("unconfigured channel = %v", err)
	}
}

func TestCallChainDeliveriesCarryTheCallAndIssue(t *testing.T) {
	service := New(nil, nil, nil, map[Channel]tasknotify.Sender{
		ChannelSMS: callChainTestSender{}, ChannelDSHWorkbench: callChainTestSender{},
	}, nil)
	at := time.Date(2026, 12, 25, 3, 0, 0, 0, time.UTC)
	callID := uuid.MustParse("01a2ab23-ceeb-76cc-a2fe-917a271c7d92")
	task := Task{
		ID: uuid.New(), Name: "Call chain", Type: TypeCallChainMonitor,
		Channels:   []Channel{ChannelSMS, ChannelDSHWorkbench},
		Recipients: []string{"13800138000"}, DSHRecipients: []string{"2078974"},
		DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190"},
	}
	finding := CallChainFinding{
		CallID: callID, FromNumber: "2123", ToNumber: "8003",
		Severity: "ERROR", Code: "SIP_UPSTREAM_FAILURE",
		Title:      "上游 SIP/FS 以异常原因结束",
		Summary:    "上游 SIP/FS 以 NORMAL_TEMPORARY_FAILURE（SIP 503）结束",
		OccurredAt: at,
	}
	deliveries := service.newCallChainDeliveries(task, []CallChainFinding{finding}, at, false)
	if len(deliveries) != 2 {
		t.Fatalf("deliveries = %d, want one per selected channel", len(deliveries))
	}
	byChannel := map[Channel]Delivery{}
	for _, delivery := range deliveries {
		byChannel[delivery.Channel] = delivery
		if delivery.CallID != callID || delivery.FromNumber != "2123" || delivery.ToNumber != "8003" ||
			delivery.AnomalySeverity != "ERROR" || delivery.AnomalyCode != "SIP_UPSTREAM_FAILURE" {
			t.Fatalf("call-chain snapshot = %+v", delivery)
		}
	}
	sms := byChannel[ChannelSMS]
	for _, want := range []string{"2123", "8003", callID.String(), finding.Title, finding.Summary} {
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
		utf8.RuneCountInString(dsh.DSHNotification.Text) > callChainDSHTextLimit {
		t.Errorf("DSH delivery = %+v", dsh)
	}
}

func TestCallChainNotificationContentStaysWithinChannelLimits(t *testing.T) {
	service := New(nil, nil, nil, nil, nil)
	at := time.Now().UTC()
	callID := uuid.MustParse("01a2ab23-ceeb-76cc-a2fe-917a271c7d92")
	task := Task{
		ID: uuid.New(), Name: "Long", Type: TypeCallChainMonitor,
		Channels: []Channel{ChannelSMS, ChannelDSHWorkbench}, Recipients: []string{"13800138000"},
		DSHRecipients: []string{"ALL"}, DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll, ChannelCode: "10190"},
	}
	finding := CallChainFinding{
		CallID: callID, FromNumber: "2123", ToNumber: "8003", Severity: "WARN",
		Code: "AI_UNBACKED_CLAIM", Title: strings.Repeat("类型", 80),
		Summary: strings.Repeat("原因", 1000), OccurredAt: at,
	}
	deliveries := service.newCallChainDeliveries(task, []CallChainFinding{finding}, at, false)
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
			if utf8.RuneCountInString(delivery.DSHNotification.Title) > callChainDSHTitleLimit ||
				utf8.RuneCountInString(delivery.DSHNotification.Text) > callChainDSHTextLimit {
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

type scanCallChainStore struct {
	Store
	tasks   []Task
	scanned []uuid.UUID
	cursors []time.Time
}

func (store *scanCallChainStore) List(context.Context) ([]Task, error) {
	return store.tasks, nil
}

func (store *scanCallChainStore) ScanCallChain(_ context.Context, task Task, _ time.Time, cursorTo time.Time, build func([]CallChainFinding) []Delivery) (Task, error) {
	store.scanned = append(store.scanned, task.ID)
	store.cursors = append(store.cursors, cursorTo)
	build([]CallChainFinding{{
		CallID: uuid.New(), FromNumber: "2123", ToNumber: "8003", Severity: "WARN",
		Code: "AI_TURN_LATENCY_HIGH", Title: "模型首音延迟偏高", Summary: "模型首音延迟 2.6s",
		OccurredAt: time.Now().UTC(),
	}})
	return task, nil
}

func TestScanCallChainOnlyScansDueEnabledTasks(t *testing.T) {
	now := time.Date(2026, 12, 25, 4, 0, 0, 0, time.UTC)
	twoMinutesAgo, halfMinuteAgo, tenMinutesAgo := now.Add(-2*time.Minute), now.Add(-30*time.Second), now.Add(-10*time.Minute)
	due, waiting, disabled, legacy, fresh := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	store := &scanCallChainStore{tasks: []Task{
		{ID: due, Type: TypeCallChainMonitor, IsEnabled: true, Channels: []Channel{ChannelSMS},
			Recipients: []string{"13800138000"}, ScanIntervalSec: 60, LastCheckedAt: &twoMinutesAgo},
		{ID: waiting, Type: TypeCallChainMonitor, IsEnabled: true, Channels: []Channel{ChannelSMS},
			Recipients: []string{"13800138000"}, ScanIntervalSec: 60, LastCheckedAt: &halfMinuteAgo},
		{ID: disabled, Type: TypeCallChainMonitor, IsEnabled: false, Channels: []Channel{ChannelSMS},
			Recipients: []string{"13800138000"}, ScanIntervalSec: 60, LastCheckedAt: &tenMinutesAgo},
		{ID: legacy, Type: TypeBotQueueUnavailable, IsEnabled: true, Channel: ChannelSMS,
			Recipients: []string{"13800138000"}, ScanIntervalSec: 60, LastCheckedAt: &tenMinutesAgo},
		{ID: fresh, Type: TypeCallChainMonitor, IsEnabled: true, Channels: []Channel{ChannelSMS},
			Recipients: []string{"13800138000"}, ScanIntervalSec: 60},
	}}
	service := New(store, nil, nil, nil, nil)
	service.scanCallChain(context.Background(), now, slog.Default())
	if !slices.Equal(store.scanned, []uuid.UUID{due, fresh}) {
		t.Fatalf("scanned tasks = %v, want only due and freshly enabled tasks", store.scanned)
	}
	for _, cursor := range store.cursors {
		if !cursor.Equal(now.Add(-callChainCursorOverlap)) {
			t.Fatalf("scan cursor = %s, want %s", cursor, now.Add(-callChainCursorOverlap))
		}
	}
}
