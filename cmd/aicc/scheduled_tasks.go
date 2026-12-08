// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/agents"
	"github.com/rasonyang/ai-native-callcenter/internal/catalog"
	"github.com/rasonyang/ai-native-callcenter/internal/config"
	"github.com/rasonyang/ai-native-callcenter/internal/esl"
	"github.com/rasonyang/ai-native-callcenter/internal/events"
	"github.com/rasonyang/ai-native-callcenter/internal/scheduledtask"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

type taskAvailabilityPublisher struct {
	agents.Publisher
	history *scheduledtask.ReadyHistory
}

func (publisher taskAvailabilityPublisher) Publish(ctx context.Context, event events.Event, scope events.Scope) events.Event {
	availability, _ := event.Payload["availability"].(string)
	if event.AgentID != nil && availability == string(agents.AvailReady) {
		publisher.history.Record(*event.AgentID, time.Now())
	}
	return publisher.Publisher.Publish(ctx, event, scope)
}

type scheduledTaskSwitch struct {
	link      *esl.Link
	sequence  uint64
	isKnown   bool
	liveEpoch atomic.Uint64
}

func (state *scheduledTaskSwitch) registrationsReconciled(isKnown bool) {
	state.isKnown = isKnown
}

func (state *scheduledTaskSwitch) connect(link *esl.Link) {
	state.link = link
	link.OnConnect(func(context.Context) {
		state.sequence++
		if state.isKnown {
			state.liveEpoch.Store(state.sequence)
		}
	})
	link.OnLost(func() { state.liveEpoch.Store(0) })
}

func (state *scheduledTaskSwitch) epoch() uint64 {
	if !state.link.IsUp() {
		return 0
	}
	return state.liveEpoch.Load()
}

func newScheduledTasks(cfg config.Config, db *store.Store, catalogSvc *catalog.Service, agentSvc *agents.Service, history *scheduledtask.ReadyHistory, log *slog.Logger) *scheduledtask.Service {
	channels := make(map[scheduledtask.Channel]tasknotify.Sender)
	if cfg.ScheduledTaskSMSAPIKey != "" || cfg.ScheduledTaskSMSSecret != "" || cfg.ScheduledTaskSMSSign != "" {
		sender, err := tasknotify.NewSMS(cfg.ScheduledTaskSMSBaseURL, cfg.ScheduledTaskSMSAPIKey,
			cfg.ScheduledTaskSMSSecret, cfg.ScheduledTaskSMSSign)
		if err != nil {
			log.Warn("scheduled task SMS is not configured", "error", err)
		} else {
			channels[scheduledtask.ChannelSMS] = sender
		}
	}
	if cfg.ScheduledTaskWebhookURL != "" || cfg.ScheduledTaskWebhookToken != "" {
		sender, err := tasknotify.NewWebhook(cfg.ScheduledTaskWebhookURL, cfg.ScheduledTaskWebhookToken)
		if err != nil {
			log.Warn("scheduled task notification webhook is not configured", "error", err)
		} else {
			channels[scheduledtask.ChannelWebhook] = sender
		}
	}
	if cfg.ScheduledTaskDSHMCPURL != "" || cfg.ScheduledTaskDSHMCPToken != "" {
		sender, err := tasknotify.NewDSH(cfg.ScheduledTaskDSHMCPURL, cfg.ScheduledTaskDSHMCPToken)
		if err != nil {
			log.Warn("scheduled task DSH workbench is not configured", "error", err)
		} else {
			channels[scheduledtask.ChannelDSHWorkbench] = sender
		}
	}
	return scheduledtask.New(db.ScheduledTasks(), catalogSvc, agentSvc, channels, history)
}
