// SPDX-License-Identifier: Apache-2.0

package modelconfig

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// UsageAccount is one account's counters in a usage-history sample. It is a
// response view: credentials and configuration never enter the history.
type UsageAccount struct {
	AccountID      uuid.UUID
	Name           string
	KeyHint        string
	TPMUsed        int64
	TPMLimit       int
	ActiveSessions int
	SessionStarts  int
}

// UsageSample is one point in the in-memory model-account usage history.
type UsageSample struct {
	SampledAt time.Time
	Accounts  []UsageAccount
}

// UsageHistory is a bounded, process-local ring of recent usage samples.
// It is intentionally not persisted: after a restart the page starts with a
// fresh history and fills it again from the live sampler.
type UsageHistory struct {
	mu       sync.RWMutex
	window   time.Duration
	capacity int
	samples  []UsageSample
}

// NewUsageHistory creates a history that keeps at most capacity samples and
// never returns a sample older than window.
func NewUsageHistory(window time.Duration, capacity int) *UsageHistory {
	if capacity < 1 {
		capacity = 1
	}
	return &UsageHistory{window: window, capacity: capacity}
}

// Window reports how much time a returned sample can cover.
func (h *UsageHistory) Window() time.Duration {
	if h == nil {
		return 0
	}
	return h.window
}

// Record appends one sample, dropping samples outside the window or beyond
// the fixed capacity. The caller's Account values are copied into the sample.
func (h *UsageHistory) Record(rows []Account, at time.Time) {
	if h == nil {
		return
	}
	accounts := make([]UsageAccount, 0, len(rows))
	for _, row := range rows {
		accounts = append(accounts, UsageAccount{
			AccountID: row.ID, Name: row.Name, KeyHint: row.KeyHint,
			TPMUsed: row.TPMUsed, TPMLimit: row.TPMLimit,
			ActiveSessions: row.ActiveSessions, SessionStarts: row.SessionStarts,
		})
	}

	h.mu.Lock()
	h.samples = append(h.samples, UsageSample{SampledAt: at, Accounts: accounts})
	cutoff := at.Add(-h.window)
	first := 0
	for first < len(h.samples) && h.samples[first].SampledAt.Before(cutoff) {
		first++
	}
	if first > 0 {
		copy(h.samples, h.samples[first:])
		h.samples = h.samples[:len(h.samples)-first]
	}
	if over := len(h.samples) - h.capacity; over > 0 {
		copy(h.samples, h.samples[over:])
		h.samples = h.samples[:len(h.samples)-over]
	}
	h.mu.Unlock()
}

// Samples returns a deep copy of the retained samples, oldest first.
func (h *UsageHistory) Samples() []UsageSample {
	if h == nil {
		return nil
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]UsageSample, len(h.samples))
	for i, sample := range h.samples {
		out[i] = UsageSample{
			SampledAt: sample.SampledAt,
			Accounts:  append([]UsageAccount(nil), sample.Accounts...),
		}
	}
	return out
}
