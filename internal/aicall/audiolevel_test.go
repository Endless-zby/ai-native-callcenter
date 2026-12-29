// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"math"
	"testing"
)

func meanSquareDb(db float64) int64 {
	return int64((32768.0 * 32768.0) * math.Pow(10, db/10))
}

func TestCallerAudioMeterReportsSpeechLevelAndNoiseFloor(t *testing.T) {
	var meter callerAudioMeter
	speech := meanSquareDb(-36)
	for range 20 {
		meter.observe(speech)
	}
	noise := meanSquareDb(-55)
	for range 60 {
		meter.observe(noise)
	}
	levels := meter.levels()
	if !levels.hasFrames || !levels.hasSpeech || !levels.hasNoise {
		t.Fatalf("levels = %+v, want speech and noise", levels)
	}
	if math.Abs(levels.speechLevelDb-(-36)) > 0.1 {
		t.Fatalf("speech level = %.2f dBFS, want -36", levels.speechLevelDb)
	}
	if math.Abs(levels.noiseFloorDb-(-55)) > 0.5 {
		t.Fatalf("noise floor = %.2f dBFS, want -55", levels.noiseFloorDb)
	}
	if levels.speechMs != 400 || levels.noiseMs != 1200 {
		t.Fatalf("durations = %d/%d ms, want 400/1200", levels.speechMs, levels.noiseMs)
	}
}

func TestCallerAudioMeterDropsLevelsWithTooFewFrames(t *testing.T) {
	var meter callerAudioMeter
	for range 5 {
		meter.observe(meanSquareDb(-36))
	}
	for range 10 {
		meter.observe(meanSquareDb(-55))
	}
	levels := meter.levels()
	if !levels.hasFrames {
		t.Fatal("frames were observed, hasFrames should be true")
	}
	if levels.hasSpeech || levels.hasNoise {
		t.Fatalf("levels = %+v, want no reportable speech or noise", levels)
	}
}
