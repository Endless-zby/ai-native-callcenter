// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"context"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/transcribe"
)

type backfillFakeStore struct {
	*fakeChainStore
	candidates []CallerAudioCandidate
	listed     int
}

func (f *backfillFakeStore) CallerAudioBackfillCandidates(_ context.Context, _ time.Time) ([]CallerAudioCandidate, error) {
	f.listed++
	return f.candidates, nil
}

func TestServiceBackfillsCallerAudioFromRecording(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 28, 8, 53, 42, 0, time.UTC)
	callID := uuid.Must(uuid.NewV7())
	// 20 voiced frames at -36 dBFS then 60 non-voiced frames at -42 dBFS.
	var samples []int16
	for range 20 {
		for range 160 {
			samples = append(samples, 519)
		}
	}
	for range 60 {
		for range 160 {
			samples = append(samples, 260)
		}
	}
	key := filepath.ToSlash(filepath.Join("2026", "12", "28", callID.String()+".wav"))
	path := filepath.Join(dir, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, transcribe.EncodeWAV(samples, 8000), 0o600); err != nil {
		t.Fatal(err)
	}
	cdr := CDR{
		CallID: callID, StartedAt: base, AnsweredAt: base, EndedAt: base.Add(2 * time.Second),
		CallType: "INBOUND", Status: "ANSWERED", HangupCause: "NORMAL_CLEARING",
		TotalSec: 2, BotSec: 2,
	}
	fake := newFakeChainStore()
	store := &backfillFakeStore{
		fakeChainStore: fake,
		candidates: []CallerAudioCandidate{{
			CallID: callID, OccurredAt: base.Add(2 * time.Second), RecordingKey: key,
		}},
	}
	ledger := &fakeChainLedger{cdrs: map[uuid.UUID]CDR{callID: cdr}}
	svc := NewService(store, ledger, "", dir, time.Hour, time.Second,
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	svc.now = func() time.Time { return base.Add(time.Hour) }

	svc.cycle(context.Background())
	if store.listed != 1 {
		t.Fatalf("candidate query calls = %d, want 1", store.listed)
	}
	event, ok := store.events["backfill:caller-audio:"+callID.String()]
	if !ok {
		t.Fatalf("events = %v, want backfilled caller audio event", store.events)
	}
	if event.Code != EventCallerAudioLevel || event.Stage != StageMedia {
		t.Fatalf("event = %s/%s, want %s/%s", event.Code, event.Stage, EventCallerAudioLevel, StageMedia)
	}
	summary := store.summaries[callID]
	if summary.CallerSpeechLevelDb == nil || math.Abs(*summary.CallerSpeechLevelDb-(-36)) > 0.2 {
		t.Fatalf("callerSpeechLevelDb = %v, want about -36", summary.CallerSpeechLevelDb)
	}
	if summary.CallerNoiseFloorDb == nil || math.Abs(*summary.CallerNoiseFloorDb-(-42)) > 0.5 {
		t.Fatalf("callerNoiseFloorDb = %v, want about -42", summary.CallerNoiseFloorDb)
	}
	if !hasAnomaly(store.anomalies[callID], CodeCallerAudioTooQuiet) {
		t.Fatalf("anomalies = %v, want %s", anomalyCodes(store.anomalies[callID]), CodeCallerAudioTooQuiet)
	}
	if !hasAnomaly(store.anomalies[callID], CodeCallerNoiseFloorHigh) {
		t.Fatalf("anomalies = %v, want %s", anomalyCodes(store.anomalies[callID]), CodeCallerNoiseFloorHigh)
	}
	if got := store.states[stateCallerAudioBackfill]; got != callerAudioBackfillVer {
		t.Fatalf("backfill state = %q, want %q", got, callerAudioBackfillVer)
	}

	svc.cycle(context.Background())
	if store.listed != 1 {
		t.Fatalf("second cycle re-ran the backfill: listed = %d", store.listed)
	}
}
