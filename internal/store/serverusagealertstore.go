// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rasonyang/ai-native-callcenter/internal/serverusage"
	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

type ServerUsageAlertStore struct {
	queries *queries.Queries
	pool    *pgxpool.Pool
}

func (s *Store) ServerUsageAlerts() *ServerUsageAlertStore {
	return &ServerUsageAlertStore{queries: s.Queries, pool: s.Pool}
}

func (s *ServerUsageAlertStore) AlertConfig(ctx context.Context) (serverusage.AlertConfig, error) {
	row, err := s.queries.GetServerUsageAlertConfig(ctx)
	if err != nil {
		return serverusage.AlertConfig{}, err
	}
	return serverUsageAlertConfigFrom(row)
}

func (s *ServerUsageAlertStore) SaveAlertConfig(ctx context.Context, cfg serverusage.AlertConfig) (serverusage.AlertConfig, error) {
	options, err := json.Marshal(cfg.DSHNotification)
	if err != nil {
		return serverusage.AlertConfig{}, fmt.Errorf("encode server usage alert DSH notification: %w", err)
	}
	channels := make([]string, len(cfg.Channels))
	for index, channel := range cfg.Channels {
		channels[index] = string(channel)
	}
	var saved serverusage.AlertConfig
	err = txFor(ctx, s.pool, func(transaction *queries.Queries) error {
		current, err := transaction.LockServerUsageAlertConfig(ctx)
		if err != nil {
			return err
		}
		if cfg.Revision != 0 && current.Revision != cfg.Revision {
			return serverusage.ErrAlertConflict
		}
		row, err := transaction.UpdateServerUsageAlertConfig(ctx, queries.UpdateServerUsageAlertConfigParams{
			IsEnabled:          cfg.IsEnabled,
			CpuThresholdPct:    int32(cfg.CPUThresholdPct),
			MemoryThresholdPct: int32(cfg.MemThresholdPct),
			DiskThresholdPct:   int32(cfg.DiskThresholdPct),
			Channels:           nonNilStrings(channels),
			SmsRecipients:      nonNilStrings(cfg.SMSRecipients),
			DshRecipients:      nonNilStrings(cfg.DSHRecipients),
			DshNotification:    options,
		})
		if err != nil {
			return err
		}
		saved, err = serverUsageAlertConfigFrom(row)
		if err != nil {
			return err
		}
		return transaction.CancelPendingServerUsageAlertDeliveries(ctx)
	})
	return saved, err
}

func (s *ServerUsageAlertStore) RecordAlertState(ctx context.Context, revision int64, breached []serverusage.AlertMetric, deliveries []serverusage.AlertDelivery) error {
	return txFor(ctx, s.pool, func(transaction *queries.Queries) error {
		current, err := transaction.LockServerUsageAlertConfig(ctx)
		if err != nil {
			return err
		}
		if current.Revision != revision || !current.IsEnabled {
			return serverusage.ErrAlertConflict
		}
		metrics := make([]string, len(breached))
		for index, metric := range breached {
			metrics[index] = string(metric)
		}
		affected, err := transaction.SetServerUsageAlertBreached(ctx, queries.SetServerUsageAlertBreachedParams{
			BreachedMetrics: nonNilStrings(metrics), Revision: revision,
		})
		if err != nil {
			return err
		}
		if affected == 0 {
			return serverusage.ErrAlertConflict
		}
		return insertServerUsageAlertDeliveries(ctx, transaction, deliveries)
	})
}

func (s *ServerUsageAlertStore) AlertDeliveries(ctx context.Context) ([]serverusage.AlertDelivery, error) {
	rows, err := s.queries.ListServerUsageAlertDeliveries(ctx)
	if err != nil {
		return nil, err
	}
	deliveries := make([]serverusage.AlertDelivery, 0, len(rows))
	for _, row := range rows {
		delivery, err := serverUsageAlertDeliveryFrom(row)
		if err != nil {
			return nil, err
		}
		deliveries = append(deliveries, delivery)
	}
	return deliveries, nil
}

func (s *ServerUsageAlertStore) EnqueueAlertTest(ctx context.Context, revision int64, deliveries []serverusage.AlertDelivery, now time.Time) error {
	return txFor(ctx, s.pool, func(transaction *queries.Queries) error {
		current, err := transaction.LockServerUsageAlertConfig(ctx)
		if err != nil {
			return err
		}
		if current.Revision != revision {
			return serverusage.ErrAlertConflict
		}
		if current.LastTestAt.Valid && now.Before(current.LastTestAt.Time.Add(time.Minute)) {
			return serverusage.ErrAlertRateLimited
		}
		if err := transaction.SetServerUsageAlertTestAt(ctx, stamp(now)); err != nil {
			return err
		}
		return insertServerUsageAlertDeliveries(ctx, transaction, deliveries)
	})
}

func (s *ServerUsageAlertStore) ClaimAlertDelivery(ctx context.Context, now time.Time) (serverusage.AlertDelivery, error) {
	if err := s.queries.ExpireServerUsageAlertDeliveries(ctx, stamp(now)); err != nil {
		return serverusage.AlertDelivery{}, err
	}
	row, err := s.queries.ClaimServerUsageAlertDelivery(ctx, queries.ClaimServerUsageAlertDeliveryParams{
		ClaimedAt: stamp(now), LeaseUntil: stamp(now.Add(time.Minute)),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = serverusage.ErrNoAlertDelivery
	}
	if err != nil {
		return serverusage.AlertDelivery{}, err
	}
	return serverUsageAlertDeliveryFrom(row)
}

func (s *ServerUsageAlertStore) FinishAlertDelivery(ctx context.Context, delivery serverusage.AlertDelivery) error {
	next := delivery.NextAttemptAt
	if next.IsZero() {
		next = delivery.UpdatedAt
	}
	affected, err := s.queries.FinishServerUsageAlertDelivery(ctx, queries.FinishServerUsageAlertDeliveryParams{
		ID: delivery.ID, Attempts: int32(delivery.Attempts), Status: string(delivery.Status),
		UpdatedAt: stamp(delivery.UpdatedAt), NextAttemptAt: stamp(next),
		ProviderMessageID: delivery.ProviderMessageID, LastError: delivery.LastError,
	})
	if err == nil && affected == 0 {
		return serverusage.ErrAlertConflict
	}
	return err
}

func insertServerUsageAlertDeliveries(ctx context.Context, transaction *queries.Queries, deliveries []serverusage.AlertDelivery) error {
	for _, delivery := range deliveries {
		options, err := json.Marshal(delivery.DSHNotification)
		if err != nil {
			return fmt.Errorf("encode server usage alert delivery DSH notification: %w", err)
		}
		err = transaction.InsertServerUsageAlertDelivery(ctx, queries.InsertServerUsageAlertDeliveryParams{
			ID: delivery.ID, Channel: string(delivery.Channel), Recipient: delivery.Recipient,
			IsTest: delivery.IsTest, Status: string(delivery.Status),
			CreatedAt: stamp(delivery.CreatedAt), SmsContent: delivery.SMSContent,
			DshNotification: options, Metric: string(delivery.Metric),
			UsagePct: delivery.UsagePct, ThresholdPct: int32(delivery.ThresholdPct),
			SampledAt: scheduledTaskStamp(delivery.SampledAt),
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func serverUsageAlertConfigFrom(row queries.ServerUsageAlertConfig) (serverusage.AlertConfig, error) {
	var options tasknotify.DSHNotification
	if err := json.Unmarshal(row.DshNotification, &options); err != nil {
		return serverusage.AlertConfig{}, fmt.Errorf("decode server usage alert DSH notification: %w", err)
	}
	channels := make([]serverusage.AlertChannel, len(row.Channels))
	for index, channel := range row.Channels {
		channels[index] = serverusage.AlertChannel(channel)
	}
	breached := make([]serverusage.AlertMetric, len(row.BreachedMetrics))
	for index, metric := range row.BreachedMetrics {
		breached[index] = serverusage.AlertMetric(metric)
	}
	return serverusage.AlertConfig{
		Revision: row.Revision, IsEnabled: row.IsEnabled,
		CPUThresholdPct: int(row.CpuThresholdPct), MemThresholdPct: int(row.MemoryThresholdPct),
		DiskThresholdPct: int(row.DiskThresholdPct), Channels: channels,
		SMSRecipients: row.SmsRecipients, DSHRecipients: row.DshRecipients,
		DSHNotification: options, BreachedMetrics: breached,
		LastTestAt: timeOrNil(row.LastTestAt), UpdatedAt: row.UpdatedAt.Time,
	}, nil
}

func serverUsageAlertDeliveryFrom(row queries.ServerUsageAlertDelivery) (serverusage.AlertDelivery, error) {
	var options tasknotify.DSHNotification
	if err := json.Unmarshal(row.DshNotification, &options); err != nil {
		return serverusage.AlertDelivery{}, fmt.Errorf("decode server usage alert delivery DSH notification: %w", err)
	}
	return serverusage.AlertDelivery{
		ID: row.ID, Channel: serverusage.AlertChannel(row.Channel), Recipient: row.Recipient,
		IsTest: row.IsTest, Status: serverusage.AlertDeliveryStatus(row.Status),
		Attempts: int(row.Attempts), CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time,
		NextAttemptAt: row.NextAttemptAt.Time, ProviderMessageID: row.ProviderMessageID,
		LastError: row.LastError, SMSContent: row.SmsContent, DSHNotification: options,
		Metric: serverusage.AlertMetric(row.Metric), UsagePct: row.UsagePct,
		ThresholdPct: int(row.ThresholdPct), SampledAt: timeOrNil(row.SampledAt),
	}, nil
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
