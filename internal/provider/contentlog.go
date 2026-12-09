// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/obs"
)

type realtimeTextKey struct {
	responseID, itemID, kind string
	contentIndex             int
}

type realtimeContentRound struct {
	started, stopped, firstAudio time.Time
	number                       int
	promptID                     string
}

// This state belongs only to readLoop and never participates in call decisions.
type realtimeContentTrace struct {
	texts   map[realtimeTextKey]*strings.Builder
	rounds  map[string]*realtimeContentRound
	current string
	number  int
	stopped time.Time
}

// Only control frames reach sendEvent; SendAudio bypasses it. Log the exact
// encoded request before dispatch, then record transport success separately.
// Neither record claims the provider accepted or acted on the message.
func (r *Realtime) logOutboundContent(data []byte) string {
	if !r.log.Enabled(context.Background(), slog.LevelInfo) {
		return ""
	}
	var header struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(data, &header) != nil {
		return ""
	}
	switch header.Type {
	case "session.update", "response.create", "response.cancel", "conversation.item.create",
		"conversation.item.delete", "conversation.item.truncate", "input_audio_buffer.commit", "input_audio_buffer.clear":
		id := obs.ModelContent(r.log, "MODEL_MESSAGE_SENDING", string(data),
			slog.String("direction", "OUTBOUND"), slog.String("wireType", header.Type), slog.String("contentFormat", "JSON"))
		if header.Type == "session.update" && id != "" {
			r.contentPrompt.Store(&id)
		}
		return id
	}
	return ""
}

func (r *Realtime) logInboundContent(event *wireEvent, data []byte) {
	if !r.log.Enabled(context.Background(), slog.LevelInfo) {
		return
	}
	trace := &r.contentTrace
	responseID := event.ResponseID
	if responseID == "" && event.Response != nil {
		responseID = event.Response.ID
	}
	if responseID == "" && strings.HasPrefix(event.Type, "response.") && event.Type != "response.created" {
		responseID = trace.current
	}
	// Do not parse, copy or log audio payloads. Only the first chunk dates a
	// round's first audio; subsequent chunks perform no allocations here.
	switch event.Type {
	case "response.audio.delta", "response.output_audio.delta":
		if round := trace.rounds[responseID]; round != nil && round.firstAudio.IsZero() {
			round.firstAudio = time.Now()
		}
		return
	case "input_audio_buffer.speech_stopped":
		trace.stopped = time.Now()
		return
	case "response.audio_transcript.delta", "response.output_audio_transcript.delta", "response.text.delta", "response.output_text.delta":
		key := realtimeTextKey{responseID, event.ItemID, strings.TrimSuffix(event.Type, ".delta"), event.ContentIndex}
		if trace.texts == nil {
			trace.texts = make(map[realtimeTextKey]*strings.Builder)
		}
		if trace.texts[key] == nil {
			trace.texts[key] = &strings.Builder{}
		}
		trace.texts[key].WriteString(event.Delta)
		if trace.texts[key].Len() >= 16*1024 {
			r.logPartialText(key, trace.texts[key].String(), "STREAM_CHUNK")
			trace.texts[key].Reset()
		}
		return
	case "response.audio_transcript.done", "response.output_audio_transcript.done", "response.text.done", "response.output_text.done":
		key := realtimeTextKey{responseID, event.ItemID, strings.TrimSuffix(event.Type, ".done"), event.ContentIndex}
		// A normal terminal frame repeats the complete text. Keep deltas only
		// when that terminal text is absent, or the connection/turn ends early.
		if event.Transcript != "" || event.Text != "" {
			delete(trace.texts, key)
		}
	case "response.created":
		trace.number++
		if trace.rounds == nil {
			trace.rounds = make(map[string]*realtimeContentRound)
		}
		trace.current = responseID
		round := &realtimeContentRound{started: time.Now(), stopped: trace.stopped, number: trace.number}
		if prompt := r.contentPrompt.Load(); prompt != nil {
			round.promptID = *prompt
		}
		trace.rounds[responseID] = round
		trace.stopped = time.Time{}
	case "response.done":
		r.flushResponseText(responseID, "RESPONSE_ENDED")
	}
	name := "MODEL_MESSAGE_RECEIVED"
	switch event.Type {
	case "response.created":
		name = "MODEL_ROUND_STARTED"
	case "response.done":
		name = "MODEL_ROUND_FINISHED"
	case "session.created", "session.updated",
		"response.audio_transcript.done", "response.output_audio_transcript.done",
		"response.text.done", "response.output_text.done", "response.function_call_arguments.done",
		"conversation.item.input_audio_transcription.completed", "conversation.item.input_audio_transcription.failed",
		"conversation.item.created", "conversation.item.added", "conversation.item.retrieved",
		"conversation.item.deleted", "conversation.item.truncated", "response.output_item.done", "response.content_part.done", "error":
	default:
		return
	}
	attrs := []slog.Attr{slog.String("direction", "INBOUND"), slog.String("wireType", event.Type),
		slog.String("responseId", responseID), slog.String("itemId", event.ItemID), slog.String("contentFormat", "JSON")}
	if round := trace.rounds[responseID]; round != nil {
		attrs = append(attrs, slog.Int("providerTurn", round.number), slog.String("promptId", round.promptID))
		if event.Type == "response.done" {
			attrs = append(attrs, slog.Int64("generationMs", time.Since(round.started).Milliseconds()))
			if !round.firstAudio.IsZero() {
				attrs = append(attrs, slog.Int64("firstAudioMs", round.firstAudio.Sub(round.started).Milliseconds()))
				if !round.stopped.IsZero() && !round.firstAudio.Before(round.stopped) {
					attrs = append(attrs, slog.Int64("callerToFirstAudioMs", round.firstAudio.Sub(round.stopped).Milliseconds()))
				}
			}
			delete(trace.rounds, responseID)
		}
	}
	// Terminal items can echo binary audio. Remove it only from the diagnostic
	// copy, leaving configuration, tool payloads and all text unchanged.
	var payload any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if decoder.Decode(&payload) != nil {
		return
	}
	removeRealtimeAudio(payload)
	if strings.HasPrefix(event.Type, "session.") {
		if root, ok := payload.(map[string]any); ok {
			if session, ok := root["session"].(map[string]any); ok {
				delete(session, "client_secret")
				delete(session, "api_key")
			}
		}
	}
	encoded, err := json.Marshal(payload)
	if err == nil {
		obs.ModelContent(r.log, name, string(encoded), attrs...)
	}
}

func (r *Realtime) flushResponseText(responseID, reason string) {
	for key, text := range r.contentTrace.texts {
		if key.responseID != responseID {
			continue
		}
		if text.Len() > 0 {
			r.logPartialText(key, text.String(), reason)
		}
		delete(r.contentTrace.texts, key)
	}
}

func (r *Realtime) logPartialText(key realtimeTextKey, text, reason string) {
	obs.ModelContent(r.log, "MODEL_RESPONSE_TEXT", text,
		slog.String("responseId", key.responseID), slog.String("itemId", key.itemID), slog.String("wireType", key.kind),
		slog.Int("contentIndex", key.contentIndex), slog.Bool("isFinal", false),
		slog.String("reason", reason), slog.String("contentFormat", "TEXT"))
}

func (r *Realtime) flushContentText(reason string) {
	for key := range r.contentTrace.texts {
		r.flushResponseText(key.responseID, reason)
	}
	clear(r.contentTrace.rounds)
}

func removeRealtimeAudio(value any) {
	switch value := value.(type) {
	case map[string]any:
		for key, field := range value {
			if key == "audio" {
				if _, ok := field.(string); ok {
					delete(value, key)
					continue
				}
			}
			removeRealtimeAudio(field)
		}
	case []any:
		for _, field := range value {
			removeRealtimeAudio(field)
		}
	}
}
