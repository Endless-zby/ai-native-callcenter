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
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rasonyang/ai-native-callcenter/internal/scheduledtask"
	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

type ScheduledTaskStore struct {
	queries *queries.Queries
	pool    *pgxpool.Pool
}

func (s *Store) ScheduledTasks() *ScheduledTaskStore {
	return &ScheduledTaskStore{queries: s.Queries, pool: s.Pool}
}

func (s *ScheduledTaskStore) List(ctx context.Context) ([]scheduledtask.Task, error) {
	rows, err := s.queries.ListScheduledTasks(ctx)
	if err != nil {
		return nil, err
	}
	tasks := make([]scheduledtask.Task, 0, len(rows))
	for _, row := range rows {
		task, err := scheduledTaskFrom(row)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, task)
	}
	return tasks, nil
}

func (s *ScheduledTaskStore) Create(ctx context.Context, task scheduledtask.Task) (scheduledtask.Task, error) {
	input, err := scheduledTaskParams(task)
	if err != nil {
		return scheduledtask.Task{}, err
	}
	row, err := s.queries.InsertScheduledTask(ctx, input)
	if err != nil {
		return scheduledtask.Task{}, err
	}
	return scheduledTaskFrom(row)
}

func (s *ScheduledTaskStore) Update(ctx context.Context, task scheduledtask.Task) (scheduledtask.Task, error) {
	var updated scheduledtask.Task
	err := txFor(ctx, s.pool, func(transaction *queries.Queries) error {
		current, err := lockScheduledTask(ctx, transaction, task.ID)
		if err != nil {
			return err
		}
		if task.Revision != 0 && current.Revision != task.Revision {
			return scheduledtask.ErrConflict
		}
		previous, err := scheduledTaskFrom(current)
		if err != nil {
			return err
		}
		if sameScheduledTaskConfig(previous, task) {
			row, err := transaction.RenameScheduledTask(ctx, queries.RenameScheduledTaskParams{
				ID: task.ID, Name: task.Name,
			})
			if err != nil {
				return err
			}
			updated, err = scheduledTaskFrom(row)
			return err
		}
		if task.Type == scheduledtask.TypeCallChainMonitor {
			if task.IsEnabled && (!previous.IsEnabled || previous.Type != task.Type) {
				now := time.Now().UTC()
				task.LastCheckedAt, task.ScanCursorAt = &now, &now
			} else {
				task.LastCheckedAt, task.ScanCursorAt = previous.LastCheckedAt, previous.ScanCursorAt
			}
		} else {
			task.LastCheckedAt, task.ScanCursorAt = nil, nil
		}
		input, err := scheduledTaskParams(task)
		if err != nil {
			return err
		}
		row, err := transaction.UpdateScheduledTask(ctx, queries.UpdateScheduledTaskParams(input))
		if err != nil {
			return err
		}
		updated, err = scheduledTaskFrom(row)
		if err != nil {
			return err
		}
		return transaction.CancelPendingScheduledTaskAlerts(ctx, task.ID)
	})
	return updated, err
}

func (s *ScheduledTaskStore) Delete(ctx context.Context, id uuid.UUID) error {
	affected, err := s.queries.DeleteScheduledTask(ctx, id)
	if err == nil && affected == 0 {
		return scheduledtask.ErrNotFound
	}
	return err
}

func (s *ScheduledTaskStore) ScanCallChain(ctx context.Context, task scheduledtask.Task, checkedAt, cursorTo time.Time, build func([]scheduledtask.CallChainFinding) []scheduledtask.Delivery) (scheduledtask.Task, error) {
	var updated scheduledtask.Task
	err := txFor(ctx, s.pool, func(transaction *queries.Queries) error {
		row, err := lockScheduledTask(ctx, transaction, task.ID)
		if err != nil {
			return err
		}
		if row.Revision != task.Revision {
			return scheduledtask.ErrConflict
		}
		current, err := scheduledTaskFrom(row)
		if err != nil {
			return err
		}
		if current.Type != scheduledtask.TypeCallChainMonitor || !current.IsEnabled {
			return scheduledtask.ErrConflict
		}
		from := cursorTo
		if row.ScanCursorAt.Valid {
			from = row.ScanCursorAt.Time
		}
		var findings []scheduledtask.CallChainFinding
		if cursorTo.After(from) {
			rows, err := transaction.ListCallChainAnomaliesForTask(ctx, queries.ListCallChainAnomaliesForTaskParams{
				FromAt: stamp(from), ToAt: stamp(cursorTo), TaskID: task.ID,
			})
			if err != nil {
				return err
			}
			findings = make([]scheduledtask.CallChainFinding, 0, len(rows))
			for _, finding := range rows {
				findings = append(findings, scheduledtask.CallChainFinding{
					CallID: finding.CallID, FromNumber: finding.FromNumber, ToNumber: finding.ToNumber,
					Severity: finding.Severity, Code: finding.Code, Title: finding.Title,
					Summary: finding.Summary, OccurredAt: finding.OccurredAt.Time,
				})
			}
		}
		if err := insertScheduledTaskDeliveries(ctx, transaction, build(findings)); err != nil {
			return err
		}
		affected, err := transaction.SetScheduledTaskScan(ctx, queries.SetScheduledTaskScanParams{
			ID: task.ID, Revision: task.Revision, CheckedAt: stamp(checkedAt), CursorAt: stamp(cursorTo),
		})
		if err != nil {
			return err
		}
		if affected == 0 {
			return scheduledtask.ErrConflict
		}
		scanned, err := transaction.LockScheduledTask(ctx, task.ID)
		if err != nil {
			return err
		}
		updated, err = scheduledTaskFrom(scanned)
		return err
	})
	return updated, err
}

func (s *ScheduledTaskStore) Observe(ctx context.Context, task scheduledtask.Task, previousCheckedAt *time.Time, cancelPriorAlerts bool, deliveries []scheduledtask.Delivery) error {
	var available *int32
	if task.AvailableAgentCount != nil {
		count := int32(*task.AvailableAgentCount)
		available = &count
	}
	return txFor(ctx, s.pool, func(transaction *queries.Queries) error {
		affected, err := transaction.ObserveScheduledTask(ctx, queries.ObserveScheduledTaskParams{
			ID:                  task.ID,
			Revision:            task.Revision,
			QueueID:             scheduledTaskUUID(task.QueueID),
			QueueIds:            scheduledTaskQueueIDs(task.QueueIDs),
			Status:              string(task.Status),
			AvailableAgentCount: available,
			UnavailableSinceAt:  scheduledTaskStamp(task.UnavailableSinceAt),
			LastCheckedAt:       scheduledTaskStamp(task.LastCheckedAt),
			HasAlerted:          task.HasAlerted,
			PreviousCheckedAt:   scheduledTaskStamp(previousCheckedAt),
		})
		if err != nil {
			return err
		}
		if affected == 0 {
			return scheduledtask.ErrConflict
		}
		if cancelPriorAlerts || task.Status != scheduledtask.StatusUnavailable && task.Status != scheduledtask.StatusUnknown {
			if err := transaction.CancelPendingScheduledTaskAlerts(ctx, task.ID); err != nil {
				return err
			}
		}
		return insertScheduledTaskDeliveries(ctx, transaction, deliveries)
	})
}

func (s *ScheduledTaskStore) Deliveries(ctx context.Context, id uuid.UUID) ([]scheduledtask.Delivery, error) {
	rows, err := s.queries.ListScheduledTaskDeliveries(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		exists, err := s.queries.ScheduledTaskExists(ctx, id)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, scheduledtask.ErrNotFound
		}
	}
	deliveries := make([]scheduledtask.Delivery, 0, len(rows))
	for _, row := range rows {
		delivery, err := scheduledTaskDeliveryFrom(row)
		if err != nil {
			return nil, err
		}
		deliveries = append(deliveries, delivery)
	}
	return deliveries, nil
}

func (s *ScheduledTaskStore) EnqueueTest(ctx context.Context, id uuid.UUID, revision int64, deliveries []scheduledtask.Delivery, now time.Time) error {
	return txFor(ctx, s.pool, func(transaction *queries.Queries) error {
		task, err := lockScheduledTask(ctx, transaction, id)
		if err != nil {
			return err
		}
		if task.Revision != revision {
			return scheduledtask.ErrConflict
		}
		if task.LastTestAt.Valid && now.Before(task.LastTestAt.Time.Add(time.Minute)) {
			return scheduledtask.ErrRateLimited
		}
		if err := transaction.SetScheduledTaskTestAt(ctx, queries.SetScheduledTaskTestAtParams{
			ID: id, LastTestAt: stamp(now),
		}); err != nil {
			return err
		}
		return insertScheduledTaskDeliveries(ctx, transaction, deliveries)
	})
}

func (s *ScheduledTaskStore) Claim(ctx context.Context, now time.Time, alertTaskIDs []uuid.UUID) (scheduledtask.Delivery, error) {
	if err := s.queries.ExpireScheduledTaskDeliveries(ctx, stamp(now)); err != nil {
		return scheduledtask.Delivery{}, err
	}
	row, err := s.queries.ClaimScheduledTaskDelivery(ctx, queries.ClaimScheduledTaskDeliveryParams{
		ClaimedAt: stamp(now), LeaseUntil: stamp(now.Add(time.Minute)), AlertTaskIds: alertTaskIDs,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = scheduledtask.ErrNoDelivery
	}
	if err != nil {
		return scheduledtask.Delivery{}, err
	}
	return scheduledTaskDeliveryFrom(row)
}

func (s *ScheduledTaskStore) Finish(ctx context.Context, delivery scheduledtask.Delivery) error {
	next := delivery.NextAttemptAt
	if next.IsZero() {
		next = delivery.UpdatedAt
	}
	affected, err := s.queries.FinishScheduledTaskDelivery(ctx, queries.FinishScheduledTaskDeliveryParams{
		ID:                delivery.ID,
		Attempts:          int32(delivery.Attempts),
		Status:            string(delivery.Status),
		UpdatedAt:         stamp(delivery.UpdatedAt),
		NextAttemptAt:     stamp(next),
		ProviderMessageID: delivery.ProviderMessageID,
		LastError:         delivery.LastError,
	})
	if err == nil && affected == 0 {
		return scheduledtask.ErrConflict
	}
	return err
}

func lockScheduledTask(ctx context.Context, transaction *queries.Queries, id uuid.UUID) (queries.ScheduledTask, error) {
	row, err := transaction.LockScheduledTask(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = scheduledtask.ErrNotFound
	}
	return row, err
}

func insertScheduledTaskDeliveries(ctx context.Context, transaction *queries.Queries, deliveries []scheduledtask.Delivery) error {
	for _, delivery := range deliveries {
		options, err := json.Marshal(delivery.DSHNotification)
		if err != nil {
			return fmt.Errorf("encode scheduled delivery DSH notification: %w", err)
		}
		err = transaction.InsertScheduledTaskDelivery(ctx, queries.InsertScheduledTaskDeliveryParams{
			ID:                 delivery.ID,
			ScheduledTaskID:    delivery.TaskID,
			Channel:            string(delivery.Channel),
			Recipient:          delivery.Recipient,
			SmsContent:         delivery.SMSContent,
			DshNotification:    options,
			TaskName:           delivery.TaskName,
			DidNumber:          delivery.DIDNumber,
			QueueName:          delivery.QueueName,
			ThresholdSec:       int32(delivery.ThresholdSec),
			UnavailableSinceAt: scheduledTaskStamp(delivery.UnavailableSinceAt),
			IsTest:             delivery.IsTest,
			CreatedAt:          stamp(delivery.CreatedAt),
			CallID:             scheduledTaskUUID(delivery.CallID),
			FromNumber:         delivery.FromNumber,
			ToNumber:           delivery.ToNumber,
			AnomalySeverity:    delivery.AnomalySeverity,
			AnomalyCode:        delivery.AnomalyCode,
			AnomalyTitle:       delivery.AnomalyTitle,
			AnomalySummary:     delivery.AnomalySummary,
			AnomalyOccurredAt:  scheduledTaskStamp(delivery.AnomalyOccurredAt),
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func scheduledTaskParams(task scheduledtask.Task) (queries.InsertScheduledTaskParams, error) {
	if task.Type == "" {
		task.Type = scheduledtask.TypeBotQueueUnavailable
	}
	if len(task.Channels) == 0 && task.Channel != "" {
		task.Channels = []scheduledtask.Channel{task.Channel}
	}
	options, err := json.Marshal(task.DSHNotification)
	if err != nil {
		return queries.InsertScheduledTaskParams{}, fmt.Errorf("encode scheduled task DSH notification: %w", err)
	}
	window, err := json.Marshal(task.Window)
	if err != nil {
		return queries.InsertScheduledTaskParams{}, fmt.Errorf("encode scheduled task window: %w", err)
	}
	return queries.InsertScheduledTaskParams{
		ID:              task.ID,
		Name:            task.Name,
		TaskType:        string(task.Type),
		DidID:           scheduledTaskUUID(task.DIDID),
		FlowID:          scheduledTaskUUID(task.FlowID),
		QueueID:         scheduledTaskUUID(task.QueueID),
		QueueIds:        scheduledTaskQueueIDs(task.QueueIDs),
		ThresholdSec:    int32(task.ThresholdSec),
		IsEnabled:       task.IsEnabled,
		Window:          window,
		Channel:         string(task.Channel),
		Channels:        scheduledTaskChannels(task.Channels),
		Recipients:      scheduledTaskStrings(task.Recipients),
		DshRecipients:   scheduledTaskStrings(task.DSHRecipients),
		SmsContent:      task.SMSContent,
		DshNotification: options,
		ScanIntervalSec: scheduledTaskScanInterval(task.ScanIntervalSec),
		LastCheckedAt:   scheduledTaskStamp(task.LastCheckedAt),
		ScanCursorAt:    scheduledTaskStamp(task.ScanCursorAt),
		Status:          string(task.Status),
	}, nil
}

func sameScheduledTaskConfig(previous, next scheduledtask.Task) bool {
	sameWindow := previous.Window == nil && next.Window == nil ||
		previous.Window != nil && next.Window != nil && *previous.Window == *next.Window
	return sameWindow && previous.Type == next.Type && previous.IsEnabled == next.IsEnabled && previous.DIDID == next.DIDID &&
		previous.FlowID == next.FlowID && previous.QueueID == next.QueueID &&
		slices.Equal(previous.QueueIDs, next.QueueIDs) && previous.ThresholdSec == next.ThresholdSec &&
		previous.ScanIntervalSec == next.ScanIntervalSec &&
		previous.Channel == next.Channel && slices.Equal(previous.Channels, next.Channels) &&
		previous.SMSContent == next.SMSContent && previous.DSHNotification == next.DSHNotification &&
		slices.Equal(previous.Recipients, next.Recipients) && slices.Equal(previous.DSHRecipients, next.DSHRecipients)
}

func scheduledTaskFrom(row queries.ScheduledTask) (scheduledtask.Task, error) {
	var options tasknotify.DSHNotification
	if err := json.Unmarshal(row.DshNotification, &options); err != nil {
		return scheduledtask.Task{}, fmt.Errorf("decode scheduled task DSH notification: %w", err)
	}
	var window *scheduledtask.Window
	if err := json.Unmarshal(row.Window, &window); err != nil {
		return scheduledtask.Task{}, fmt.Errorf("decode scheduled task window: %w", err)
	}
	var available *int
	if row.AvailableAgentCount != nil {
		count := int(*row.AvailableAgentCount)
		available = &count
	}
	task := scheduledtask.Task{
		ID:                  row.ID,
		Revision:            row.Revision,
		Name:                row.Name,
		Type:                scheduledtask.TaskType(row.TaskType),
		QueueIDs:            row.QueueIds,
		ThresholdSec:        int(row.ThresholdSec),
		ScanIntervalSec:     int32Value(row.ScanIntervalSec),
		IsEnabled:           row.IsEnabled,
		Window:              window,
		Channel:             scheduledtask.Channel(row.Channel),
		Channels:            scheduledTaskChannelsFrom(row.Channels),
		Recipients:          row.Recipients,
		DSHRecipients:       row.DshRecipients,
		SMSContent:          row.SmsContent,
		DSHNotification:     options,
		Status:              scheduledtask.Status(row.Status),
		AvailableAgentCount: available,
		UnavailableSinceAt:  timeOrNil(row.UnavailableSinceAt),
		LastCheckedAt:       timeOrNil(row.LastCheckedAt),
		ScanCursorAt:        timeOrNil(row.ScanCursorAt),
		HasAlerted:          row.HasAlerted,
	}
	if row.DidID != nil {
		task.DIDID = *row.DidID
	}
	if row.FlowID != nil {
		task.FlowID = *row.FlowID
	}
	if row.QueueID != nil {
		task.QueueID = *row.QueueID
	}
	return task, nil
}

func scheduledTaskDeliveryFrom(row queries.ScheduledTaskDelivery) (scheduledtask.Delivery, error) {
	var options tasknotify.DSHNotification
	if err := json.Unmarshal(row.DshNotification, &options); err != nil {
		return scheduledtask.Delivery{}, fmt.Errorf("decode scheduled delivery DSH notification: %w", err)
	}
	return scheduledtask.Delivery{
		ID:                 row.ID,
		TaskID:             row.ScheduledTaskID,
		Channel:            scheduledtask.Channel(row.Channel),
		Recipient:          row.Recipient,
		SMSContent:         row.SmsContent,
		DSHNotification:    options,
		TaskName:           row.TaskName,
		DIDNumber:          row.DidNumber,
		QueueName:          row.QueueName,
		ThresholdSec:       int(row.ThresholdSec),
		UnavailableSinceAt: timeOrNil(row.UnavailableSinceAt),
		IsTest:             row.IsTest,
		Status:             scheduledtask.DeliveryStatus(row.Status),
		Attempts:           int(row.Attempts),
		CreatedAt:          row.CreatedAt.Time,
		UpdatedAt:          row.UpdatedAt.Time,
		NextAttemptAt:      row.NextAttemptAt.Time,
		ProviderMessageID:  row.ProviderMessageID,
		LastError:          row.LastError,
		CallID:             uuidValue(row.CallID),
		FromNumber:         row.FromNumber,
		ToNumber:           row.ToNumber,
		AnomalySeverity:    row.AnomalySeverity,
		AnomalyCode:        row.AnomalyCode,
		AnomalyTitle:       row.AnomalyTitle,
		AnomalySummary:     row.AnomalySummary,
		AnomalyOccurredAt:  timeOrNil(row.AnomalyOccurredAt),
	}, nil
}

func scheduledTaskChannels(channels []scheduledtask.Channel) []string {
	if channels == nil {
		return []string{}
	}
	out := make([]string, len(channels))
	for index, channel := range channels {
		out[index] = string(channel)
	}
	return out
}

func scheduledTaskChannelsFrom(channels []string) []scheduledtask.Channel {
	if channels == nil {
		return nil
	}
	out := make([]scheduledtask.Channel, len(channels))
	for index, channel := range channels {
		out[index] = scheduledtask.Channel(channel)
	}
	return out
}

func scheduledTaskStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

func scheduledTaskScanInterval(seconds int) *int32 {
	if seconds <= 0 {
		return nil
	}
	value := int32(seconds)
	return &value
}

func int32Value(value *int32) int {
	if value == nil {
		return 0
	}
	return int(*value)
}

func uuidValue(value *uuid.UUID) uuid.UUID {
	if value == nil {
		return uuid.Nil
	}
	return *value
}

func scheduledTaskStamp(at *time.Time) pgtype.Timestamptz {
	if at == nil {
		return pgtype.Timestamptz{}
	}
	return stamp(*at)
}

func scheduledTaskUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func scheduledTaskQueueIDs(ids []uuid.UUID) []uuid.UUID {
	if ids == nil {
		return []uuid.UUID{}
	}
	return ids
}
