// SPDX-License-Identifier: Apache-2.0

package doubao

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/obs"
)

// Only readLoop uses this diagnostic state. A normal turn ends at audio.done;
// this protocol's delayed response.done is usage, not another turn ending.
type contentTrace struct {
	text                         strings.Builder
	started, stopped, firstAudio time.Time
	responseID, promptID         string
	number                       int
}

func (s *Session) logOutboundContent(data []byte) string {
	if !s.log.Enabled(context.Background(), slog.LevelInfo) {
		return ""
	}
	var header struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(data, &header) != nil {
		return ""
	}
	switch header.Type {
	case "session.create", "session.update", "speech_text_buffer.commit", "conversation.item.create", "response.cancel", "session.close":
		id := obs.ModelContent(s.log, "MODEL_MESSAGE_SENDING", string(data),
			slog.String("direction", "OUTBOUND"), slog.String("wireType", header.Type), slog.String("contentFormat", "JSON"))
		if (header.Type == "session.create" || header.Type == "session.update") && id != "" {
			s.contentPrompt.Store(&id)
		}
		return id
	}
	return ""
}

func (s *Session) logInboundContent(event *wireEvent, data []byte) {
	if !s.log.Enabled(context.Background(), slog.LevelInfo) {
		return
	}
	trace := &s.contentTrace
	name := "MODEL_MESSAGE_RECEIVED"
	responseID := event.ResponseID
	if responseID == "" && strings.HasPrefix(event.Type, "response.") && event.Type != "response.output_audio.started" {
		responseID = trace.responseID
	}
	switch event.Type {
	case "response.output_audio.delta":
		if !trace.started.IsZero() && trace.firstAudio.IsZero() {
			trace.firstAudio = time.Now()
		}
		return
	case "response.output_text.delta":
		trace.text.WriteString(event.Delta)
		if trace.text.Len() >= 16*1024 {
			s.logPartialText("STREAM_CHUNK")
		}
		return
	case "conversation.item.input_audio_transcription.completed":
		trace.stopped = time.Now()
	case "response.output_audio.started":
		// A replacement turn has no terminal event. Preserve its unfinished
		// words without confusing them with the next response.
		if !trace.started.IsZero() {
			s.flushContentText("PREEMPTED")
		}
		trace.started, trace.firstAudio = time.Now(), time.Time{}
		trace.responseID = event.ResponseID
		trace.number++
		trace.promptID = ""
		if prompt := s.contentPrompt.Load(); prompt != nil {
			trace.promptID = *prompt
		}
		name = "MODEL_ROUND_STARTED"
	case "response.output_text.done":
		if event.Text != "" {
			trace.text.Reset()
		}
	case "response.output_audio.done", "response.done":
		if !trace.started.IsZero() && (event.ResponseID == "" || event.ResponseID == trace.responseID) {
			name = "MODEL_ROUND_FINISHED"
		}
	case "session.created", "session.updated", "response.function_call_arguments.done",
		"conversation.item.added", "session.closed", "response.canceled", "error":
	default:
		return
	}
	if event.Type == "response.function_call_arguments.done" {
		for _, item := range event.Items {
			if item.Arguments == "" {
				continue
			}
			obs.ModelContent(s.log, "MODEL_TOOL_ARGUMENTS", item.Arguments,
				slog.String("direction", "INBOUND"), slog.String("wireType", event.Type),
				slog.String("responseId", event.ResponseID), slog.String("toolCallId", item.CallID), slog.String("toolName", item.Name), slog.String("contentFormat", "JSON"))
		}
	}
	attrs := []slog.Attr{slog.String("direction", "INBOUND"), slog.String("wireType", event.Type),
		slog.String("responseId", responseID), slog.String("itemId", event.ItemID), slog.String("contentFormat", "JSON")}
	if !trace.started.IsZero() && strings.HasPrefix(event.Type, "response.") {
		attrs = append(attrs, slog.Int("providerTurn", trace.number), slog.String("promptId", trace.promptID))
		if name == "MODEL_ROUND_FINISHED" {
			attrs = append(attrs, slog.Int64("generationMs", time.Since(trace.started).Milliseconds()))
			if !trace.firstAudio.IsZero() {
				attrs = append(attrs, slog.Int64("firstAudioMs", trace.firstAudio.Sub(trace.started).Milliseconds()))
				if !trace.stopped.IsZero() && !trace.firstAudio.Before(trace.stopped) {
					attrs = append(attrs, slog.Int64("callerToFirstAudioMs", trace.firstAudio.Sub(trace.stopped).Milliseconds()))
				}
			}
			s.flushContentText("RESPONSE_ENDED")
		}
	}
	var payload any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if decoder.Decode(&payload) != nil {
		return
	}
	removeAudio(payload)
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
		obs.ModelContent(s.log, name, string(encoded), attrs...)
	}
}

func (s *Session) flushContentText(reason string) {
	trace := &s.contentTrace
	s.logPartialText(reason)
	trace.started, trace.stopped = time.Time{}, time.Time{}
}

func (s *Session) logPartialText(reason string) {
	trace := &s.contentTrace
	if trace.text.Len() > 0 {
		obs.ModelContent(s.log, "MODEL_RESPONSE_TEXT", trace.text.String(),
			slog.String("responseId", trace.responseID), slog.Int("providerTurn", trace.number),
			slog.String("promptId", trace.promptID), slog.Bool("isFinal", false),
			slog.String("reason", reason), slog.String("contentFormat", "TEXT"))
		trace.text.Reset()
	}
}

func removeAudio(value any) {
	switch value := value.(type) {
	case map[string]any:
		for key, field := range value {
			if key == "audio" {
				if _, ok := field.(string); ok {
					delete(value, key)
					continue
				}
			}
			removeAudio(field)
		}
	case []any:
		for _, field := range value {
			removeAudio(field)
		}
	}
}
