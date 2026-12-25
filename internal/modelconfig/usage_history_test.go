// SPDX-License-Identifier: Apache-2.0

package modelconfig

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestUsageHistoryKeepsWindowAndCapacity(t *testing.T) {
	h := NewUsageHistory(2*time.Hour, 2)
	start := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	id := uuid.New()
	row := Account{ID: id, Name: "primary", KeyHint: "sk-...", TPMUsed: 12, TPMLimit: 100, ActiveSessions: 2, SessionStarts: 3}

	h.Record([]Account{row}, start)
	h.Record([]Account{row}, start.Add(time.Hour))
	h.Record([]Account{row}, start.Add(2*time.Hour+time.Second))
	got := h.Samples()
	if len(got) != 2 {
		t.Fatalf("samples = %d, want 2 after pruning", len(got))
	}
	if !got[0].SampledAt.Equal(start.Add(time.Hour)) || !got[1].SampledAt.Equal(start.Add(2*time.Hour+time.Second)) {
		t.Fatalf("sample times = %v, %v", got[0].SampledAt, got[1].SampledAt)
	}
	if got[1].Accounts[0].AccountID != id || got[1].Accounts[0].TPMUsed != 12 {
		t.Fatalf("account = %+v", got[1].Accounts[0])
	}

	h.Record([]Account{row}, start.Add(3*time.Hour))
	got = h.Samples()
	if len(got) != 2 {
		t.Fatalf("samples = %d, want capacity 2", len(got))
	}
}

func TestUsageHistorySamplesAreCopies(t *testing.T) {
	h := NewUsageHistory(time.Hour, 2)
	row := Account{ID: uuid.New(), Name: "primary"}
	at := time.Now().UTC()
	h.Record([]Account{row}, at)
	got := h.Samples()
	got[0].Accounts[0].Name = "changed"
	got[0].SampledAt = at.Add(time.Hour)
	again := h.Samples()
	if again[0].Accounts[0].Name != "primary" || !again[0].SampledAt.Equal(at) {
		t.Fatalf("history was mutated through returned sample: %+v", again[0])
	}
}
