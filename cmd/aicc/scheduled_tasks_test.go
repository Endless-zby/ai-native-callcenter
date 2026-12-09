// SPDX-License-Identifier: Apache-2.0

package main

import (
	"log/slog"
	"slices"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/config"
	"github.com/rasonyang/ai-native-callcenter/internal/scheduledtask"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

func TestScheduledTaskDSHChannelRequiresBothDeploymentSettings(t *testing.T) {
	for _, test := range []struct {
		endpoint     string
		token        string
		isConfigured bool
	}{
		{},
		{endpoint: "https://workbench.example.com/mcp"},
		{token: "private-token"},
		{endpoint: "https://workbench.example.com/mcp", token: "private-token", isConfigured: true},
	} {
		cfg := config.Config{ScheduledTaskDSHMCPURL: test.endpoint, ScheduledTaskDSHMCPToken: test.token}
		service := newScheduledTasks(cfg, &store.Store{}, nil, nil, nil, slog.Default())
		if slices.Contains(service.Channels(), scheduledtask.ChannelDSHWorkbench) != test.isConfigured {
			t.Fatalf("DSH channel configuration=%t, want %t", !test.isConfigured, test.isConfigured)
		}
	}
}
