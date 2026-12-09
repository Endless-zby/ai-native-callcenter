// SPDX-License-Identifier: Apache-2.0

package obs

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestModelContentPreservesCompleteUTF8InBoundedParts(t *testing.T) {
	for _, content := range []string{"", "short\ntext", strings.Repeat("a", 16383) + "你好", strings.Repeat("提示词\n\"<>&", 10000)} {
		var output bytes.Buffer
		log := slog.New(slog.NewJSONHandler(&output, nil)).With("callId", "call-1")
		id := ModelContent(log, "MODEL_TEST", content, slog.String("wireType", "session.update"))
		var restored strings.Builder
		decoder := json.NewDecoder(&output)
		count, total := 0, 0
		for decoder.More() {
			var record struct {
				Event        string `json:"event"`
				Content      string `json:"content"`
				ContentID    string `json:"contentId"`
				CallID       string `json:"callId"`
				WireType     string `json:"wireType"`
				ContentPart  int    `json:"contentPart"`
				ContentParts int    `json:"contentParts"`
			}
			if err := decoder.Decode(&record); err != nil {
				t.Fatal(err)
			}
			count++
			total = record.ContentParts
			if record.ContentID != id || record.Event != "MODEL_TEST" || record.CallID != "call-1" || record.WireType != "session.update" || record.ContentPart != count {
				t.Fatalf("incorrect correlation or part order: %+v", record)
			}
			if len(record.Content) > 16384 || !utf8.ValidString(record.Content) {
				t.Fatal("content part exceeded its bound or split a UTF-8 character")
			}
			restored.WriteString(record.Content)
		}
		if id == "" || restored.String() != content || count != total || count == 0 {
			t.Fatalf("content was truncated or duplicated: got %d/%d parts", count, total)
		}
	}
}

func TestModelContentHonorsLogLevel(t *testing.T) {
	var output bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if id := ModelContent(log, "MODEL_TEST", "content"); id != "" || output.Len() != 0 {
		t.Fatal("disabled INFO capture still produced content")
	}
}
