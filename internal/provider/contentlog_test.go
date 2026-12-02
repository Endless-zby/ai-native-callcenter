// SPDX-License-Identifier: Apache-2.0

package provider

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
)

func contentLogRecords(t *testing.T, output *bytes.Buffer) []map[string]any {
	t.Helper()
	decoder := json.NewDecoder(bytes.NewReader(output.Bytes()))
	var records []map[string]any
	for decoder.More() {
		var record map[string]any
		if err := decoder.Decode(&record); err != nil {
			t.Fatal(err)
		}
		records = append(records, record)
	}
	return records
}

func contentLogInbound(t *testing.T, session *Realtime, payload any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var event wireEvent
	if err := json.Unmarshal(raw, &event); err != nil {
		t.Fatal(err)
	}
	session.logInboundContent(&event, raw)
}

func TestRealtimeContentCapturesExactPromptsAndToolPayloads(t *testing.T) {
	var output bytes.Buffer
	session := &Realtime{log: slog.New(slog.NewJSONHandler(&output, nil)).With("callId", "call-test")}
	for _, payload := range []any{
		map[string]any{"type": "session.update", "session": map[string]any{
			"instructions": strings.Repeat("完整提示词\n", 12000), "tools": []any{map[string]any{
				"name": "lookup", "description": "Look up an account", "parameters": map[string]any{"type": "object"}}}}},
		map[string]any{"type": "session.update", "session": map[string]any{"instructions": "updated phase"}},
		map[string]any{"type": "response.create", "response": map[string]any{"instructions": "Say exactly: hello"}},
		userTextItem("DTMF 2\nAdditional cue"),
		map[string]any{"type": "conversation.item.create", "item": map[string]any{
			"type": "function_call_output", "call_id": "tool-1", "output": `{"balance":123,"hint":"Tell the caller"}`}},
	} {
		output.Reset()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		id := session.logOutboundContent(raw)
		var restored strings.Builder
		for _, record := range contentLogRecords(t, &output) {
			if record["callId"] != "call-test" || record["contentId"] != id || record["direction"] != "OUTBOUND" {
				t.Fatalf("incorrect attribution: %v", record)
			}
			restored.WriteString(record["content"].(string))
		}
		if id == "" || restored.String() != string(raw) {
			t.Fatal("outbound content differs from the encoded wire message")
		}
	}
	output.Reset()
	if session.logOutboundContent([]byte(`{"type":"input_audio_buffer.append","audio":"AUDIO-SENTINEL"}`)) != "" || output.Len() != 0 {
		t.Fatal("caller audio was captured")
	}
}

func TestRealtimeContentTracksPromptRoundAndPartialAnswers(t *testing.T) {
	var output bytes.Buffer
	session := &Realtime{log: slog.New(slog.NewJSONHandler(&output, nil))}
	promptID := session.logOutboundContent([]byte(`{"type":"session.update","session":{"instructions":"original"}}`))
	contentLogInbound(t, session, map[string]any{"type": "input_audio_buffer.speech_stopped"})
	contentLogInbound(t, session, map[string]any{"type": "response.created", "response": map[string]any{"id": "r1"}})
	session.logOutboundContent([]byte(`{"type":"session.update","session":{"instructions":"next phase"}}`))
	contentLogInbound(t, session, map[string]any{"type": "response.audio.delta", "response_id": "r1", "delta": "AUDIO-SENTINEL"})
	contentLogInbound(t, session, map[string]any{"type": "response.audio_transcript.delta", "response_id": "r1", "item_id": "i1", "delta": "unfinished answer"})
	// A separate content part must not overwrite the first one.
	contentLogInbound(t, session, map[string]any{"type": "response.audio_transcript.delta", "response_id": "r1", "item_id": "i1", "content_index": 1, "delta": "second part"})
	contentLogInbound(t, session, map[string]any{"type": "response.function_call_arguments.done", "response_id": "r1", "call_id": "t1", "name": "lookup", "arguments": `{"accountId":"acct-123"}`})
	contentLogInbound(t, session, map[string]any{"type": "response.done", "response": map[string]any{
		"id": "r1", "status": "cancelled", "output": []any{map[string]any{
			"content": []any{map[string]any{"type": "audio", "audio": "AUDIO-SENTINEL", "transcript": "final answer"}}}}}})
	var finished map[string]any
	var partials []string
	var allContent strings.Builder
	for _, record := range contentLogRecords(t, &output) {
		if record["event"] == "MODEL_ROUND_FINISHED" {
			finished = record
		}
		if record["event"] == "MODEL_RESPONSE_TEXT" {
			partials = append(partials, record["content"].(string))
			if record["isFinal"] != false {
				t.Fatal("an interrupted partial was presented as final")
			}
		}
		allContent.WriteString(record["content"].(string))
	}
	if finished == nil || finished["promptId"] != promptID || finished["providerTurn"] != float64(1) {
		t.Fatalf("round was attributed to a prompt sent after it started: %v", finished)
	}
	for _, key := range []string{"generationMs", "firstAudioMs", "callerToFirstAudioMs"} {
		if value, ok := finished[key].(float64); !ok || value < 0 {
			t.Fatalf("missing or invalid %s: %v", key, finished)
		}
	}
	if len(partials) != 2 || strings.Contains(allContent.String(), "AUDIO-SENTINEL") || !strings.Contains(allContent.String(), "acct-123") || !strings.Contains(allContent.String(), "final answer") {
		t.Fatalf("missing text/tool content or captured audio: partials=%v", partials)
	}
	if len(session.contentTrace.rounds) != 0 || len(session.contentTrace.texts) != 0 {
		t.Fatal("completed diagnostics retained response buffers")
	}
	contentLogInbound(t, session, map[string]any{"type": "response.output_text.delta", "delta": "lost connection answer"})
	session.flushContentText("CONNECTION_CLOSED")
	if !strings.Contains(output.String(), "lost connection answer") {
		t.Fatal("connection loss discarded unfinished words")
	}
}

func TestRealtimeContentOmitsNormalDeltasAndHonorsLevel(t *testing.T) {
	var output bytes.Buffer
	session := &Realtime{log: slog.New(slog.NewJSONHandler(&output, nil))}
	contentLogInbound(t, session, map[string]any{"type": "response.audio_transcript.delta", "delta": "hello"})
	if output.Len() != 0 {
		t.Fatal("per-delta log noise")
	}
	contentLogInbound(t, session, map[string]any{"type": "response.audio_transcript.done", "transcript": "hello"})
	contentLogInbound(t, session, map[string]any{"type": "response.done"})
	if strings.Contains(output.String(), "MODEL_RESPONSE_TEXT") {
		t.Fatal("a completed transcript was repeated as a partial")
	}
	session.log = slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelWarn}))
	output.Reset()
	contentLogInbound(t, session, map[string]any{"type": "response.audio_transcript.delta", "delta": "hidden"})
	if output.Len() != 0 || len(session.contentTrace.texts) != 0 || session.logOutboundContent([]byte(`{"type":"response.create"}`)) != "" {
		t.Fatal("disabled capture retained or logged content")
	}
}

func TestRealtimeContentExcludesEchoedSessionCredentials(t *testing.T) {
	var output bytes.Buffer
	session := &Realtime{log: slog.New(slog.NewJSONHandler(&output, nil))}
	contentLogInbound(t, session, map[string]any{"type": "session.created", "session": map[string]any{
		"instructions": "keep these instructions", "client_secret": map[string]any{"value": "SECRET-SENTINEL"}, "api_key": "KEY-SENTINEL"}})
	if strings.Contains(output.String(), "SECRET-SENTINEL") || strings.Contains(output.String(), "KEY-SENTINEL") || !strings.Contains(output.String(), "keep these instructions") {
		t.Fatal("provider-echoed session credential was captured or instructions were lost")
	}
}

func TestRealtimeContentDoesNotAttributeCallerTranscriptToCurrentResponse(t *testing.T) {
	var output bytes.Buffer
	session := &Realtime{log: slog.New(slog.NewJSONHandler(&output, nil))}
	contentLogInbound(t, session, map[string]any{"type": "response.created", "response": map[string]any{"id": "r1"}})
	output.Reset()
	contentLogInbound(t, session, map[string]any{"type": "conversation.item.input_audio_transcription.completed", "item_id": "caller-1", "transcript": "late caller transcript"})
	records := contentLogRecords(t, &output)
	if len(records) != 1 || records[0]["responseId"] != "" || records[0]["itemId"] != "caller-1" || records[0]["providerTurn"] != nil {
		t.Fatal("an unordered caller transcript was assigned to the bot response in progress")
	}
}

func TestRealtimeContentStreamsLongInterruptedAnswersWithoutTruncation(t *testing.T) {
	var output bytes.Buffer
	session := &Realtime{log: slog.New(slog.NewJSONHandler(&output, nil))}
	chunk := strings.Repeat("你好", 3000)
	for range 5 {
		contentLogInbound(t, session, map[string]any{"type": "response.audio_transcript.delta", "delta": chunk})
	}
	session.flushContentText("CONNECTION_CLOSED")
	var restored strings.Builder
	for _, record := range contentLogRecords(t, &output) {
		if record["event"] == "MODEL_RESPONSE_TEXT" {
			restored.WriteString(record["content"].(string))
		}
	}
	if restored.String() != strings.Repeat(chunk, 5) {
		t.Fatal("stream chunk boundaries lost or repeated words")
	}
}

func TestRealtimeAudioContentCaptureAddsNoAllocations(t *testing.T) {
	session := &Realtime{log: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	event := &wireEvent{Type: "response.audio.delta", Delta: "AAEC"}
	if count := testing.AllocsPerRun(100, func() { session.logInboundContent(event, nil) }); count != 0 {
		t.Fatalf("audio logging adds %v allocations per frame", count)
	}
}
