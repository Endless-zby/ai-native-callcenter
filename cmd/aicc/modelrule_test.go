// SPDX-License-Identifier: Apache-2.0

package main

import (
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/flow"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

func TestFlowModelRuleChecksTheQwenCatalog(t *testing.T) {
	rule := flowModelRule(provider.QwenProfile(), false)
	valid := &flow.Spec{Global: flow.Global{
		Model: "qwen-audio-3.1-realtime-plus",
		Voice: "longanqian_v3.1",
	}}
	if err := rule(valid); err != nil {
		t.Fatalf("valid model settings refused: %v", err)
	}
	if err := rule(&flow.Spec{}); err != nil {
		t.Fatalf("empty settings should inherit the deployment: %v", err)
	}
	for name, global := range map[string]flow.Global{
		"unknown model": {Model: "qwen-audio-3.1-realtime-turbo"},
		"unknown voice": {Model: "qwen-audio-3.1-realtime-flash", Voice: "not-a-voice"},
		"search off":    {EnableSearch: boolPtr(true)},
	} {
		if err := rule(&flow.Spec{Global: global}); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func boolPtr(value bool) *bool { return &value }
