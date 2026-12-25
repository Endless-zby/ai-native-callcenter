// SPDX-License-Identifier: Apache-2.0

package main

import (
	"log/slog"

	"github.com/rasonyang/ai-native-callcenter/internal/config"
	"github.com/rasonyang/ai-native-callcenter/internal/serverusage"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

func newServerUsageAlerts(cfg config.Config, db *store.Store, log *slog.Logger) *serverusage.AlertService {
	channels := make(map[serverusage.AlertChannel]tasknotify.Sender)
	if cfg.ScheduledTaskSMSAPIKey != "" || cfg.ScheduledTaskSMSSecret != "" || cfg.ScheduledTaskSMSSign != "" {
		sender, err := tasknotify.NewSMS(cfg.ScheduledTaskSMSBaseURL, cfg.ScheduledTaskSMSAPIKey,
			cfg.ScheduledTaskSMSSecret, cfg.ScheduledTaskSMSSign)
		if err != nil {
			log.Warn("server usage alert SMS is not configured", "error", err)
		} else {
			channels[serverusage.AlertChannelSMS] = sender
		}
	}
	if cfg.ScheduledTaskDSHMCPURL != "" || cfg.ScheduledTaskDSHMCPToken != "" {
		sender, err := tasknotify.NewDSH(cfg.ScheduledTaskDSHMCPURL, cfg.ScheduledTaskDSHMCPToken)
		if err != nil {
			log.Warn("server usage alert DSH workbench is not configured", "error", err)
		} else {
			channels[serverusage.AlertChannelDSHWorkbench] = sender
		}
	}
	return serverusage.NewAlerts(db.ServerUsageAlerts(), channels)
}
