// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"math"
	"testing"
	"time"
)

func TestParseLogLineMapsCallerAudioLevel(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 20, logLine(t,
		`"level":"INFO","msg":"caller audio level","callId":"`+parserTestCallID+
			`","callerSpeechLevelDb":-36.2,"callerNoiseFloorDb":-58.5,"callerSpeechMs":2000,"callerNoiseMs":4000`))
	if !ok {
		t.Fatal("caller audio level was dropped")
	}
	if event.Code != EventCallerAudioLevel || event.Stage != StageMedia {
		t.Fatalf("event = %s/%s, want %s/%s", event.Code, event.Stage, EventCallerAudioLevel, StageMedia)
	}
	if event.SourceRole != "CALLER" || event.TargetRole != "AI_UAS" || event.Transport != "RTP" {
		t.Fatalf("direction = %s -> %s over %s, want CALLER -> AI_UAS over RTP",
			event.SourceRole, event.TargetRole, event.Transport)
	}
	if got, ok := attrFloat(event, "callerSpeechLevelDb"); !ok || math.Abs(got-(-36.2)) > 1e-9 {
		t.Fatalf("callerSpeechLevelDb = %v (ok=%v), want -36.2", got, ok)
	}
	if got, ok := attrFloat(event, "callerNoiseFloorDb"); !ok || math.Abs(got-(-58.5)) > 1e-9 {
		t.Fatalf("callerNoiseFloorDb = %v (ok=%v), want -58.5", got, ok)
	}
	if got := attrInt(event, "callerSpeechMs"); got != 2000 {
		t.Fatalf("callerSpeechMs = %d, want 2000", got)
	}
	if got := attrInt(event, "callerNoiseMs"); got != 4000 {
		t.Fatalf("callerNoiseMs = %d, want 4000", got)
	}
}

func TestBuildSummaryFlagsQuietCallerAndPersistentNoiseSeparately(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 5, 53, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 30, 0)
	events := []Event{
		testEvent(EventCallerAudioLevel, StageMedia, base.Add(30*time.Second), map[string]any{
			"callerSpeechLevelDb": -36.2, "callerNoiseFloorDb": -42.0,
			"callerSpeechMs": 2000, "callerNoiseMs": 4000,
		}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if summary.CallerSpeechLevelDb == nil || math.Abs(*summary.CallerSpeechLevelDb-(-36.2)) > 1e-9 {
		t.Fatalf("callerSpeechLevelDb = %v, want -36.2", summary.CallerSpeechLevelDb)
	}
	if summary.CallerNoiseFloorDb == nil || math.Abs(*summary.CallerNoiseFloorDb-(-42.0)) > 1e-9 {
		t.Fatalf("callerNoiseFloorDb = %v, want -42.0", summary.CallerNoiseFloorDb)
	}
	if !hasAnomaly(anomalies, CodeCallerAudioTooQuiet) {
		t.Fatalf("anomalies = %v, want %s", anomalyCodes(anomalies), CodeCallerAudioTooQuiet)
	}
	if !hasAnomaly(anomalies, CodeCallerNoiseFloorHigh) {
		t.Fatalf("anomalies = %v, want %s", anomalyCodes(anomalies), CodeCallerNoiseFloorHigh)
	}
	if summary.WarnCount != 2 || summary.ErrorCount != 0 {
		t.Fatalf("severity counts = warn:%d error:%d, want 2/0", summary.WarnCount, summary.ErrorCount)
	}
	if summary.Verdict != VerdictDegraded {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictDegraded)
	}
	if summary.PrimaryIssueCode != CodeCallerAudioTooQuiet && summary.PrimaryIssueCode != CodeCallerNoiseFloorHigh {
		t.Fatalf("primary issue = %q, want a caller audio issue", summary.PrimaryIssueCode)
	}
}

func TestBuildSummaryDoesNotFlagHealthyCallerAudio(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 5, 53, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 30, 0)
	events := []Event{
		testEvent(EventCallerAudioLevel, StageMedia, base.Add(30*time.Second), map[string]any{
			"callerSpeechLevelDb": -24.0, "callerNoiseFloorDb": -65.0,
			"callerSpeechMs": 2000, "callerNoiseMs": 4000,
		}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if len(anomalies) != 0 {
		t.Fatalf("anomalies = %v, want none", anomalyCodes(anomalies))
	}
	if summary.Verdict != VerdictNormal {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictNormal)
	}
}

func TestBuildSummaryFlagsNoiseAloneWithoutFlaggingSpeech(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 5, 53, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 30, 0)
	events := []Event{
		testEvent(EventCallerAudioLevel, StageMedia, base.Add(30*time.Second), map[string]any{
			"callerSpeechLevelDb": -22.0, "callerNoiseFloorDb": -44.0,
			"callerSpeechMs": 2000, "callerNoiseMs": 4000,
		}),
	}
	_, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if hasAnomaly(anomalies, CodeCallerAudioTooQuiet) {
		t.Fatalf("anomalies = %v, did not want %s", anomalyCodes(anomalies), CodeCallerAudioTooQuiet)
	}
	if !hasAnomaly(anomalies, CodeCallerNoiseFloorHigh) {
		t.Fatalf("anomalies = %v, want %s", anomalyCodes(anomalies), CodeCallerNoiseFloorHigh)
	}
}

func TestBuildSummaryToleratesSoftSpeechAndModerateLineNoise(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 5, 53, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 30, 0)
	events := []Event{
		testEvent(EventCallerAudioLevel, StageMedia, base.Add(30*time.Second), map[string]any{
			"callerSpeechLevelDb": -33.5, "callerNoiseFloorDb": -55.0,
			"callerSpeechMs": 2000, "callerNoiseMs": 4000,
		}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if len(anomalies) != 0 {
		t.Fatalf("anomalies = %v, want none", anomalyCodes(anomalies))
	}
	if summary.Verdict != VerdictNormal {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictNormal)
	}
}
