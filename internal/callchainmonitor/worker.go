// SPDX-License-Identifier: Apache-2.0

package callchainmonitor

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

var retryDelay = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

// Run scans due monitors and sends the delivery queue until ctx ends.
func (s *Service) Run(ctx context.Context, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	go s.runDeliveries(ctx, log)
	s.scanTick(ctx, time.Now().UTC(), log)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.scanTick(ctx, time.Now().UTC(), log)
		}
	}
}

func (s *Service) scanTick(ctx context.Context, now time.Time, log *slog.Logger) {
	scanCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	s.scan(scanCtx, now, log)
}

// scan advances each enabled task once its interval has elapsed. The cursor is
// the call-chain summary's updated_at, and delivery history is the dedupe
// record: rebuilding a call never repeats a finding already delivered to that
// task. A one-minute overlap covers a summary transaction that commits while
// the scan runs.
func (s *Service) scan(ctx context.Context, now time.Time, log *slog.Logger) {
	tasks, err := s.store.List(ctx)
	if err != nil {
		log.WarnContext(ctx, "could not read call-chain monitor tasks", "error", err)
		return
	}
	for _, task := range tasks {
		if !task.IsEnabled {
			continue
		}
		interval := time.Duration(task.ScanIntervalSec) * time.Second
		if interval <= 0 {
			continue
		}
		if task.LastScannedAt != nil && now.Sub(*task.LastScannedAt) < interval {
			continue
		}
		cursorTo := now.Add(-scanCursorOverlap)
		_, err := s.store.Scan(ctx, task, now, cursorTo, func(findings []Finding) []Delivery {
			return s.newDeliveries(task, findings, now, false)
		})
		if err != nil {
			if !errors.Is(err, ErrConflict) && !errors.Is(err, ErrNotFound) && ctx.Err() == nil {
				log.WarnContext(ctx, "could not scan call chain for monitor", "taskId", task.ID, "error", err)
			}
			continue
		}
	}
}

func (s *Service) runDeliveries(ctx context.Context, log *slog.Logger) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		for ctx.Err() == nil && s.deliverOne(ctx, log) {
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) deliverOne(ctx context.Context, log *slog.Logger) bool {
	delivery, err := s.store.Claim(ctx, time.Now().UTC())
	if err != nil {
		if !errors.Is(err, ErrNoDelivery) && ctx.Err() == nil {
			log.WarnContext(ctx, "could not claim call-chain monitor delivery", "error", err)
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
		log.WarnContext(ctx, "could not save call-chain monitor delivery outcome", "deliveryId", delivery.ID, "error", err)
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
		IsTest: delivery.IsTest, SMSContent: delivery.SMSContent,
		DSHNotification: delivery.DSHNotification,
	})
}
