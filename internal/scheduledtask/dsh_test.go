// SPDX-License-Identifier: Apache-2.0

package scheduledtask

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/catalog"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

func TestDSHValidationAndDeliverySnapshot(t *testing.T) {
	flowID, queueID := uuid.New(), uuid.New()
	floor := floorCatalog{
		dids:   []catalog.DID{{ID: uuid.New(), IsEnabled: true, AllowInbound: true, FlowID: &flowID, FallbackQueueID: &queueID}},
		queues: []catalog.Queue{{ID: queueID, IsEnabled: true, Name: "Front desk"}},
	}
	service := New(nil, floor, nil, nil, nil)
	for _, test := range []struct {
		name       string
		options    tasknotify.DSHNotification
		recipients []string
		isEnabled  bool
		wantField  string
	}{
		{name: "defaults to user", recipients: []string{"2078974"}},
		{name: "exact department names", options: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetDepartment}, recipients: []string{"Customer support"}},
		{name: "all", options: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll}, recipients: []string{"ALL"}},
		{name: "all cannot conceal an employee", options: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll}, recipients: []string{"user-1"}, wantField: "recipients"},
		{name: "all cannot have multiple deliveries", options: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll}, recipients: []string{"ALL", "ALL"}, wantField: "recipients"},
		{name: "unknown scope", options: tasknotify.DSHNotification{TargetType: "ORGANIZATION"}, recipients: []string{"user-1"}, wantField: "dshNotification"},
		{name: "title limit", options: tasknotify.DSHNotification{Title: strings.Repeat("界", 201)}, recipients: []string{"user-1"}, wantField: "dshNotification"},
		{name: "content limit", options: tasknotify.DSHNotification{Text: strings.Repeat("界", 2001)}, recipients: []string{"user-1"}, wantField: "dshNotification"},
		{name: "limits use characters", options: tasknotify.DSHNotification{Title: strings.Repeat("界", 200), Text: strings.Repeat("界", 2000)}, recipients: []string{"2078974"}},
		{name: "no embedded null", options: tasknotify.DSHNotification{Text: "bad\x00text"}, recipients: []string{"user-1"}, wantField: "dshNotification"},
		{name: "duplicates", recipients: []string{"2078974", " 2078974 "}, wantField: "recipients"},
		{name: "no recipient", wantField: "recipients"},
		{name: "cannot enable without configuration", recipients: []string{"2078974"}, isEnabled: true, wantField: "channel"},
		{name: "reject composite ID", recipients: []string{"2078974_hotel_10190"}, wantField: "recipients"},
		{name: "reject nonnumeric UID", recipients: []string{"employee"}, wantField: "recipients"},
	} {
		t.Run(test.name, func(t *testing.T) {
			task := Task{ID: uuid.New(), FlowID: flowID, Name: "Front desk", Channel: ChannelDSHWorkbench,
				ThresholdSec: 60, Recipients: test.recipients, DSHNotification: test.options, SMSContent: "SMS only", IsEnabled: test.isEnabled}
			task.DSHNotification.ChannelCode = "10190"
			err := service.validate(context.Background(), &task)
			if test.wantField != "" {
				var invalid *ValidationError
				if !errors.As(err, &invalid) || invalid.Field != test.wantField {
					t.Fatalf("validation=%v, want field %s", err, test.wantField)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if task.SMSContent != "" || task.DSHNotification.TargetType == "" {
				t.Fatal("DSH did not normalize its own configuration")
			}
			deliveries := newDeliveries(task, floor.queues, time.Now(), true)
			if len(deliveries) != len(task.Recipients) || deliveries[0].DSHNotification != task.DSHNotification {
				t.Fatal("delivery does not snapshot the DSH configuration")
			}
			prior := deliveries[0].DSHNotification
			task.DSHNotification.ChannelCode = "90001"
			if deliveries[0].DSHNotification != prior {
				t.Fatal("queued notification changed with its task")
			}
		})
	}
	for _, code := range []string{"", "hotel_10190", strings.Repeat("1", 41)} {
		task := Task{DSHNotification: tasknotify.DSHNotification{ChannelCode: code}, Recipients: []string{"2078974"}}
		if err := validateDSHNotification(&task, task.Recipients, "recipients"); err == nil {
			t.Fatal("missing or invalid channel accepted")
		}
	}
	task := Task{FlowID: flowID, Name: "SMS", Channel: ChannelSMS, ThresholdSec: 60,
		Recipients: []string{"13800138000"}, DSHNotification: tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetAll}}
	if err := service.validate(context.Background(), &task); err != nil || task.DSHNotification != (tasknotify.DSHNotification{}) {
		t.Fatalf("SMS kept DSH options: %+v, %v", task.DSHNotification, err)
	}
}

func TestDSHLegacyTaskMustChooseAHotelBeforeATestCanBeQueued(t *testing.T) {
	task := Task{ID: uuid.New(), Channel: ChannelDSHWorkbench, Recipients: []string{"2078974"}}
	store := &observationStore{tasks: []Task{task}}
	sender := dshSenderFunc(func(context.Context, tasknotify.Notice) (string, error) {
		t.Fatal("an incomplete legacy task must not dispatch a notification")
		return "", nil
	})
	service := New(store, nil, nil, map[Channel]tasknotify.Sender{ChannelDSHWorkbench: sender}, nil)
	_, err := service.Test(context.Background(), task.ID)
	var invalid *ValidationError
	if !errors.As(err, &invalid) || invalid.Rule != "INVALID_DSH_CHANNEL" {
		t.Fatalf("legacy test notification was not rejected: %v", err)
	}
}

type dshDeliveryStore struct {
	Store
	delivery Delivery
	finished Delivery
}

func (store *dshDeliveryStore) Claim(context.Context, time.Time, []uuid.UUID) (Delivery, error) {
	return store.delivery, nil
}

func (store *dshDeliveryStore) Finish(_ context.Context, delivery Delivery) error {
	store.finished = delivery
	return nil
}

type dshSenderFunc func(context.Context, tasknotify.Notice) (string, error)

func (send dshSenderFunc) Send(ctx context.Context, notice tasknotify.Notice) (string, error) {
	return send(ctx, notice)
}

func TestDSHDeliveryUsesTheSnapshotAndOnlyRetriesKnownFailures(t *testing.T) {
	for _, test := range []struct {
		name     string
		failure  *tasknotify.Failure
		attempts int
		status   DeliveryStatus
	}{
		{name: "accepted", attempts: 1, status: DeliveryStatusAccepted},
		{name: "rejected", failure: &tasknotify.Failure{Code: "DSH_VOICE_NOTIFY_REJECTED"}, attempts: 1, status: DeliveryStatusFailed},
		{name: "unknown", failure: &tasknotify.Failure{Code: "DSH_MCP_TRANSPORT", IsUnknown: true, Retryable: true}, attempts: 1, status: DeliveryStatusUnknown},
		{name: "rate limited", failure: &tasknotify.Failure{Code: "DSH_MCP_HTTP_429", Retryable: true}, attempts: 1, status: DeliveryStatusPending},
		{name: "retry budget exhausted", failure: &tasknotify.Failure{Code: "DSH_MCP_HTTP_429", Retryable: true}, attempts: 4, status: DeliveryStatusFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			options := tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetDepartment, ChannelCode: "10190", Title: "Alert", Text: "Check availability"}
			store := &dshDeliveryStore{delivery: Delivery{ID: uuid.New(), TaskID: uuid.New(), Channel: ChannelDSHWorkbench,
				Recipient: "Support", TaskName: "Front desk", DSHNotification: options, Attempts: test.attempts, IsTest: true}}
			calls := 0
			sender := dshSenderFunc(func(_ context.Context, notice tasknotify.Notice) (string, error) {
				calls++
				if notice.DeliveryID != store.delivery.ID || notice.DSHNotification != options || notice.Recipient != "Support" || !notice.IsTest {
					t.Fatalf("wrong delivery snapshot: %+v", notice)
				}
				if test.failure != nil {
					return "", test.failure
				}
				return "", nil
			})
			service := New(store, nil, nil, map[Channel]tasknotify.Sender{ChannelDSHWorkbench: sender}, nil)
			if !service.deliverOne(context.Background(), nil, slog.Default()) || calls != 1 || store.finished.Status != test.status {
				t.Fatalf("finished=%+v, calls=%d", store.finished, calls)
			}
			if test.status == DeliveryStatusPending && !store.finished.NextAttemptAt.After(store.finished.UpdatedAt) {
				t.Fatal("retry was not scheduled in the future")
			}
		})
	}
}
