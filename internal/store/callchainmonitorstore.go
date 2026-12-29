// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rasonyang/ai-native-callcenter/internal/callchainmonitor"
	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

type CallChainMonitorStore struct {
	queries *queries.Queries
	pool    *pgxpool.Pool
}

func (s *Store) CallChainMonitors() *CallChainMonitorStore {
	return &CallChainMonitorStore{queries: s.Queries, pool: s.Pool}
}

func (s *CallChainMonitorStore) List(ctx context.Context) ([]callchainmonitor.Task, error) {
	rows, err := s.queries.ListCallChainMonitorTasks(ctx)
	if err != nil {
		return nil, err
	}
	tasks := make([]callchainmonitor.Task, 0, len(rows))
	for _, row := range rows {
		task, err := callChainMonitorTaskFrom(row)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, nil
}

func (s *CallChainMonitorStore) Create(ctx context.Context, task callchainmonitor.Task) (callchainmonitor.Task, error) {
	input, err := callChainMonitorTaskParams(task)
	if err != nil {
		return callchainmonitor.Task{}, err
	}
	row, err := s.queries.InsertCallChainMonitorTask(ctx, input)
	if err != nil {
		return callchainmonitor.Task{}, err
	}
	return callChainMonitorTaskFrom(row)
}

func (s *CallChainMonitorStore) Update(ctx context.Context, task callchainmonitor.Task) (callchainmonitor.Task, error) {
	var updated callchainmonitor.Task
	err := txFor(ctx, s.pool, func(transaction *queries.Queries) error {
		current, err := lockCallChainMonitorTask(ctx, transaction, task.ID)
		if err != nil {
			return err
		}
		if task.Revision != 0 && current.Revision != task.Revision {
			return callchainmonitor.ErrConflict
		}
		previous, err := callChainMonitorTaskFrom(current)
		if err != nil {
			return err
		}
		if sameCallChainMonitorConfig(previous, task) {
			row, err := transaction.RenameCallChainMonitorTask(ctx, queries.RenameCallChainMonitorTaskParams{
				ID: task.ID, Name: task.Name,
			})
			if err != nil {
				return err
			}
			updated, err = callChainMonitorTaskFrom(row)
			return err
		}
		if task.IsEnabled && !previous.IsEnabled {
			now := time.Now().UTC()
			task.LastScannedAt, task.ScanCursorAt = &now, &now
		} else {
			task.LastScannedAt, task.ScanCursorAt = previous.LastScannedAt, previous.ScanCursorAt
		}
		input, err := callChainMonitorTaskParams(task)
		if err != nil {
			return err
		}
		row, err := transaction.UpdateCallChainMonitorTask(ctx, queries.UpdateCallChainMonitorTaskParams(input))
		if err != nil {
			return err
		}
		updated, err = callChainMonitorTaskFrom(row)
		if err != nil {
			return err
		}
		return transaction.CancelPendingCallChainMonitorDeliveries(ctx, task.ID)
	})
	return updated, err
}

func (s *CallChainMonitorStore) Delete(ctx context.Context, id uuid.UUID) error {
	affected, err := s.queries.DeleteCallChainMonitorTask(ctx, id)
	if err == nil && affected == 0 {
		return callchainmonitor.ErrNotFound
	}
	return err
}

func (s *CallChainMonitorStore) Deliveries(ctx context.Context, id uuid.UUID) ([]callchainmonitor.Delivery, error) {
	rows, err := s.queries.ListCallChainMonitorDeliveries(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		exists, err := s.queries.CallChainMonitorTaskExists(ctx, id)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, callchainmonitor.ErrNotFound
		}
	}
	deliveries := make([]callchainmonitor.Delivery, 0, len(rows))
	for _, row := range rows {
		delivery, err := callChainMonitorDeliveryFrom(row)
		if err != nil {
			return nil, err
		}
		deliveries = append(deliveries, delivery)
	}
	return deliveries, nil
}

func (s *CallChainMonitorStore) EnqueueTest(ctx context.Context, id uuid.UUID, revision int64, deliveries []callchainmonitor.Delivery, now time.Time) error {
	return txFor(ctx, s.pool, func(transaction *queries.Queries) error {
		task, err := lockCallChainMonitorTask(ctx, transaction, id)
		if err != nil {
			return err
		}
		if task.Revision != revision {
			return callchainmonitor.ErrConflict
		}
		if task.LastTestAt.Valid && now.Before(task.LastTestAt.Time.Add(time.Minute)) {
			return callchainmonitor.ErrRateLimited
		}
		if err := transaction.SetCallChainMonitorTestAt(ctx, queries.SetCallChainMonitorTestAtParams{
			ID: id, LastTestAt: stamp(now),
		}); err != nil {
			return err
		}
		return insertCallChainMonitorDeliveries(ctx, transaction, deliveries)
	})
}

func (s *CallChainMonitorStore) Claim(ctx context.Context, now time.Time) (callchainmonitor.Delivery, error) {
	if err := s.queries.ExpireCallChainMonitorDeliveries(ctx, stamp(now)); err != nil {
		return callchainmonitor.Delivery{}, err
	}
	row, err := s.queries.ClaimCallChainMonitorDelivery(ctx, queries.ClaimCallChainMonitorDeliveryParams{
		ClaimedAt: stamp(now), LeaseUntil: stamp(now.Add(time.Minute)),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = callchainmonitor.ErrNoDelivery
	}
	if err != nil {
		return callchainmonitor.Delivery{}, err
	}
	return callChainMonitorDeliveryFrom(row)
}

func (s *CallChainMonitorStore) Finish(ctx context.Context, delivery callchainmonitor.Delivery) error {
	next := delivery.NextAttemptAt
	if next.IsZero() {
		next = delivery.UpdatedAt
	}
	affected, err := s.queries.FinishCallChainMonitorDelivery(ctx, queries.FinishCallChainMonitorDeliveryParams{
		ID: delivery.ID, Attempts: int32(delivery.Attempts), Status: string(delivery.Status),
		UpdatedAt: stamp(delivery.UpdatedAt), NextAttemptAt: stamp(next),
		ProviderMessageID: delivery.ProviderMessageID, LastError: delivery.LastError,
	})
	if err == nil && affected == 0 {
		return callchainmonitor.ErrConflict
	}
	return err
}

func (s *CallChainMonitorStore) Scan(ctx context.Context, task callchainmonitor.Task, scannedAt, cursorTo time.Time, build func([]callchainmonitor.Finding) []callchainmonitor.Delivery) (callchainmonitor.Task, error) {
	var updated callchainmonitor.Task
	err := txFor(ctx, s.pool, func(transaction *queries.Queries) error {
		row, err := lockCallChainMonitorTask(ctx, transaction, task.ID)
		if err != nil {
			return err
		}
		if row.Revision != task.Revision {
			return callchainmonitor.ErrConflict
		}
		current, err := callChainMonitorTaskFrom(row)
		if err != nil {
			return err
		}
		if !current.IsEnabled {
			return callchainmonitor.ErrConflict
		}
		from := cursorTo
		if row.ScanCursorAt.Valid {
			from = row.ScanCursorAt.Time
		}
		var findings []callchainmonitor.Finding
		if cursorTo.After(from) {
			rows, err := transaction.ListCallChainMonitorAnomaliesForTask(ctx, queries.ListCallChainMonitorAnomaliesForTaskParams{
				FromAt: stamp(from), ToAt: stamp(cursorTo), TaskID: task.ID,
			})
			if err != nil {
				return err
			}
			findings = make([]callchainmonitor.Finding, 0, len(rows))
			for _, finding := range rows {
				if len(current.AnomalyCodes) > 0 && !slices.Contains(current.AnomalyCodes, finding.Code) {
					continue
				}
				findings = append(findings, callchainmonitor.Finding{
					CallID: finding.CallID, FromNumber: finding.FromNumber, ToNumber: finding.ToNumber,
					Severity: finding.Severity, Code: finding.Code, Title: finding.Title,
					Summary: finding.Summary, OccurredAt: finding.OccurredAt.Time,
					CallStartedAt: finding.CallStartedAt.Time,
				})
			}
		}
		if err := insertCallChainMonitorDeliveries(ctx, transaction, build(findings)); err != nil {
			return err
		}
		affected, err := transaction.SetCallChainMonitorScan(ctx, queries.SetCallChainMonitorScanParams{
			ID: task.ID, Revision: task.Revision, ScannedAt: stamp(scannedAt), CursorAt: stamp(cursorTo),
		})
		if err != nil {
			return err
		}
		if affected == 0 {
			return callchainmonitor.ErrConflict
		}
		scanned, err := transaction.LockCallChainMonitorTask(ctx, task.ID)
		if err != nil {
			return err
		}
		updated, err = callChainMonitorTaskFrom(scanned)
		return err
	})
	return updated, err
}

func lockCallChainMonitorTask(ctx context.Context, transaction *queries.Queries, id uuid.UUID) (queries.CallChainMonitorTask, error) {
	row, err := transaction.LockCallChainMonitorTask(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = callchainmonitor.ErrNotFound
	}
	return row, err
}

func insertCallChainMonitorDeliveries(ctx context.Context, transaction *queries.Queries, deliveries []callchainmonitor.Delivery) error {
	for _, delivery := range deliveries {
		options, err := json.Marshal(delivery.DSHNotification)
		if err != nil {
			return fmt.Errorf("encode call-chain monitor DSH notification: %w", err)
		}
		err = transaction.InsertCallChainMonitorDelivery(ctx, queries.InsertCallChainMonitorDeliveryParams{
			ID: delivery.ID, TaskID: delivery.TaskID, Channel: string(delivery.Channel),
			Recipient: delivery.Recipient, IsTest: delivery.IsTest, Status: string(delivery.Status),
			CreatedAt: stamp(delivery.CreatedAt), SmsContent: delivery.SMSContent,
			DshNotification: options, CallID: callChainMonitorUUID(delivery.CallID),
			FromNumber: delivery.FromNumber, ToNumber: delivery.ToNumber,
			AnomalySeverity: delivery.AnomalySeverity, AnomalyCode: delivery.AnomalyCode,
			AnomalyTitle: delivery.AnomalyTitle, AnomalySummary: delivery.AnomalySummary,
			AnomalyOccurredAt: scheduledTaskStamp(delivery.AnomalyOccurredAt),
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func callChainMonitorTaskParams(task callchainmonitor.Task) (queries.InsertCallChainMonitorTaskParams, error) {
	options, err := json.Marshal(task.DSHNotification)
	if err != nil {
		return queries.InsertCallChainMonitorTaskParams{}, fmt.Errorf("encode call-chain monitor DSH notification: %w", err)
	}
	channels := make([]string, len(task.Channels))
	for index, channel := range task.Channels {
		channels[index] = string(channel)
	}
	return queries.InsertCallChainMonitorTaskParams{
		ID: task.ID, Name: task.Name, IsEnabled: task.IsEnabled, Status: string(task.Status),
		ScanIntervalSec: int32(task.ScanIntervalSec), Channels: channels,
		AnomalyCodes:  callChainMonitorStrings(task.AnomalyCodes),
		SmsRecipients: callChainMonitorStrings(task.SMSRecipients),
		DshRecipients: callChainMonitorStrings(task.DSHRecipients), DshNotification: options,
		LastScannedAt: scheduledTaskStamp(task.LastScannedAt), ScanCursorAt: scheduledTaskStamp(task.ScanCursorAt),
	}, nil
}

func sameCallChainMonitorConfig(previous, next callchainmonitor.Task) bool {
	return previous.IsEnabled == next.IsEnabled && previous.ScanIntervalSec == next.ScanIntervalSec &&
		slices.Equal(previous.Channels, next.Channels) &&
		slices.Equal(previous.AnomalyCodes, next.AnomalyCodes) &&
		slices.Equal(previous.SMSRecipients, next.SMSRecipients) &&
		slices.Equal(previous.DSHRecipients, next.DSHRecipients) &&
		previous.DSHNotification == next.DSHNotification
}

func callChainMonitorTaskFrom(row queries.CallChainMonitorTask) (callchainmonitor.Task, error) {
	var options tasknotify.DSHNotification
	if err := json.Unmarshal(row.DshNotification, &options); err != nil {
		return callchainmonitor.Task{}, fmt.Errorf("decode call-chain monitor DSH notification: %w", err)
	}
	channels := make([]callchainmonitor.Channel, len(row.Channels))
	for index, channel := range row.Channels {
		channels[index] = callchainmonitor.Channel(channel)
	}
	return callchainmonitor.Task{
		ID: row.ID, Revision: row.Revision, Name: row.Name, IsEnabled: row.IsEnabled,
		Status: callchainmonitor.Status(row.Status), ScanIntervalSec: int(row.ScanIntervalSec),
		Channels: channels, AnomalyCodes: row.AnomalyCodes,
		SMSRecipients: row.SmsRecipients, DSHRecipients: row.DshRecipients,
		DSHNotification: options, LastScannedAt: timeOrNil(row.LastScannedAt),
		ScanCursorAt: timeOrNil(row.ScanCursorAt),
	}, nil
}

func callChainMonitorDeliveryFrom(row queries.CallChainMonitorDelivery) (callchainmonitor.Delivery, error) {
	var options tasknotify.DSHNotification
	if err := json.Unmarshal(row.DshNotification, &options); err != nil {
		return callchainmonitor.Delivery{}, fmt.Errorf("decode call-chain monitor delivery DSH notification: %w", err)
	}
	return callchainmonitor.Delivery{
		ID: row.ID, TaskID: row.TaskID, Channel: callchainmonitor.Channel(row.Channel),
		Recipient: row.Recipient, IsTest: row.IsTest, Status: callchainmonitor.DeliveryStatus(row.Status),
		Attempts: int(row.Attempts), CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time,
		NextAttemptAt: row.NextAttemptAt.Time, ProviderMessageID: row.ProviderMessageID,
		SMSContent: row.SmsContent, DSHNotification: options, CallID: callChainMonitorUUIDValue(row.CallID),
		FromNumber: row.FromNumber, ToNumber: row.ToNumber, AnomalySeverity: row.AnomalySeverity,
		AnomalyCode: row.AnomalyCode, AnomalyTitle: row.AnomalyTitle, AnomalySummary: row.AnomalySummary,
		AnomalyOccurredAt: timeOrNil(row.AnomalyOccurredAt), LastError: row.LastError,
	}, nil
}

func callChainMonitorStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func callChainMonitorUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func callChainMonitorUUIDValue(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}
