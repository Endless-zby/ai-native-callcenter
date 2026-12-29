// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/rasonyang/ai-native-callcenter/internal/transcribe"
)

const (
	stateCallerAudioBackfill = "caller_audio_backfill"
	callerAudioBackfillVer   = "1"

	// Same thresholds as the live caller audio meter in internal/aicall.
	backfillSpeechMeanSquare = 100_000
	backfillMinSpeechFrames  = 10
	backfillMinNoiseFrames   = 50
	backfillNoiseHistBins    = 200
)

type callerAudioMeasurement struct {
	hasSpeech     bool
	speechLevelDb float64
	speechMs      int
	hasNoise      bool
	noiseFloorDb  float64
	noiseMs       int
}

// maybeBackfillCallerAudio scans the lookback window's recordings once per
// deployment and writes a CALLER_AUDIO_LEVEL event for each call that has no
// live measurement yet. It runs inside the importer goroutine, never on the
// call path, and is idempotent through the event key and state marker.
func (s *Service) maybeBackfillCallerAudio(ctx context.Context) {
	if strings.TrimSpace(s.recordingDir) == "" {
		return
	}
	bfStore, ok := s.store.(callerAudioBackfillStore)
	if !ok {
		return
	}
	value, exists, err := s.store.GetState(ctx, stateCallerAudioBackfill)
	if err != nil {
		s.log.Warn("cannot read caller audio backfill state", "error", err)
		return
	}
	if exists && strings.TrimSpace(value) == callerAudioBackfillVer {
		return
	}
	since := s.now().Add(-s.lookback).UTC()
	candidates, err := bfStore.CallerAudioBackfillCandidates(ctx, since)
	if err != nil {
		s.log.Warn("cannot list caller audio backfill candidates", "error", err)
		return
	}
	processed := 0
	for _, candidate := range candidates {
		if err := s.backfillCallerAudio(ctx, candidate); err != nil {
			s.log.Warn("caller audio backfill skipped", "callId", candidate.CallID, "error", err)
			continue
		}
		processed++
	}
	if err := s.store.SetState(ctx, stateCallerAudioBackfill, callerAudioBackfillVer); err != nil {
		s.log.Warn("cannot save caller audio backfill state", "error", err)
		return
	}
	s.log.Info("caller audio backfill finished", "calls", processed, "candidates", len(candidates))
}

func (s *Service) backfillCallerAudio(ctx context.Context, candidate CallerAudioCandidate) error {
	key := filepath.FromSlash(strings.TrimSpace(candidate.RecordingKey))
	if key == "" || filepath.IsAbs(key) || key == ".." || strings.HasPrefix(key, ".."+string(filepath.Separator)) {
		return errors.New("invalid recording object key")
	}
	data, err := os.ReadFile(filepath.Join(s.recordingDir, key))
	if err != nil {
		return err
	}
	pcm, err := transcribe.ParseWAV(data)
	if err != nil {
		return err
	}
	if len(pcm.Channels) == 0 || pcm.Rate <= 0 {
		return errors.New("recording has no audio channel")
	}
	// FreeSWITCH stereo recordings keep the caller on channel 0.
	measured := measureCallerAudio(pcm.Channels[0], pcm.Rate)
	if !measured.hasSpeech && !measured.hasNoise {
		return nil
	}
	attributes := map[string]any{
		"callerSpeechMs": measured.speechMs,
		"callerNoiseMs":  measured.noiseMs,
	}
	if measured.hasSpeech {
		attributes["callerSpeechLevelDb"] = roundDb(measured.speechLevelDb)
	}
	if measured.hasNoise {
		attributes["callerNoiseFloorDb"] = roundDb(measured.noiseFloorDb)
	}
	occurredAt := candidate.OccurredAt.UTC()
	if occurredAt.IsZero() {
		occurredAt = s.now().UTC()
	}
	event := Event{
		CallID:     candidate.CallID,
		Key:        fmt.Sprintf("backfill:caller-audio:%s", candidate.CallID),
		OccurredAt: occurredAt,
		Stage:      StageMedia,
		Code:       EventCallerAudioLevel,
		Source:     "AICC",
		Actor:      "AICC",
		SourceRole: "CALLER",
		TargetRole: "AI_UAS",
		Transport:  "RTP",
		Attributes: attributes,
		Raw: map[string]any{
			"source":    "recording",
			"objectKey": candidate.RecordingKey,
		},
	}
	if err := s.store.IngestEvents(ctx, []Event{event}); err != nil {
		return err
	}
	return s.rebuild(ctx, candidate.CallID)
}

func measureCallerAudio(samples []int16, rate int) callerAudioMeasurement {
	frame := rate / 50
	if frame < 1 {
		frame = 1
	}
	var (
		speechFrames int64
		speechEnergy int64
		noiseFrames  int64
		noiseHist    [backfillNoiseHistBins]int64
	)
	for start := 0; start+frame <= len(samples); start += frame {
		var sum int64
		for _, sample := range samples[start : start+frame] {
			v := int64(sample)
			sum += v * v
		}
		meanSquare := sum / int64(frame)
		if meanSquare >= backfillSpeechMeanSquare {
			speechFrames++
			speechEnergy += meanSquare
			continue
		}
		noiseFrames++
		db := 10 * math.Log10(math.Max(float64(meanSquare), 1)/(32768.0*32768.0))
		bin := int(-db * 2)
		if bin < 0 {
			bin = 0
		}
		if bin >= backfillNoiseHistBins {
			bin = backfillNoiseHistBins - 1
		}
		noiseHist[bin]++
	}
	out := callerAudioMeasurement{
		speechMs: int(speechFrames) * 20,
		noiseMs:  int(noiseFrames) * 20,
	}
	if speechFrames >= backfillMinSpeechFrames {
		out.hasSpeech = true
		mean := float64(speechEnergy) / float64(speechFrames)
		out.speechLevelDb = 10 * math.Log10(math.Max(mean, 1)/(32768.0*32768.0))
	}
	if noiseFrames >= backfillMinNoiseFrames {
		out.hasNoise = true
		target := (noiseFrames + 1) / 2
		var seen int64
		for bin, count := range noiseHist {
			seen += count
			if seen >= target {
				out.noiseFloorDb = -(float64(bin) + 0.5) / 2
				break
			}
		}
	}
	return out
}

func roundDb(value float64) float64 { return math.Round(value*10) / 10 }
