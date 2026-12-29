// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pressly/goose/v3"
	"github.com/rasonyang/ai-native-callcenter/internal/callchainmonitor"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

func TestCallChainMonitorScanIsIncrementalAndDurable(t *testing.T) {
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
		(call_id, from_number, to_number, started_at, updated_at) VALUES ($1, '2123', '8003', $2, $3)`,
		callID, scanAt.Add(-3*time.Minute), scanAt.Add(-2*time.Minute)); err != nil {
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

	task, err := st.CallChainMonitors().Create(ctx, callchainmonitor.Task{
		ID: uuid.New(), Name: "Call chain",
		Channels:      []callchainmonitor.Channel{callchainmonitor.ChannelSMS, callchainmonitor.ChannelDSHWorkbench},
		SMSRecipients: []string{"13800138000"}, DSHRecipients: []string{"2078974"},
		DSHNotification: tasknotify.DSHNotification{
			TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190",
		},
		ScanIntervalSec: 60, IsEnabled: true, Status: callchainmonitor.StatusActive,
		LastScannedAt: &cursorStart, ScanCursorAt: &cursorStart,
	})
	if err != nil {
		t.Fatalf("create call-chain monitor: %v", err)
	}

	var captured []callchainmonitor.Finding
	build := func(findings []callchainmonitor.Finding) []callchainmonitor.Delivery {
		captured = append(captured, findings...)
		deliveries := make([]callchainmonitor.Delivery, 0, len(findings))
		for _, finding := range findings {
			occurredAt := finding.OccurredAt
			deliveries = append(deliveries, callchainmonitor.Delivery{
				ID: uuid.New(), TaskID: task.ID, Channel: callchainmonitor.ChannelSMS,
				Recipient: task.SMSRecipients[0], CallID: finding.CallID,
				FromNumber: finding.FromNumber, ToNumber: finding.ToNumber,
				AnomalySeverity: finding.Severity, AnomalyCode: finding.Code,
				AnomalyTitle: finding.Title, AnomalySummary: finding.Summary,
				AnomalyOccurredAt: &occurredAt, Status: callchainmonitor.DeliveryStatusPending,
				CreatedAt: scanAt, UpdatedAt: scanAt, NextAttemptAt: scanAt,
			})
		}
		return deliveries
	}

	scanned, err := st.CallChainMonitors().Scan(ctx, task, scanAt, cursorTo, build)
	if err != nil {
		t.Fatalf("first scan: %v", err)
	}
	if len(captured) != 1 || captured[0].Code != "SIP_UPSTREAM_FAILURE" ||
		captured[0].FromNumber != "2123" || captured[0].ToNumber != "8003" ||
		!captured[0].CallStartedAt.Equal(scanAt.Add(-3*time.Minute)) {
		t.Fatalf("first scan findings = %+v", captured)
	}
	if scanned.LastScannedAt == nil || !scanned.LastScannedAt.Equal(scanAt) ||
		scanned.ScanCursorAt == nil || !scanned.ScanCursorAt.Equal(cursorTo) ||
		scanned.Status != callchainmonitor.StatusActive {
		t.Fatalf("scan cursor state = %+v", scanned)
	}
	history, err := st.CallChainMonitors().Deliveries(ctx, task.ID)
	if err != nil || len(history) != 1 || history[0].CallID != callID ||
		history[0].AnomalyCode != "SIP_UPSTREAM_FAILURE" || history[0].AnomalySeverity != "ERROR" {
		t.Fatalf("first scan history = %+v, %v", history, err)
	}
	claimed, err := st.CallChainMonitors().Claim(ctx, scanAt)
	if err != nil || claimed.ID != history[0].ID || claimed.CallID != callID ||
		claimed.AnomalyCode != "SIP_UPSTREAM_FAILURE" {
		t.Fatalf("claim monitor delivery = %+v, %v", claimed, err)
	}
	claimed.Status, claimed.UpdatedAt = callchainmonitor.DeliveryStatusAccepted, scanAt
	if err := st.CallChainMonitors().Finish(ctx, claimed); err != nil {
		t.Fatalf("finish monitor delivery: %v", err)
	}

	// Rebuilding the same call updates the summary timestamp. The already
	// delivered anomaly must not be delivered again.
	if _, err := db.ExecContext(ctx, `UPDATE call_chain_summary SET updated_at = $2 WHERE call_id = $1`, callID, scanAt); err != nil {
		t.Fatal(err)
	}
	captured = nil
	scanned, err = st.CallChainMonitors().Scan(ctx, scanned, scanAt.Add(time.Minute), scanAt.Add(30*time.Second), build)
	if err != nil {
		t.Fatalf("repeat scan: %v", err)
	}
	if len(captured) != 0 {
		t.Fatalf("repeat scan redelivered findings: %+v", captured)
	}
	history, err = st.CallChainMonitors().Deliveries(ctx, task.ID)
	if err != nil || len(history) != 1 {
		t.Fatalf("repeat scan history = %+v, %v", history, err)
	}

	insertAnomaly("AI_PROVIDER_RECOVERABLE_ERROR", "WARN", scanAt)
	if _, err := db.ExecContext(ctx, `UPDATE call_chain_summary SET updated_at = $2 WHERE call_id = $1`, callID, scanAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	captured = nil
	scanned, err = st.CallChainMonitors().Scan(ctx, scanned, scanAt.Add(2*time.Minute), scanAt.Add(90*time.Second), build)
	if err != nil {
		t.Fatalf("new-anomaly scan: %v", err)
	}
	if len(captured) != 1 || captured[0].Code != "AI_PROVIDER_RECOVERABLE_ERROR" ||
		captured[0].Severity != "WARN" {
		t.Fatalf("new-anomaly findings = %+v", captured)
	}
	history, err = st.CallChainMonitors().Deliveries(ctx, task.ID)
	if err != nil || len(history) != 2 {
		t.Fatalf("new-anomaly history = %+v, %v", history, err)
	}

	stale := scanned
	stale.Revision--
	if _, err := st.CallChainMonitors().Scan(ctx, stale, scanAt.Add(3*time.Minute), scanAt.Add(2*time.Minute+30*time.Second), build); err != callchainmonitor.ErrConflict {
		t.Fatalf("stale scan revision = %v, want conflict", err)
	}

	disabled, err := st.CallChainMonitors().Create(ctx, callchainmonitor.Task{
		ID: uuid.New(), Name: "Disabled chain",
		Channels:      []callchainmonitor.Channel{callchainmonitor.ChannelSMS},
		SMSRecipients: []string{"13800138000"}, ScanIntervalSec: 60,
		IsEnabled: false, Status: callchainmonitor.StatusDisabled,
	})
	if err != nil || disabled.LastScannedAt != nil || disabled.ScanCursorAt != nil {
		t.Fatalf("disabled monitor cursor = %+v, %v", disabled, err)
	}
	disabled.IsEnabled, disabled.Status = true, callchainmonitor.StatusActive
	enabled, err := st.CallChainMonitors().Update(ctx, disabled)
	if err != nil || enabled.LastScannedAt == nil || enabled.ScanCursorAt == nil ||
		!enabled.ScanCursorAt.Equal(*enabled.LastScannedAt) ||
		time.Since(*enabled.LastScannedAt) < 0 || time.Since(*enabled.LastScannedAt) > time.Minute {
		t.Fatalf("enabled monitor cursor = %+v, %v", enabled, err)
	}
	priorCursor := *enabled.ScanCursorAt
	enabled.Name = "Renamed chain"
	renamed, err := st.CallChainMonitors().Update(ctx, enabled)
	if err != nil || renamed.ScanCursorAt == nil || !renamed.ScanCursorAt.Equal(priorCursor) {
		t.Fatalf("renamed monitor cursor = %+v, %v", renamed, err)
	}
	dshOnly, err := st.CallChainMonitors().Create(ctx, callchainmonitor.Task{
		ID: uuid.New(), Name: "DSH-only chain",
		Channels:      []callchainmonitor.Channel{callchainmonitor.ChannelDSHWorkbench},
		DSHRecipients: []string{"2078974"},
		DSHNotification: tasknotify.DSHNotification{
			TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190",
		},
		ScanIntervalSec: 60, IsEnabled: true, Status: callchainmonitor.StatusActive,
	})
	if err != nil || len(dshOnly.SMSRecipients) != 0 || len(dshOnly.DSHRecipients) != 1 ||
		dshOnly.Channels[0] != callchainmonitor.ChannelDSHWorkbench {
		t.Fatalf("DSH-only monitor = %+v, %v", dshOnly, err)
	}

	filteredCall := uuid.New()
	if _, err := db.ExecContext(ctx, `INSERT INTO call_chain_summary
		(call_id, from_number, to_number, updated_at) VALUES ($1, '2123', '8003', $2)`,
		filteredCall, scanAt.Add(4*time.Minute)); err != nil {
		t.Fatalf("insert filtered summary: %v", err)
	}
	for _, code := range []string{"SIP_UPSTREAM_FAILURE", "CALLER_AUDIO_TOO_QUIET"} {
		if _, err := db.ExecContext(ctx, `INSERT INTO call_chain_anomalies
			(call_id, code, category, stage, source, severity, user_impact, occurred_at, title, summary)
			VALUES ($1, $2, 'SIP', 'HANGUP', 'FS', 'ERROR', 'OUTAGE', $3, $2, 'test reason')`,
			filteredCall, code, scanAt.Add(4*time.Minute)); err != nil {
			t.Fatalf("insert filtered anomaly %s: %v", code, err)
		}
	}
	filtered, err := st.CallChainMonitors().Create(ctx, callchainmonitor.Task{
		ID: uuid.New(), Name: "Quiet callers only",
		Channels:      []callchainmonitor.Channel{callchainmonitor.ChannelSMS},
		AnomalyCodes:  []string{"CALLER_AUDIO_TOO_QUIET"},
		SMSRecipients: []string{"13800138000"}, ScanIntervalSec: 60,
		IsEnabled: true, Status: callchainmonitor.StatusActive,
		LastScannedAt: &cursorStart, ScanCursorAt: &cursorStart,
	})
	if err != nil {
		t.Fatalf("create filtered monitor: %v", err)
	}
	captured = nil
	_, err = st.CallChainMonitors().Scan(ctx, filtered, scanAt.Add(5*time.Minute), scanAt.Add(4*time.Minute+30*time.Second), build)
	if err != nil {
		t.Fatalf("filtered scan: %v", err)
	}
	if len(captured) != 1 || captured[0].Code != "CALLER_AUDIO_TOO_QUIET" || captured[0].CallID != filteredCall {
		t.Fatalf("filtered scan findings = %+v", captured)
	}
}
