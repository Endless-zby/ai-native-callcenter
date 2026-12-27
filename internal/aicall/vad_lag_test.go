// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"testing"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/media"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

// The speech-end lag is dated from the last uplink slot whose frame still
// carried speech, after conversion and echo suppression, and is consumed by
// the first speech_stopped that follows.
func TestVADSpeechEndLagIsLastVoicedUplinkFrameToSpeechStopped(t *testing.T) {
	for _, f := range []uplinkFormat{
		{"PCMU to PCM16", media.LawMu, provider.QwenProfile(), false},
		{"PCMA to PCM16", media.LawAlaw, provider.QwenProfile(), false},
	} {
		t.Run(f.name, func(t *testing.T) {
			session, _ := newUplinkSession(t, f)
			epoch := time.Unix(1_000_000, 0)
			var nowAt time.Duration
			session.vadLagNow = func() time.Time { return epoch.Add(nowAt) }
			clock := newUplinkClock(epoch)
			converted := make([]byte, 0, media.FrameSamples*8)
			before := readTurnCounts(t, f.profile.Name)

			// One voiced slot, then a fill slot: the fill must not move the
			// timestamp.
			clock.push(realFrame(f.law, 1))
			if _, err := session.sendDueSlots(clock, nil, epoch.Add(uplinkSlot), converted); err != nil {
				t.Fatal(err)
			}
			if _, err := session.sendDueSlots(clock, nil, epoch.Add(2*uplinkSlot), converted); err != nil {
				t.Fatal(err)
			}

			// 500 ms after the voiced slot's nominal send time.
			nowAt = 520 * time.Millisecond
			session.recordSpeechEndLag()

			after := readTurnCounts(t, f.profile.Name)
			if got := after.vadLag - before.vadLag; got != 1 {
				t.Fatalf("aicc_vad_speech_end_lag_ms gained %d samples, want 1", got)
			}
			// The timestamp is consumed: a second stop with no new voiced
			// frame records nothing.
			session.recordSpeechEndLag()
			if got := readTurnCounts(t, f.profile.Name).vadLag - before.vadLag; got != 1 {
				t.Fatalf("a second stop gained %d samples in total, want 1", got)
			}
		})
	}
}

// Silence never dates the lag, and a timestamp too old to belong to the stop
// is dropped and consumed.
func TestVADSpeechEndLagSkipsSilenceAndStaleSamples(t *testing.T) {
	f := uplinkFormat{"PCMU to PCM16", media.LawMu, provider.QwenProfile(), false}
	session, _ := newUplinkSession(t, f)
	epoch := time.Unix(1_000_000, 0)
	var nowAt time.Duration
	session.vadLagNow = func() time.Time { return epoch.Add(nowAt) }
	clock := newUplinkClock(epoch)
	converted := make([]byte, 0, media.FrameSamples*8)
	before := readTurnCounts(t, f.profile.Name)

	silence := append([]byte(nil), media.SilenceFrame(media.LawMu)...)
	clock.push(silence)
	if _, err := session.sendDueSlots(clock, nil, epoch.Add(uplinkSlot), converted); err != nil {
		t.Fatal(err)
	}
	nowAt = 520 * time.Millisecond
	session.recordSpeechEndLag()
	if got := readTurnCounts(t, f.profile.Name).vadLag - before.vadLag; got != 0 {
		t.Fatalf("a silence-only stop recorded %d samples, want 0", got)
	}

	session.lastNonSilentUplinkNano.Store(epoch.Add(uplinkSlot).UnixNano())
	nowAt = 11 * time.Second
	session.recordSpeechEndLag()
	if got := readTurnCounts(t, f.profile.Name).vadLag - before.vadLag; got != 0 {
		t.Fatalf("a stale timestamp recorded %d samples, want 0", got)
	}
}
