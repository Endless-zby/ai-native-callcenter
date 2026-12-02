// SPDX-License-Identifier: Apache-2.0

package doubao

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
)

func contentRecords(t *testing.T, output *bytes.Buffer) []map[string]any {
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

func contentInbound(t *testing.T, session *Session, payload any) {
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

func TestDoubaoContentCapturesPromptsToolsAndTurns(t *testing.T) {
	var output bytes.Buffer
	session := &Session{log: slog.New(slog.NewJSONHandler(&output, nil)).With("callId", "call-1")}
	prompt := strings.Repeat("完整提示词\n", 12000)
	raw, err := json.Marshal(map[string]any{"type": "session.create", "session": map[string]any{
		"instructions": prompt, "tools": []any{map[string]any{"name": "lookup", "description": "Find account", "parameters": map[string]any{"type": "object"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	id := session.logOutboundContent(raw)
	var restored strings.Builder
	for _, record := range contentRecords(t, &output) {
		if record["contentId"] != id || record["callId"] != "call-1" {
			t.Fatal("lost prompt correlation")
		}
		restored.WriteString(record["content"].(string))
	}
	if id == "" || restored.String() != string(raw) {
		t.Fatal("prompt or tool definitions were truncated")
	}
	for _, message := range []string{
		`{"type":"speech_text_buffer.commit","text":"opening line"}`,
		`{"type":"conversation.item.create","items":[{"call_id":"tool-1","role":"tool","content":[{"type":"text","text":"full tool output"}]}]}`,
	} {
		if session.logOutboundContent([]byte(message)) == "" {
			t.Fatal("missing outbound conversation content")
		}
	}
	contentInbound(t, session, map[string]any{"type": "conversation.item.input_audio_transcription.completed", "text": "customer words"})
	contentInbound(t, session, map[string]any{"type": "response.output_audio.started", "response_id": "r1"})
	session.logOutboundContent([]byte(`{"type":"session.update","session":{"instructions":"later prompt"}}`))
	contentInbound(t, session, map[string]any{"type": "response.output_audio.delta", "delta": "AUDIO-SENTINEL"})
	contentInbound(t, session, map[string]any{"type": "response.output_text.delta", "delta": "unfinished words"})
	contentInbound(t, session, map[string]any{"type": "response.function_call_arguments.done", "items": []any{
		map[string]any{"call_id": "t1", "name": "lookup", "arguments": `{"accountId":"acct-123"}`}}})
	contentInbound(t, session, map[string]any{"type": "response.output_audio.done", "response_id": "r1"})
	// Usage can arrive seconds later: it must not finish the same round twice.
	contentInbound(t, session, map[string]any{"type": "response.done", "response": map[string]any{"usage": map[string]any{"total_tokens": 17}}})
	finished := 0
	for _, record := range contentRecords(t, &output) {
		if record["event"] != "MODEL_ROUND_FINISHED" {
			continue
		}
		finished++
		if record["promptId"] != id || record["providerTurn"] != float64(1) {
			t.Fatalf("round prompt changed during generation: %v", record)
		}
		for _, key := range []string{"generationMs", "firstAudioMs", "callerToFirstAudioMs"} {
			if value, ok := record[key].(float64); !ok || value < 0 {
				t.Fatalf("invalid %s: %v", key, record)
			}
		}
	}
	if finished != 1 || !strings.Contains(output.String(), "unfinished words") || !strings.Contains(output.String(), "acct-123") || strings.Contains(output.String(), "AUDIO-SENTINEL") {
		t.Fatal("incorrect round boundary, missing text/tool args or captured audio")
	}
}

func TestDoubaoContentRetainsInterruptedTextAndOmitsAudio(t *testing.T) {
	var output bytes.Buffer
	session := &Session{log: slog.New(slog.NewJSONHandler(&output, nil))}
	contentInbound(t, session, map[string]any{"type": "response.output_audio.started", "response_id": "old"})
	contentInbound(t, session, map[string]any{"type": "response.output_text.delta", "delta": "old partial"})
	contentInbound(t, session, map[string]any{"type": "response.output_audio.started", "response_id": "new"})
	contentInbound(t, session, map[string]any{"type": "response.output_text.delta", "delta": "new partial"})
	session.flushContentText("CONNECTION_CLOSED")
	for _, words := range []string{"old partial", "new partial", "PREEMPTED", "CONNECTION_CLOSED"} {
		if !strings.Contains(output.String(), words) {
			t.Fatalf("lost %q", words)
		}
	}
	output.Reset()
	contentInbound(t, session, map[string]any{"type": "conversation.item.added", "item": map[string]any{
		"content": []any{map[string]any{"audio": "BINARY-SENTINEL", "text": "keep text"}}}})
	if strings.Contains(output.String(), "BINARY-SENTINEL") || !strings.Contains(output.String(), "keep text") {
		t.Fatal("echoed binary audio was not removed independently of text")
	}
	session.log = slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelWarn}))
	output.Reset()
	contentInbound(t, session, map[string]any{"type": "response.output_text.delta", "delta": "hidden"})
	if output.Len() != 0 || session.contentTrace.text.Len() != 0 || session.logOutboundContent([]byte(`{"type":"session.create"}`)) != "" {
		t.Fatal("capture ignored the log level")
	}
}

func TestDoubaoAudioContentCaptureAddsNoAllocations(t *testing.T) {
	session := &Session{log: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	event := &wireEvent{Type: "response.output_audio.delta", Delta: "AAEC"}
	if count := testing.AllocsPerRun(100, func() { session.logInboundContent(event, nil) }); count != 0 {
		t.Fatalf("audio logging adds %v allocations per frame", count)
	}
}
