// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"

	"github.com/rasonyang/ai-native-callcenter/internal/agents"
	"github.com/rasonyang/ai-native-callcenter/internal/scheduledtask"
)

func TestAvailableAgentIDsReadsOnlyRequestedReadyAgents(t *testing.T) {
	ctx := context.Background()
	dsn := scratchDB(t)
	db := openScratch(t, dsn)
	gooseFor(t)
	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)

	newAgent := func(name, number string, state agents.State) uuid.UUID {
		t.Helper()
		userID, agentID := uuid.New(), uuid.New()
		if _, err := db.ExecContext(ctx, `INSERT INTO users (id, username, password_hash, display_name, role)
			VALUES ($1, $2, 'x', $3, 'AGENT')`, userID, name, name); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO agents (id, user_id, callcenter_name)
			VALUES ($1, $2, $3)`, agentID, userID, name); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO agent_states (agent_id, state, extension_number)
			VALUES ($1, $2, $3)`, agentID, state, number); err != nil {
			t.Fatal(err)
		}
		return agentID
	}
	wanted := newAgent("wanted", "1001", agents.StateReady)
	busy := newAgent("busy", "1002", agents.StateReady)
	offline := newAgent("offline", "1003", agents.StateReady)
	notReady := newAgent("break", "1004", agents.StateNotReady)
	newAgent("other-queue", "1005", agents.StateReady)

	service := agents.NewService(st.Agents(), nil, nil)
	for _, number := range []string{"1001", "1002", "1004", "1005"} {
		service.NoteDevice(number, true, true)
	}
	service.SetOnCall(ctx, busy, true, uuid.New())
	got, err := service.AvailableAgentIDs(ctx, []uuid.UUID{wanted, busy, offline, notReady})
	if err != nil || !slices.Equal(got, []uuid.UUID{wanted}) {
		t.Fatalf("available agents = %v, %v; want only %v", got, err, wanted)
	}
}

func TestScheduledTaskAlertIsRecordedOnceAndStopsRetryingAfterRecovery(t *testing.T) {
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
	tasks := st.ScheduledTasks()
	didID, flowID, queueID, nextQueueID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO queues (id, name, ext_number)
		VALUES ($1, 'Front desk', '6001'), ($2, 'Night desk', '6002')`, queueID, nextQueueID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO flows (id, slug, name, draft_spec)
		VALUES ($1, 'front-desk', 'Front desk', '{}')`, flowID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO dids (id, number, language, flow_id, fallback_queue_id)
		VALUES ($1, '95001', 'en', $2, $3)`, didID, flowID, queueID); err != nil {
		t.Fatal(err)
	}
	task, err := tasks.Create(ctx, scheduledtask.Task{
		ID: uuid.New(), Name: "Front desk", FlowID: flowID, QueueID: queueID, QueueIDs: []uuid.UUID{queueID},
		ThresholdSec: 60, IsEnabled: true, Status: scheduledtask.StatusUnknown,
		Channel: scheduledtask.ChannelSMS, Recipients: []string{"13800000000"},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if task.FlowID != flowID || task.DIDID != uuid.Nil || !slices.Equal(task.QueueIDs, []uuid.UUID{queueID}) {
		t.Fatalf("created task = %+v, want bot and queue without a DID binding", task)
	}
	observedAt := time.Now().UTC().Truncate(time.Microsecond)
	since := observedAt.Add(-time.Minute)
	count := 0
	task.Status, task.HasAlerted = scheduledtask.StatusUnavailable, true
	task.LastCheckedAt, task.UnavailableSinceAt, task.AvailableAgentCount = &observedAt, &since, &count
	alert := scheduledtask.Delivery{
		ID: uuid.New(), TaskID: task.ID, Channel: task.Channel, Recipient: task.Recipients[0],
		TaskName: task.Name, DIDNumber: "95001", QueueName: "Front desk",
		ThresholdSec: task.ThresholdSec, UnavailableSinceAt: &since, CreatedAt: observedAt,
	}
	if err := tasks.Observe(ctx, task, nil, true, []scheduledtask.Delivery{alert}); err != nil {
		t.Fatalf("observe and enqueue: %v", err)
	}
	if err := tasks.Observe(ctx, task, nil, true, []scheduledtask.Delivery{alert}); !errors.Is(err, scheduledtask.ErrConflict) {
		t.Fatalf("stale observation = %v, want conflict", err)
	}
	if _, err := tasks.Claim(ctx, observedAt, nil); !errors.Is(err, scheduledtask.ErrNoDelivery) {
		t.Fatalf("claim without verified switch state = %v, want no delivery", err)
	}
	eligible := []uuid.UUID{task.ID}
	if _, err := tasks.Claim(ctx, observedAt, []uuid.UUID{uuid.New()}); !errors.Is(err, scheduledtask.ErrNoDelivery) {
		t.Fatalf("claim for a different task = %v, want no delivery", err)
	}
	if _, err := tasks.Claim(ctx, observedAt.Add(91*time.Second), eligible); !errors.Is(err, scheduledtask.ErrNoDelivery) {
		t.Fatalf("claim with stale observation = %v, want no delivery", err)
	}
	secondDID := uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO dids (id, number, language, flow_id, fallback_queue_id)
		VALUES ($1, '95002', 'en', $2, $3)`, secondDID, flowID, nextQueueID); err != nil {
		t.Fatal(err)
	}
	if _, err := tasks.Claim(ctx, observedAt, eligible); !errors.Is(err, scheduledtask.ErrNoDelivery) {
		t.Fatalf("claimed an alert for the bot's previous queue set: %v", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE dids SET fallback_queue_id = $2 WHERE id = $1", secondDID, queueID); err != nil {
		t.Fatal(err)
	}
	claim, err := tasks.Claim(ctx, observedAt, eligible)
	if err != nil || claim.ID != alert.ID || claim.Attempts != 1 {
		t.Fatalf("claim = %+v, %v", claim, err)
	}

	ready := 1
	recoveredAt := observedAt.Add(time.Second)
	task.Status, task.HasAlerted = scheduledtask.StatusAvailable, false
	task.LastCheckedAt, task.UnavailableSinceAt, task.AvailableAgentCount = &recoveredAt, nil, &ready
	if err := tasks.Observe(ctx, task, &observedAt, false, nil); err != nil {
		t.Fatalf("record recovery: %v", err)
	}
	claim.Status, claim.UpdatedAt, claim.NextAttemptAt = scheduledtask.DeliveryStatusPending, recoveredAt, recoveredAt.Add(time.Minute)
	if err := tasks.Finish(ctx, claim); err != nil {
		t.Fatalf("finish retryable attempt after recovery: %v", err)
	}

	deliveries, err := tasks.Deliveries(ctx, task.ID)
	if err != nil || len(deliveries) != 1 || deliveries[0].Status != scheduledtask.DeliveryStatus("CANCELLED") {
		t.Fatalf("history = %+v, %v, want one cancelled delivery", deliveries, err)
	}
}

func TestScheduledTaskDeliveryKeepsTheSMSContentItWasEnqueuedWith(t *testing.T) {
	ctx := context.Background()
	dsn := scratchDB(t)
	db := openScratch(t, dsn)
	gooseFor(t)
	if err := goose.UpToContext(ctx, db, "migrations", 54); err != nil {
		t.Fatalf("migrate before SMS content: %v", err)
	}
	taskID, legacyDeliveryID := uuid.New(), uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_tasks (
		id, name, queue_id, threshold_sec, channel, recipients, status)
		VALUES ($1, 'Legacy SMS task', $2, 1800, 'SMS', '{13800000000}', 'DISABLED')`,
		taskID, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_task_deliveries (
		id, scheduled_task_id, channel, recipient, task_name, did_number, queue_name,
		threshold_sec, is_test, status)
		VALUES ($1, $2, 'SMS', '13800000000', 'Legacy SMS task', '', '', 1800, true, 'ACCEPTED')`,
		legacyDeliveryID, taskID); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		t.Fatalf("migrate SMS content: %v", err)
	}
	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	tasks := st.ScheduledTasks()
	configurations, err := tasks.List(ctx)
	if err != nil || len(configurations) != 1 || configurations[0].SMSContent != "" {
		t.Fatalf("migrated tasks = %+v, %v, want one task with default content", configurations, err)
	}
	history, err := tasks.Deliveries(ctx, taskID)
	if err != nil || len(history) != 1 || history[0].SMSContent != "" || history[0].ID != legacyDeliveryID {
		t.Fatalf("migrated deliveries = %+v, %v, want original delivery with default content", history, err)
	}

	const original = "酒店前台无人可接听。\n请安排值班人员。"
	task := configurations[0]
	task.SMSContent = original
	task, err = tasks.Update(ctx, task)
	if err != nil || task.SMSContent != original {
		t.Fatalf("saved SMS content = %q, %v", task.SMSContent, err)
	}
	queuedAt := time.Now().UTC()
	delivery := scheduledtask.Delivery{
		ID: uuid.New(), TaskID: task.ID, Channel: task.Channel, Recipient: task.Recipients[0],
		TaskName: task.Name, ThresholdSec: task.ThresholdSec, IsTest: true,
		SMSContent: task.SMSContent, CreatedAt: queuedAt,
	}
	if err := tasks.EnqueueTest(ctx, task.ID, task.Revision, []scheduledtask.Delivery{delivery}, queuedAt); err != nil {
		t.Fatalf("enqueue SMS: %v", err)
	}
	task.SMSContent = ""
	updated, err := tasks.Update(ctx, task)
	if err != nil || updated.SMSContent != "" {
		t.Fatalf("cleared SMS content = %q, %v", updated.SMSContent, err)
	}
	claimed, err := tasks.Claim(ctx, queuedAt, nil)
	if err != nil || claimed.ID != delivery.ID || claimed.SMSContent != original {
		t.Fatalf("claimed delivery = %+v, %v, want the original SMS content", claimed, err)
	}
}
