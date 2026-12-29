// SPDX-License-Identifier: Apache-2.0

package aicall

import "math"

// The caller's uplink audio levels are measured on the frames the provider
// actually receives (after echo suppression, excluding silence fills): the
// call-chain read model uses them to tell a phone that is too quiet from a
// line that keeps a persistent noise floor. Measurement only: nothing here
// changes audio, VAD or the provider timeline.
const (
	// callerAudioSpeechThreshold is the same -40 dBFS mean-square boundary the
	// speech-end lag measurement uses: above typical line noise, below speech.
	callerAudioSpeechThreshold = vadSpeechEndEnergyThreshold
	// callerAudioMinSpeechFrames is 200 ms of voiced frames before a speech
	// level is reported.
	callerAudioMinSpeechFrames = 10
	// callerAudioMinNoiseFrames is 1 s of non-voiced frames before a noise
	// floor is reported.
	callerAudioMinNoiseFrames = 50
	// callerAudioNoiseHistBins covers 0 to -100 dBFS in 0.5 dB steps, so the
	// median non-voiced frame level is kept without storing every frame.
	callerAudioNoiseHistBins = 200
)

// callerAudioMeter accumulates one call's caller uplink levels. Only the
// uplink pump goroutine touches it (observe in sendDueSlots, levels at
// teardown), so it needs no lock.
type callerAudioMeter struct {
	speechFrames int64
	speechEnergy int64
	noiseFrames  int64
	noiseHist    [callerAudioNoiseHistBins]int64
}

// observe adds one 20 ms encoded uplink frame, given its mean-square level.
func (m *callerAudioMeter) observe(meanSquare int64) {
	if meanSquare >= callerAudioSpeechThreshold {
		m.speechFrames++
		m.speechEnergy += meanSquare
		return
	}
	m.noiseFrames++
	db := levelDbFromMeanSquare(float64(meanSquare))
	bin := int(-db * 2)
	if bin < 0 {
		bin = 0
	}
	if bin >= callerAudioNoiseHistBins {
		bin = callerAudioNoiseHistBins - 1
	}
	m.noiseHist[bin]++
}

// callerAudioLevels is the call's reportable caller audio summary. A level is
// present only when enough frames exist for it to be meaningful.
type callerAudioLevels struct {
	hasFrames     bool
	hasSpeech     bool
	speechLevelDb float64
	speechMs      int
	hasNoise      bool
	noiseFloorDb  float64
	noiseMs       int
}

// levels returns the call's caller speech level (energy-weighted RMS of voiced
// frames) and noise floor (median RMS of non-voiced frames), both in dBFS.
func (m *callerAudioMeter) levels() callerAudioLevels {
	out := callerAudioLevels{
		hasFrames: m.speechFrames+m.noiseFrames > 0,
		speechMs:  int(m.speechFrames) * frameDurationMs,
		noiseMs:   int(m.noiseFrames) * frameDurationMs,
	}
	if m.speechFrames >= callerAudioMinSpeechFrames {
		out.hasSpeech = true
		out.speechLevelDb = levelDbFromMeanSquare(
			float64(m.speechEnergy) / float64(m.speechFrames))
	}
	if m.noiseFrames >= callerAudioMinNoiseFrames {
		out.hasNoise = true
		target := (m.noiseFrames + 1) / 2
		var seen int64
		for bin, count := range m.noiseHist {
			seen += count
			if seen >= target {
				out.noiseFloorDb = -(float64(bin) + 0.5) / 2
				break
			}
		}
	}
	return out
}

func levelDbFromMeanSquare(meanSquare float64) float64 {
	return 10 * math.Log10(math.Max(meanSquare, 1)/(32768.0*32768.0))
}

func roundDb(value float64) float64 { return math.Round(value*10) / 10 }

// logCallerAudioLevels writes the call's caller audio measurement as one
// structured log line for the call-chain importer. Calls with no caller media
// write nothing; a level with too few samples is omitted.
func (s *Session) logCallerAudioLevels() {
	levels := s.callerAudio.levels()
	if !levels.hasFrames {
		return
	}
	args := []any{
		"callerSpeechMs", levels.speechMs,
		"callerNoiseMs", levels.noiseMs,
	}
	if levels.hasSpeech {
		args = append(args, "callerSpeechLevelDb", roundDb(levels.speechLevelDb))
	}
	if levels.hasNoise {
		args = append(args, "callerNoiseFloorDb", roundDb(levels.noiseFloorDb))
	}
	s.log.Info("caller audio level", args...)
}
