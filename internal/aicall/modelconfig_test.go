// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"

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
	base := o.profileFor(context.Background(), &flow.Spec{}, settings, uuid.Nil, "", "", slog.New(slog.NewTextHandler(io.Discard, nil)))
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
	if got := o.profileFor(context.Background(), spec, settings, uuid.Nil, "", "", slog.New(slog.NewTextHandler(io.Discard, nil))).Model; got != "qwen-audio-3.1-realtime-plus" {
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

type fakeModelSource struct {
	account  modelconfig.Account
	settings modelconfig.Settings
}

func (f fakeModelSource) SelectAccount(context.Context) (modelconfig.Account, error) {
	return f.account, nil
}

func (f fakeModelSource) Settings(context.Context) (modelconfig.Settings, error) {
	return f.settings, nil
}

func TestTheSelectedAccountKeyReachesTheProviderProfile(t *testing.T) {
	source := fakeModelSource{
		account:  modelconfig.Account{APIKey: "selected-key", Endpoint: "wss://selected"},
		settings: modelconfig.Settings{Model: "qwen-audio-3.1-realtime-plus", Voice: "longanqian_v3.1", TurnType: "server_vad", SilenceMs: 500, Strategy: modelconfig.StrategyRoundRobin},
	}
	o := &Orchestrator{cfg: OrchestratorConfig{
		Profile: provider.QwenProfile(), ModelConfig: source,
	}}
	profile := o.profileFor(context.Background(), &flow.Spec{}, source.settings, uuid.Nil, "", "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if profile.APIKey != "selected-key" || profile.Endpoint != "wss://selected" || profile.Model != "qwen-audio-3.1-realtime-plus" {
		t.Fatalf("profile = %+v", profile)
	}
}
