// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
	"github.com/rasonyang/ai-native-callcenter/internal/scheduledtask"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

func TestMigrationDSHPreservesExistingChannelsAndSnapshotsDeliveries(t *testing.T) {
	ctx := context.Background()
	dsn := scratchDB(t)
	db := openScratch(t, dsn)
	gooseFor(t)
	if err := goose.UpToContext(ctx, db, "migrations", 58); err != nil {
		t.Fatal(err)
	}
	queueID := uuid.New()
	for _, channel := range []string{"SMS", "WEBHOOK"} {
		taskID := uuid.New()
		if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_tasks
			(id, name, queue_id, threshold_sec, channel, recipients, status, sms_content)
			VALUES ($1, $2, $3, 60, $2, '{13800138000}', 'DISABLED', 'Existing content')`, taskID, channel, queueID); err != nil {
			t.Fatal(err)
		}
		if _, err := db.ExecContext(ctx, `INSERT INTO scheduled_task_deliveries
			(id, scheduled_task_id, channel, recipient, task_name, did_number, queue_name, threshold_sec, is_test, status)
			VALUES ($1, $2, $3, '13800138000', $3, '', 'Front desk', 60, true, 'ACCEPTED')`, uuid.New(), taskID, channel); err != nil {
			t.Fatal(err)
		}
	}
	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		t.Fatal(err)
	}
	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	tasks := st.ScheduledTasks()
	options := tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190", Title: "Original title", Text: "Original content"}
	task, err := tasks.Create(ctx, scheduledtask.Task{
		ID: uuid.New(), Name: "DSH alert", QueueID: queueID, ThresholdSec: 60,
		Channel: scheduledtask.ChannelDSHWorkbench, Recipients: []string{"2078974"},
		Status: scheduledtask.StatusDisabled, DSHNotification: options,
	})
	if err != nil || task.DSHNotification != options {
		t.Fatalf("create DSH task=%+v, %v", task, err)
	}
	now := time.Now().UTC()
	delivery := scheduledtask.Delivery{
		ID: uuid.New(), TaskID: task.ID, Channel: task.Channel, Recipient: task.Recipients[0],
		TaskName: task.Name, QueueName: "Front desk", ThresholdSec: 60, IsTest: true,
		CreatedAt: now, DSHNotification: options,
	}
	if err := tasks.EnqueueTest(ctx, task.ID, task.Revision, []scheduledtask.Delivery{delivery}, now); err != nil {
		t.Fatal(err)
	}
	task.DSHNotification = tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetDepartment, ChannelCode: "90001", Title: "Updated", Text: "Updated"}
	task.Recipients = []string{"Support"}
	updated, err := tasks.Update(ctx, task)
	if err != nil || updated.DSHNotification != task.DSHNotification {
		t.Fatalf("update DSH configuration: %+v, %v", updated, err)
	}
	claimed, err := tasks.Claim(ctx, now.Add(time.Second), nil)
	if err != nil || claimed.ID != delivery.ID || claimed.DSHNotification != options || claimed.Recipient != "2078974" {
		t.Fatalf("claim changed enqueue-time DSH content: %+v, %v", claimed, err)
	}
	claimed.Status, claimed.LastError, claimed.UpdatedAt = scheduledtask.DeliveryStatusUnknown, "DSH_MCP_TRANSPORT", now.Add(time.Second)
	if err := tasks.Finish(ctx, claimed); err != nil {
		t.Fatal(err)
	}
	history, err := tasks.Deliveries(ctx, task.ID)
	if err != nil || len(history) != 1 || history[0].DSHNotification != options || history[0].Status != scheduledtask.DeliveryStatusUnknown {
		t.Fatalf("DSH history=%+v, %v", history, err)
	}
	if err := goose.DownToContext(ctx, db, "migrations", 58); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_tasks WHERE channel IN ('SMS', 'WEBHOOK') AND sms_content = 'Existing content'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("legacy tasks count=%d, %v", count, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM scheduled_task_deliveries WHERE status = 'ACCEPTED'`).Scan(&count); err != nil || count != 2 {
		t.Fatalf("legacy history count=%d, %v", count, err)
	}
	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		t.Fatal(err)
	}
}
