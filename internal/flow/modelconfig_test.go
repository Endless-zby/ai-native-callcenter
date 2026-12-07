// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"strings"
	"testing"
)

func TestLoadKeepsModelAndValidatesTurnDetection(t *testing.T) {
	withGlobal := func(extra string) string {
		return strings.Replace(testFlow, `"maxTurns": 6,`, `"maxTurns": 6, `+extra+`,`, 1)
	}
	spec, err := Load([]byte(withGlobal(`"model":"qwen-audio-3.1-realtime-plus", "turnDetection":{"type":"smart_turn_v2","threshold":0.4}, "enableSearch":false`)))
	if err != nil {
		t.Fatalf("load valid settings: %v", err)
	}
	if spec.Global.Model != "qwen-audio-3.1-realtime-plus" ||
		spec.Global.TurnDetection == nil || spec.Global.TurnDetection.Type != TurnSmartV2 ||
		spec.Global.TurnDetection.Threshold == nil || *spec.Global.TurnDetection.Threshold != 0.4 ||
		spec.Global.EnableSearch == nil || *spec.Global.EnableSearch {
		t.Fatalf("settings lost: %+v", spec.Global)
	}

	for name, extra := range map[string]string{
		"unknown turn type": `"turnDetection":{"type":"client_vad"}`,
		"bad threshold":     `"turnDetection":{"type":"server_vad","threshold":2}`,
		"bad silence":       `"turnDetection":{"type":"server_vad","silenceMs":100}`,
		"smart silence":     `"turnDetection":{"type":"smart_turn_v2","silenceMs":500}`,
	} {
		if _, err := Load([]byte(withGlobal(extra))); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
