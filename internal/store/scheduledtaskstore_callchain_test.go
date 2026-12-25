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

func TestScheduledTaskCallChainScanIsIncrementalAndDurable(t *testing.T) {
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

	scanAt := time.Date(2026, 12, 25, 4, 0, 0, 0, time.UTC)
	cursorStart := scanAt.Add(-10 * time.Minute)
	cursorTo := scanAt.Add(-30 * time.Second)
	callID := uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO call_chain_summary
		(call_id, from_number, to_number, updated_at) VALUES ($1, '2123', '8003', $2)`,
		callID, scanAt.Add(-2*time.Minute)); err != nil {
		t.Fatalf("insert summary: %v", err)
	}
	insertAnomaly := func(code, severity string, occurredAt time.Time) {
		t.Helper()
		if _, err := db.ExecContext(ctx, `INSERT INTO call_chain_anomalies
			(call_id, code, category, stage, source, severity, user_impact, occurred_at, title, summary)
			VALUES ($1, $2, 'SIP', 'HANGUP', 'FS', $3, 'OUTAGE', $4, $2, 'test reason')`,
			callID, code, severity, occurredAt); err != nil {
			t.Fatalf("insert anomaly %s: %v", code, err)
		}
	}
	insertAnomaly("SIP_UPSTREAM_FAILURE", "ERROR", scanAt.Add(-2*time.Minute))
	insertAnomaly("A_TURN_LATENCY_HIGH", "INFO", scanAt.Add(-2*time.Minute))

	task, err := st.ScheduledTasks().Create(ctx, scheduledtask.Task{
		ID: uuid.New(), Name: "Call chain", Type: scheduledtask.TypeCallChainMonitor,
		Channels: []scheduledtask.Channel{scheduledtask.ChannelSMS, scheduledtask.ChannelDSHWorkbench},
		Channel:  scheduledtask.ChannelSMS, Recipients: []string{"13800138000"},
		DSHRecipients: []string{"2078974"},
		DSHNotification: tasknotify.DSHNotification{
			TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190",
		},
		ScanIntervalSec: 60, IsEnabled: true, Status: scheduledtask.StatusActive,
		LastCheckedAt: &cursorStart, ScanCursorAt: &cursorStart,
	})
	if err != nil {
		t.Fatalf("create call-chain task: %v", err)
	}

	var captured []scheduledtask.CallChainFinding
	build := func(findings []scheduledtask.CallChainFinding) []scheduledtask.Delivery {
		captured = append(captured, findings...)
		deliveries := make([]scheduledtask.Delivery, 0, len(findings))
		for _, finding := range findings {
			occurredAt := finding.OccurredAt
			deliveries = append(deliveries, scheduledtask.Delivery{
				ID: uuid.New(), TaskID: task.ID, Channel: scheduledtask.ChannelSMS,
				Recipient: task.Recipients[0], TaskName: task.Name,
				CallID: finding.CallID, FromNumber: finding.FromNumber, ToNumber: finding.ToNumber,
				AnomalySeverity: finding.Severity, AnomalyCode: finding.Code,
				AnomalyTitle: finding.Title, AnomalySummary: finding.Summary,
				AnomalyOccurredAt: &occurredAt, Status: scheduledtask.DeliveryStatusPending,
				CreatedAt: scanAt, UpdatedAt: scanAt, NextAttemptAt: scanAt,
			})
		}
		return deliveries
	}

	scanned, err := st.ScheduledTasks().ScanCallChain(ctx, task, scanAt, cursorTo, build)
	if err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if len(captured) != 1 || captured[0].Code != "SIP_UPSTREAM_FAILURE" ||
		captured[0].FromNumber != "2123" || captured[0].ToNumber != "8003" {
		t.Fatalf("first scan findings = %+v", captured)
	}
	if scanned.LastCheckedAt == nil || !scanned.LastCheckedAt.Equal(scanAt) ||
		scanned.ScanCursorAt == nil || !scanned.ScanCursorAt.Equal(cursorTo) ||
		scanned.Status != scheduledtask.StatusActive {
		t.Fatalf("scan cursor state = %+v", scanned)
	}
	history, err := st.ScheduledTasks().Deliveries(ctx, task.ID)
	if err != nil || len(history) != 1 || history[0].CallID != callID ||
		history[0].AnomalyCode != "SIP_UPSTREAM_FAILURE" || history[0].AnomalySeverity != "ERROR" {
		t.Fatalf("first scan history = %+v, %v", history, err)
	}
	claimed, err := st.ScheduledTasks().Claim(ctx, scanAt, nil)
	if err != nil || claimed.ID != history[0].ID || claimed.CallID != callID ||
		claimed.AnomalyCode != "SIP_UPSTREAM_FAILURE" {
		t.Fatalf("claim call-chain delivery = %+v, %v", claimed, err)
	}
	claimed.Status, claimed.UpdatedAt = scheduledtask.DeliveryStatusAccepted, scanAt
	if err := st.ScheduledTasks().Finish(ctx, claimed); err != nil {
		t.Fatalf("finish call-chain delivery: %v", err)
	}

	// Rebuilding the same call updates the summary timestamp. The already
	// delivered anomaly must not be delivered again.
	if _, err := db.ExecContext(ctx, `UPDATE call_chain_summary SET updated_at = $2 WHERE call_id = $1`, callID, scanAt); err != nil {
		t.Fatal(err)
	}
	captured = nil
	scanned, err = st.ScheduledTasks().ScanCallChain(ctx, scanned, scanAt.Add(time.Minute), scanAt.Add(30*time.Second), build)
	if err != nil {
		t.Fatalf("repeat scan: %v", err)
	}
	if len(captured) != 0 {
		t.Fatalf("repeat scan redelivered findings: %+v", captured)
	}
	history, err = st.ScheduledTasks().Deliveries(ctx, task.ID)
	if err != nil || len(history) != 1 {
		t.Fatalf("repeat scan history = %+v, %v", history, err)
	}

	// A new anomaly on the same call is delivered once, independently of the
	// earlier one.
	insertAnomaly("AI_PROVIDER_RECOVERABLE_ERROR", "WARN", scanAt)
	if _, err := db.ExecContext(ctx, `UPDATE call_chain_summary SET updated_at = $2 WHERE call_id = $1`, callID, scanAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	captured = nil
	scanned, err = st.ScheduledTasks().ScanCallChain(ctx, scanned, scanAt.Add(2*time.Minute), scanAt.Add(90*time.Second), build)
	if err != nil {
		t.Fatalf("new-anomaly scan: %v", err)
	}
	if len(captured) != 1 || captured[0].Code != "AI_PROVIDER_RECOVERABLE_ERROR" ||
		captured[0].Severity != "WARN" {
		t.Fatalf("new-anomaly findings = %+v", captured)
	}
	history, err = st.ScheduledTasks().Deliveries(ctx, task.ID)
	if err != nil || len(history) != 2 {
		t.Fatalf("new-anomaly history = %+v, %v", history, err)
	}
	codes := map[string]bool{}
	for _, delivery := range history {
		codes[delivery.AnomalyCode] = true
	}
	if !codes["SIP_UPSTREAM_FAILURE"] || !codes["AI_PROVIDER_RECOVERABLE_ERROR"] {
		t.Fatalf("delivery codes = %v", codes)
	}

	stale := scanned
	stale.Revision--
	if _, err := st.ScheduledTasks().ScanCallChain(ctx, stale, scanAt.Add(3*time.Minute), scanAt.Add(2*time.Minute+30*time.Second), build); err != scheduledtask.ErrConflict {
		t.Fatalf("stale scan revision = %v, want conflict", err)
	}

	disabled, err := st.ScheduledTasks().Create(ctx, scheduledtask.Task{
		ID: uuid.New(), Name: "Disabled chain", Type: scheduledtask.TypeCallChainMonitor,
		Channels: []scheduledtask.Channel{scheduledtask.ChannelSMS}, Channel: scheduledtask.ChannelSMS,
		Recipients: []string{"13800138000"}, ScanIntervalSec: 60,
		IsEnabled: false, Status: scheduledtask.StatusDisabled,
	})
	if err != nil || disabled.LastCheckedAt != nil || disabled.ScanCursorAt != nil {
		t.Fatalf("disabled call-chain task cursor = %+v, %v", disabled, err)
	}
	disabled.IsEnabled, disabled.Status = true, scheduledtask.StatusActive
	enabled, err := st.ScheduledTasks().Update(ctx, disabled)
	if err != nil || enabled.LastCheckedAt == nil || enabled.ScanCursorAt == nil ||
		!enabled.ScanCursorAt.Equal(*enabled.LastCheckedAt) ||
		time.Since(*enabled.LastCheckedAt) < 0 || time.Since(*enabled.LastCheckedAt) > time.Minute {
		t.Fatalf("enabled call-chain task cursor = %+v, %v", enabled, err)
	}
	priorCursor := *enabled.ScanCursorAt
	enabled.Name = "Renamed chain"
	renamed, err := st.ScheduledTasks().Update(ctx, enabled)
	if err != nil || renamed.ScanCursorAt == nil || !renamed.ScanCursorAt.Equal(priorCursor) {
		t.Fatalf("renamed call-chain task cursor = %+v, %v", renamed, err)
	}
	dshOnly, err := st.ScheduledTasks().Create(ctx, scheduledtask.Task{
		ID: uuid.New(), Name: "DSH-only chain", Type: scheduledtask.TypeCallChainMonitor,
		Channel: scheduledtask.ChannelDSHWorkbench, Channels: []scheduledtask.Channel{scheduledtask.ChannelDSHWorkbench},
		DSHRecipients: []string{"2078974"},
		DSHNotification: tasknotify.DSHNotification{
			TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190",
		},
		ScanIntervalSec: 60, IsEnabled: true, Status: scheduledtask.StatusActive,
	})
	if err != nil || len(dshOnly.Recipients) != 0 || len(dshOnly.DSHRecipients) != 1 ||
		dshOnly.Channel != scheduledtask.ChannelDSHWorkbench || dshOnly.Channels[0] != scheduledtask.ChannelDSHWorkbench {
		t.Fatalf("DSH-only call-chain task = %+v, %v", dshOnly, err)
	}
}
