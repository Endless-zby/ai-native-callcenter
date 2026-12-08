// SPDX-License-Identifier: Apache-2.0

package config

import "testing"

func TestScheduledTaskDSHConfiguration(t *testing.T) {
	t.Setenv("AICC_ENV", "dev")
	t.Setenv("AICC_DIALPLAN_DIR", t.TempDir())
	t.Setenv("AICC_DIALPLAN_SITE_DIR", t.TempDir())
	t.Setenv("AICC_SCHEDULED_TASK_DSH_MCP_URL", "https://workbench.example.com/mcp")
	t.Setenv("AICC_SCHEDULED_TASK_DSH_MCP_TOKEN", "private-token")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ScheduledTaskDSHMCPURL != "https://workbench.example.com/mcp" || cfg.ScheduledTaskDSHMCPToken != "private-token" {
		t.Fatal("DSH notification settings were not loaded")
	}
}
