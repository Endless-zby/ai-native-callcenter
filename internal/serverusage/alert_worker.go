// SPDX-License-Identifier: Apache-2.0

package serverusage

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

var alertRetryDelay = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}

// Run drains the alert delivery queue until ctx ends.
func (s *AlertService) Run(ctx context.Context, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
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

func (s *AlertService) deliverOne(ctx context.Context, log *slog.Logger) bool {
	delivery, err := s.store.ClaimAlertDelivery(ctx, s.now().UTC())
	if err != nil {
		if !errors.Is(err, ErrNoAlertDelivery) && ctx.Err() == nil {
			log.WarnContext(ctx, "could not claim server usage alert delivery", "error", err)
		}
		return false
	}
	sendCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	delivery.ProviderMessageID, err = s.send(sendCtx, delivery)
	delivery.UpdatedAt = s.now().UTC()
	delivery.Status = AlertDeliveryStatusAccepted
	delivery.LastError = ""
	if err != nil {
		delivery.Status, delivery.LastError = AlertDeliveryStatusFailed, "NOTIFICATION_FAILED"
		var failure *tasknotify.Failure
		if errors.As(err, &failure) {
			delivery.LastError = failure.Code
			switch {
			case failure.IsUnknown:
				delivery.Status = AlertDeliveryStatusUnknown
			case failure.Retryable && delivery.Attempts > 0 && delivery.Attempts <= len(alertRetryDelay):
				delivery.Status = AlertDeliveryStatusPending
				delivery.NextAttemptAt = delivery.UpdatedAt.Add(alertRetryDelay[delivery.Attempts-1])
			}
		}
	}
	if err := s.store.FinishAlertDelivery(ctx, delivery); err != nil && ctx.Err() == nil {
		log.WarnContext(ctx, "could not save server usage alert delivery outcome", "deliveryId", delivery.ID, "error", err)
	}
	return true
}

func (s *AlertService) send(ctx context.Context, delivery AlertDelivery) (string, error) {
	sender := s.channels[delivery.Channel]
	if sender == nil {
		return "", &tasknotify.Failure{Code: "CHANNEL_NOT_CONFIGURED"}
	}
	return sender.Send(ctx, tasknotify.Notice{
		DeliveryID: delivery.ID, Recipient: delivery.Recipient,
		IsTest: delivery.IsTest, SMSContent: delivery.SMSContent,
		DSHNotification: delivery.DSHNotification,
	})
}
