// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/media"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

func TestResponseDiagnosticsPreserveTurnsAndOmitContent(t *testing.T) {
	for _, law := range []media.Law{media.LawMu, media.LawAlaw} {
		t.Run(law.String(), func(t *testing.T) {
			var output bytes.Buffer
			model := newFakeModel()
			session, err := New(newFakeLeg(law), model, provider.OpenAIProfile(), Config{
				Logger: slog.New(slog.NewJSONHandler(&output, nil)),
			})
			if err != nil {
				t.Fatal(err)
			}
			session.handleModelEvent(provider.Event{Type: provider.EventTypeResponseStarted})
			session.handleModelEvent(provider.Event{
				Type: provider.EventTypeOutputTranscript, Text: "private transcript sentinel", IsFinal: true,
			})
			session.handleModelEvent(provider.Event{Type: provider.EventTypeResponseDone})
			if session.currentTurn() != 1 || len(model.recordedCalls()) != 0 {
				t.Fatal("diagnostics changed turn bookkeeping or sent a provider command")
			}
			if strings.Contains(output.String(), "private transcript sentinel") {
				t.Fatal("transcript leaked to logs")
			}
			decoder := json.NewDecoder(&output)
			var started, finished map[string]any
			if err := decoder.Decode(&started); err != nil {
				t.Fatal(err)
			}
			if err := decoder.Decode(&finished); err != nil {
				t.Fatal(err)
			}
			if started["turn"] != float64(1) || finished["turn"] != float64(1) || finished["hasAudio"] != false {
				t.Fatalf("response diagnostics = %v / %v", started, finished)
			}
		})
	}
}
