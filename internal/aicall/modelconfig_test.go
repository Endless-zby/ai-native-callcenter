// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/flow"
	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

func TestFlowModelAndConversationSettingsWinOverDeployment(t *testing.T) {
	o := &Orchestrator{cfg: OrchestratorConfig{
		Profile:      provider.QwenProfile(),
		Turn:         provider.DefaultTurnDetection(),
		EnableSearch: true,
	}}
	// The default deployment model, no overrides.
	settings := modelconfig.Settings{Provider: "qwen", Model: provider.QwenProfile().Model, Voice: "longanqian_v3.1", TurnType: "server_vad", SilenceMs: 500, EnableSearch: true, Strategy: modelconfig.StrategyRoundRobin}
	base := o.profileFor(context.Background(), &flow.Spec{}, settings, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if base.Model != provider.QwenProfile().Model {
		t.Fatalf("base model = %s", base.Model)
	}
	if !o.searchFor(&flow.Spec{}, settings) || o.turnFor(&flow.Spec{}, settings).Type != provider.TurnServerVAD {
		t.Fatal("deployment defaults were not inherited")
	}

	threshold := 0.4
	silence := 700
	spec := &flow.Spec{Global: flow.Global{
		Model: "qwen-audio-3.1-realtime-plus",
		TurnDetection: &flow.TurnDetection{
			Type:      flow.TurnSmartV2,
			Threshold: &threshold,
			SilenceMs: &silence,
		},
		EnableSearch: boolPtr(false),
	}}
	if got := o.profileFor(context.Background(), spec, settings, slog.New(slog.NewTextHandler(io.Discard, nil))).Model; got != "qwen-audio-3.1-realtime-plus" {
		t.Errorf("model = %s", got)
	}
	turn := o.turnFor(spec, settings)
	if turn.Type != provider.TurnSmartV2 || !turn.IsThresholdSet || turn.Threshold != threshold {
		t.Errorf("turn = %+v", turn)
	}
	if o.searchFor(spec, settings) {
		t.Error("flow did not disable search")
	}
}

func boolPtr(value bool) *bool { return &value }
