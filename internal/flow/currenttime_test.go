// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestGetCurrentTimeReturnsTheRequestedTimezone(t *testing.T) {
	t.Parallel()
	e := testEngine(t, LangZH)
	r := NewRuntime(e, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	r.now = func() time.Time {
		return time.Date(2026, 12, 3, 18, 5, 6, 0, time.UTC)
	}

	output := r.currentTime(map[string]any{"timezone": "Asia/Shanghai"}).asToolOutput()
	var got map[string]any
	if err := json.Unmarshal([]byte(output), &got); err != nil {
		t.Fatalf("decode %s: %v", output, err)
	}
	if got["ok"] != "1" {
		t.Fatalf("ok = %v: %s", got["ok"], output)
	}
	if got["date"] != "2026-12-04" || got["time"] != "02:05:06" {
		t.Errorf("date/time = %v %v, want 2026-12-04 02:05:06", got["date"], got["time"])
	}
	if got["weekday"] != "星期五" {
		t.Errorf("weekday = %v, want 星期五", got["weekday"])
	}
	if got["timezone"] != "Asia/Shanghai" {
		t.Errorf("timezone = %v", got["timezone"])
	}
}

func TestGetCurrentTimeRejectsAnUnknownTimezone(t *testing.T) {
	t.Parallel()
	e := testEngine(t, LangEN)
	r := NewRuntime(e, nil, nil, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	output := r.currentTime(map[string]any{"timezone": "Mars/Olympus"}).asToolOutput()
	var got map[string]any
	if err := json.Unmarshal([]byte(output), &got); err != nil {
		t.Fatalf("decode %s: %v", output, err)
	}
	if got["ok"] != "0" {
		t.Errorf("unknown timezone accepted: %s", output)
	}
}
