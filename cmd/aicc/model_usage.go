// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/events"
	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
)

// modelUsageAccounts is the read side of the account pool the sampler needs.
type modelUsageAccounts interface {
	UsageSnapshot(ctx context.Context) ([]modelconfig.Account, error)
}

// modelUsageSampler publishes the account pool's current TPM and live
// connection count. It is a supervision sample, not a call event: the zero
// scope reaches only identities that see every call.
func modelUsageSampler(ctx context.Context, accounts modelUsageAccounts, history *modelconfig.UsageHistory, pub interface {
	Publish(context.Context, events.Event, events.Scope) events.Event
}, every time.Duration, log *slog.Logger) {
	sample := func() {
		rows, err := accounts.UsageSnapshot(ctx)
		if err != nil {
			log.Warn("cannot sample model account usage", "error", err)
			return
		}
		sampledAt := time.Now().UTC()
		history.Record(rows, sampledAt)
		out := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			out = append(out, map[string]any{
				"accountId": row.ID.String(), "name": row.Name, "keyHint": row.KeyHint,
				"tpmUsed": row.TPMUsed, "tpmLimit": row.TPMLimit,
				"activeSessions": row.ActiveSessions, "sessionStarts": row.SessionStarts,
			})
		}
		pub.Publish(ctx, events.Event{
			Type: events.TypeModelAccountUsage,
			Payload: map[string]any{
				"sampledAt": sampledAt,
				"accounts":  out,
			},
		}, events.Scope{})
	}
	sample()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sample()
		}
	}
}
