// SPDX-License-Identifier: Apache-2.0

package main

import (
	"log/slog"

	"github.com/rasonyang/ai-native-callcenter/internal/callchainmonitor"
	"github.com/rasonyang/ai-native-callcenter/internal/config"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

func newCallChainMonitors(cfg config.Config, db *store.Store, log *slog.Logger) *callchainmonitor.Service {
	channels := make(map[callchainmonitor.Channel]tasknotify.Sender)
	if cfg.ScheduledTaskSMSAPIKey != "" || cfg.ScheduledTaskSMSSecret != "" || cfg.ScheduledTaskSMSSign != "" {
		sender, err := tasknotify.NewSMS(cfg.ScheduledTaskSMSBaseURL, cfg.ScheduledTaskSMSAPIKey,
			cfg.ScheduledTaskSMSSecret, cfg.ScheduledTaskSMSSign)
		if err != nil {
			log.Warn("call-chain monitor SMS is not configured", "error", err)
		} else {
			channels[callchainmonitor.ChannelSMS] = sender
		}
	}
	if cfg.ScheduledTaskDSHMCPURL != "" || cfg.ScheduledTaskDSHMCPToken != "" {
		sender, err := tasknotify.NewDSH(cfg.ScheduledTaskDSHMCPURL, cfg.ScheduledTaskDSHMCPToken)
		if err != nil {
			log.Warn("call-chain monitor DSH workbench is not configured", "error", err)
		} else {
			channels[callchainmonitor.ChannelDSHWorkbench] = sender
		}
	}
	return callchainmonitor.New(db.CallChainMonitors(), channels)
}
