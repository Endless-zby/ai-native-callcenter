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

func TestResponseDiagnosticsPreserveTurnsAndCompleteContent(t *testing.T) {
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
			words := strings.Repeat("complete transcript 你好\n", 2000)
			session.handleModelEvent(provider.Event{Type: provider.EventTypeResponseStarted})
			session.handleModelEvent(provider.Event{
				Type: provider.EventTypeOutputTranscript, Text: words, IsFinal: true,
			})
			session.handleModelEvent(provider.Event{Type: provider.EventTypeResponseDone})
			if session.currentTurn() != 1 || len(model.recordedCalls()) != 0 {
				t.Fatal("diagnostics changed turn bookkeeping or sent a provider command")
			}
			decoder := json.NewDecoder(&output)
			var started, finished map[string]any
			if err := decoder.Decode(&started); err != nil {
				t.Fatal(err)
			}
			var restored strings.Builder
			for decoder.More() {
				var record map[string]any
				if err := decoder.Decode(&record); err != nil {
					t.Fatal(err)
				}
				if record["event"] == "MODEL_BOT_TRANSCRIPT" {
					restored.WriteString(record["content"].(string))
					if record["turn"] != float64(1) || record["isMuted"] != false {
						t.Fatalf("transcript attribution = %v", record)
					}
				} else if record["event"] == "MODEL_RESPONSE_FINISHED" {
					finished = record
				}
			}
			if restored.String() != words {
				t.Fatal("model transcript was truncated to the flow's short decision buffer")
			}
			if started["turn"] != float64(1) || finished["turn"] != float64(1) || finished["hasAudio"] != false {
				t.Fatalf("response diagnostics = %v / %v", started, finished)
			}
		})
	}
}

func TestResponseDiagnosticsIncludeFinalCallerTextAndMutedModelText(t *testing.T) {
	var output bytes.Buffer
	model := newFakeModel()
	session, err := New(newFakeLeg(media.LawMu), model, provider.OpenAIProfile(), Config{
		Logger: slog.New(slog.NewJSONHandler(&output, nil)).With("callId", "call-1"),
	})
	if err != nil {
		t.Fatal(err)
	}
	caller := "customer final words\n你好"
	session.handleModelEvent(provider.Event{Type: provider.EventTypeInputTranscript, Text: "partial only"})
	session.handleModelEvent(provider.Event{Type: provider.EventTypeInputTranscript, ItemID: "caller-item", Text: caller, IsFinal: true})
	session.handleModelEvent(provider.Event{Type: provider.EventTypeResponseStarted})
	session.mutedTurn = session.currentTurn()
	session.handleModelEvent(provider.Event{Type: provider.EventTypeOutputTranscript, Text: "generated but muted", IsFinal: true})
	decoder := json.NewDecoder(&output)
	var callerFound, modelFound bool
	for decoder.More() {
		var record map[string]any
		if err := decoder.Decode(&record); err != nil {
			t.Fatal(err)
		}
		switch record["event"] {
		case "MODEL_CALLER_TRANSCRIPT":
			callerFound = record["content"] == caller && record["itemId"] == "caller-item" && record["callId"] == "call-1"
		case "MODEL_BOT_TRANSCRIPT":
			modelFound = record["content"] == "generated but muted" && record["isMuted"] == true
		}
	}
	if !callerFound || !modelFound || len(model.recordedCalls()) != 0 {
		t.Fatal("missing final transcript attribution or logging altered provider commands")
	}
}
