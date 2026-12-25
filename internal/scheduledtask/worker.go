// SPDX-License-Identifier: Apache-2.0

package scheduledtask

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/catalog"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

const checkInterval = time.Minute
const maxObservationGap = 90 * time.Second
const observationWriteTimeout = 3 * time.Second

type checkedTasks struct {
	epoch        uint64
	alertTaskIDs []uuid.UUID
}

// Run samples the floor once a minute. A zero switch epoch means the live
// view is unknown; every reconnect gets its own epoch.
func (s *Service) Run(ctx context.Context, switchEpoch func() uint64, log *slog.Logger) {
	var previousEpoch uint64
	var observed atomic.Pointer[checkedTasks]
	check := func() {
		observed.Store(nil)
		pass, cancel := context.WithTimeout(ctx, 40*time.Second)
		checked := s.check(pass, time.Now().UTC(), switchEpoch, previousEpoch, log)
		cancel()
		previousEpoch = checked.epoch
		observed.Store(&checked)
		scanCtx, scanCancel := context.WithTimeout(ctx, 40*time.Second)
		s.scanCallChain(scanCtx, time.Now().UTC(), log)
		scanCancel()
	}
	check()
	go s.runDeliveries(ctx, func() []uuid.UUID {
		checked := observed.Load()
		if checked == nil || checked.epoch == 0 || checked.epoch != switchEpoch() {
			return nil
		}
		return checked.alertTaskIDs
	}, log)
	ticker := time.NewTicker(checkInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			check()
		}
	}
}

func (s *Service) check(ctx context.Context, now time.Time, switchEpoch func() uint64, previousEpoch uint64, log *slog.Logger) checkedTasks {
	tasks, err := s.store.List(ctx)
	if err != nil {
		log.WarnContext(ctx, "could not read scheduled tasks", "error", err)
		return checkedTasks{}
	}
	epoch := switchEpoch()
	observations := s.readFloor(ctx, now, epoch, tasks, log)
	sameEpoch := epoch != 0 && previousEpoch == epoch
	result := checkedTasks{epoch: epoch}
	for _, task := range tasks {
		if task.Type == TypeCallChainMonitor {
			continue
		}
		period, isOpen := task.Window.period(now)
		var observation *botObservation
		if task.IsEnabled && isOpen && switchEpoch() == epoch {
			observation = observations[task.FlowID]
		}
		var readyCount *int
		var recoveredAt time.Time
		if observation != nil {
			readyCount = &observation.readyCount
			recoveredAt = s.history.latest(observation.agentIDs)
		}
		hasRecovered := task.UnavailableSinceAt != nil && recoveredAt.After(*task.UnavailableSinceAt)
		hasChangedQueues := observation != nil && !slices.Equal(task.QueueIDs, observation.queueIDs)
		next := observe(task, now, period, isOpen, sameEpoch && !hasChangedQueues, readyCount, recoveredAt)
		if observation != nil {
			next.QueueIDs, next.QueueID = observation.queueIDs, observation.queueIDs[0]
		}
		var deliveries []Delivery
		if shouldAlert(next, now) {
			next.HasAlerted = true
			deliveries = newDeliveries(next, observation.queues, now, false)
		}
		isNewWindow := task.Window != nil && isOpen && !sameWindow(task, period)
		endedEpisode := task.UnavailableSinceAt != nil && !sameEpisode(task, next)
		writeCtx, cancel := context.WithTimeout(ctx, observationWriteTimeout)
		err := s.store.Observe(writeCtx, next, task.LastCheckedAt, hasChangedQueues || isNewWindow || hasRecovered || endedEpisode, deliveries)
		cancel()
		if err != nil {
			if !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound) {
				log.WarnContext(ctx, "could not save scheduled task observation", "taskId", task.ID, "error", err)
			}
			continue
		}
		if next.HasAlerted && next.Status == StatusUnavailable {
			result.alertTaskIDs = append(result.alertTaskIDs, task.ID)
		}
	}
	return result
}

// scanCallChain looks for call-chain anomalies that appeared since each task's
// previous successful scan. The summary's updated_at is the cursor: a call is
// rebuilt whenever its events or CDR change, so new anomalies are picked up
// even when their occurred_at is earlier than the previous scan. Deliveries
// are the durable deduplication record for a task, call, anomaly and channel.
func (s *Service) scanCallChain(ctx context.Context, now time.Time, log *slog.Logger) {
	tasks, err := s.store.List(ctx)
	if err != nil {
		log.WarnContext(ctx, "could not read scheduled tasks for call-chain scanning", "error", err)
		return
	}
	for _, task := range tasks {
		if task.Type != TypeCallChainMonitor || !task.IsEnabled {
			continue
		}
		interval := time.Duration(task.ScanIntervalSec) * time.Second
		if interval <= 0 {
			continue
		}
		if task.LastCheckedAt != nil && now.Sub(*task.LastCheckedAt) < interval {
			continue
		}
		cursorTo := now.Add(-callChainCursorOverlap)
		_, err := s.store.ScanCallChain(ctx, task, now, cursorTo, func(findings []CallChainFinding) []Delivery {
			return s.newCallChainDeliveries(task, findings, now, false)
		})
		if err != nil {
			if !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound) && ctx.Err() == nil {
				log.WarnContext(ctx, "could not scan call chain for scheduled task", "taskId", task.ID, "error", err)
			}
			continue
		}
	}
}

type botObservation struct {
	queues     []catalog.Queue
	queueIDs   []uuid.UUID
	agentIDs   []uuid.UUID
	readyCount int
}

func (s *Service) readFloor(ctx context.Context, now time.Time, epoch uint64, tasks []Task, log *slog.Logger) map[uuid.UUID]*botObservation {
	if epoch == 0 {
		return nil
	}
	monitoredBots := make(map[uuid.UUID]struct{})
	for _, task := range tasks {
		if _, isOpen := task.Window.period(now); task.IsEnabled && isOpen && task.FlowID != uuid.Nil {
			monitoredBots[task.FlowID] = struct{}{}
		}
	}
	if len(monitoredBots) == 0 {
		return nil
	}
	dids, err := s.catalog.DIDs(ctx)
	if err != nil {
		log.WarnContext(ctx, "could not read scheduled task DIDs", "error", err)
		return nil
	}
	queues, err := s.catalog.Queues(ctx)
	if err != nil {
		log.WarnContext(ctx, "could not read scheduled task queues", "error", err)
		return nil
	}
	targets := botQueues(dids, queues)
	monitoredQueues := make(map[uuid.UUID]struct{})
	for flowID := range monitoredBots {
		for _, queue := range targets[flowID] {
			monitoredQueues[queue.ID] = struct{}{}
		}
	}
	staffingByQueue := make(map[uuid.UUID][]catalog.QueueAgent, len(monitoredQueues))
	for queueID := range monitoredQueues {
		staffing, err := s.catalog.QueueAgents(ctx, queueID)
		if err != nil {
			log.WarnContext(ctx, "could not read scheduled task staffing", "queueId", queueID, "error", err)
			continue
		}
		staffingByQueue[queueID] = staffing
	}
	observations := make(map[uuid.UUID]*botObservation, len(monitoredBots))
	memberIDs := make(map[uuid.UUID]struct{})
	for flowID := range monitoredBots {
		fallbackQueues := targets[flowID]
		if len(fallbackQueues) == 0 {
			continue
		}
		members := make(map[uuid.UUID]struct{})
		isKnown := true
		for _, queue := range fallbackQueues {
			staffing, ok := staffingByQueue[queue.ID]
			if !ok {
				isKnown = false
				break
			}
			for _, member := range staffing {
				members[member.AgentID] = struct{}{}
			}
		}
		if !isKnown {
			continue
		}
		maps.Copy(memberIDs, members)
		observations[flowID] = &botObservation{
			queues: fallbackQueues, queueIDs: observedQueueIDs(fallbackQueues), agentIDs: slices.Collect(maps.Keys(members)),
		}
	}
	if len(memberIDs) != 0 {
		available, err := s.availability.AvailableAgentIDs(ctx, slices.Collect(maps.Keys(memberIDs)))
		if err != nil {
			log.WarnContext(ctx, "could not read scheduled task agent availability", "error", err)
			return nil
		}
		isAvailable := make(map[uuid.UUID]bool, len(available))
		for _, id := range available {
			isAvailable[id] = true
		}
		for _, observation := range observations {
			for _, agentID := range observation.agentIDs {
				if isAvailable[agentID] {
					observation.readyCount++
				}
			}
		}
	}
	return observations
}

func observe(task Task, now time.Time, period string, isOpen, sameEpoch bool, readyCount *int, recoveredAt time.Time) Task {
	next := task
	next.LastCheckedAt = &now
	next.AvailableAgentCount = nil
	next.UnavailableSinceAt = nil

	samePeriod := sameWindow(task, period)
	switch {
	case !task.IsEnabled:
		next.Status, next.HasAlerted = StatusDisabled, false
	case !isOpen:
		next.Status, next.HasAlerted = StatusOutsideHours, false
	case readyCount == nil:
		next.Status, next.HasAlerted = StatusUnknown, false
	case *readyCount > 0:
		next.Status, next.HasAlerted = StatusAvailable, false
		next.AvailableAgentCount = readyCount
	default:
		next.Status, next.AvailableAgentCount = StatusUnavailable, readyCount
		next.UnavailableSinceAt = &now
		next.HasAlerted = false
		if task.UnavailableSinceAt != nil && recoveredAt.After(*task.UnavailableSinceAt) {
			next.HasAlerted = false
			if recoveredAt.After(now) {
				next.UnavailableSinceAt = &recoveredAt
			}
		} else if sameEpoch && samePeriod && task.LastCheckedAt != nil && task.UnavailableSinceAt != nil &&
			now.Sub(*task.LastCheckedAt) >= 0 && now.Sub(*task.LastCheckedAt) <= maxObservationGap {
			next.UnavailableSinceAt = task.UnavailableSinceAt
			next.HasAlerted = task.HasAlerted
		}
	}
	return next
}

func sameEpisode(previous, next Task) bool {
	return previous.UnavailableSinceAt != nil && next.UnavailableSinceAt != nil &&
		previous.UnavailableSinceAt.Equal(*next.UnavailableSinceAt)
}

func sameWindow(task Task, period string) bool {
	if task.LastCheckedAt == nil {
		return false
	}
	previousPeriod, wasOpen := task.Window.period(*task.LastCheckedAt)
	return wasOpen && previousPeriod == period
}

func shouldAlert(task Task, now time.Time) bool {
	return task.Status == StatusUnavailable && !task.HasAlerted && task.UnavailableSinceAt != nil &&
		now.Sub(*task.UnavailableSinceAt) >= time.Duration(task.ThresholdSec)*time.Second
}

func (s *Service) runDeliveries(ctx context.Context, alertTaskIDs func() []uuid.UUID, log *slog.Logger) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		for ctx.Err() == nil && s.deliverOne(ctx, alertTaskIDs(), log) {
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

var retryDelay = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

func (s *Service) deliverOne(ctx context.Context, alertTaskIDs []uuid.UUID, log *slog.Logger) bool {
	delivery, err := s.store.Claim(ctx, time.Now().UTC(), alertTaskIDs)
	if err != nil {
		if !errors.Is(err, ErrNoDelivery) && ctx.Err() == nil {
			log.WarnContext(ctx, "could not claim scheduled notification", "error", err)
		}
		return false
	}

	sendCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	delivery.ProviderMessageID, err = s.send(sendCtx, delivery)
	delivery.UpdatedAt = time.Now().UTC()
	delivery.Status = DeliveryStatusAccepted
	delivery.LastError = ""
	if err != nil {
		delivery.Status, delivery.LastError = DeliveryStatusFailed, "NOTIFICATION_FAILED"
		var failure *tasknotify.Failure
		if errors.As(err, &failure) {
			delivery.LastError = failure.Code
			switch {
			case failure.IsUnknown:
				delivery.Status = DeliveryStatusUnknown
			case failure.Retryable && delivery.Attempts > 0 && delivery.Attempts <= len(retryDelay):
				delivery.Status = DeliveryStatusPending
				delivery.NextAttemptAt = delivery.UpdatedAt.Add(retryDelay[delivery.Attempts-1])
			}
		}
	}
	if err := s.store.Finish(ctx, delivery); err != nil && ctx.Err() == nil {
		log.WarnContext(ctx, "could not save scheduled notification outcome", "deliveryId", delivery.ID, "error", err)
	}
	return true
}

func (s *Service) send(ctx context.Context, delivery Delivery) (string, error) {
	sender := s.channels[delivery.Channel]
	if sender == nil {
		return "", &tasknotify.Failure{Code: "CHANNEL_NOT_CONFIGURED"}
	}
	return sender.Send(ctx, tasknotify.Notice{
		DeliveryID: delivery.ID, TaskID: delivery.TaskID, Recipient: delivery.Recipient,
		TaskName: delivery.TaskName, DIDNumber: delivery.DIDNumber, QueueName: delivery.QueueName,
		SMSContent:      delivery.SMSContent,
		DSHNotification: delivery.DSHNotification,
		ThresholdSec:    delivery.ThresholdSec, UnavailableSinceAt: delivery.UnavailableSinceAt, IsTest: delivery.IsTest,
	})
}
