// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"io"
	"log/slog"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/flow"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

func TestFlowModelAndConversationSettingsWinOverDeployment(t *testing.T) {
	o := &Orchestrator{cfg: OrchestratorConfig{
		Profile:      provider.QwenProfile(),
		Turn:         provider.DefaultTurnDetection(),
		EnableSearch: true,
	}}
	// The default deployment model, no overrides.
	base := o.profileFor(&flow.Spec{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if base.Model != provider.QwenProfile().Model {
		t.Fatalf("base model = %s", base.Model)
	}
	if o.searchFor(&flow.Spec{}) != true || o.turnFor(&flow.Spec{}).Type != provider.TurnServerVAD {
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
	if got := o.profileFor(spec, slog.New(slog.NewTextHandler(io.Discard, nil))).Model; got != "qwen-audio-3.1-realtime-plus" {
		t.Errorf("model = %s", got)
	}
	turn := o.turnFor(spec)
	if turn.Type != provider.TurnSmartV2 || !turn.IsThresholdSet || turn.Threshold != threshold {
		t.Errorf("turn = %+v", turn)
	}
	if o.searchFor(spec) {
		t.Error("flow did not disable search")
	}
}

func boolPtr(value bool) *bool { return &value }
