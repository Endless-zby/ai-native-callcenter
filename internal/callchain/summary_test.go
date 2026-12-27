// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func testCallID() uuid.UUID {
	return uuid.MustParse(parserTestCallID)
}

func testCDR(callID uuid.UUID, started time.Time, botSec, queueWaitSec int) *CDR {
	return &CDR{
		CallID: callID, StartedAt: started, AnsweredAt: started,
		EndedAt:  started.Add(time.Duration(botSec+queueWaitSec+5) * time.Second),
		CallType: "INBOUND", FromNumber: "2123", ToNumber: "8003", DID: "8003",
		Status: "ANSWERED", HangupCause: "NORMAL_CLEARING",
		BotSec: botSec, QueueWaitSec: queueWaitSec, TotalSec: botSec + queueWaitSec + 5,
	}
}

func testEvent(code, stage string, at time.Time, attrs map[string]any) Event {
	return Event{
		CallID: testCallID(), Key: code + "@" + at.Format(time.RFC3339Nano),
		OccurredAt: at, Code: code, Stage: stage, Source: "AICC", Attributes: attrs,
	}
}

func TestBuildSummaryDiagnosesOpeningBeforeMediaAndKeepsBackofficeSeparate(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 5, 53, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 30, 0)
	events := []Event{
		testEvent(EventOpeningBeforeMedia, StageMedia, base.Add(1346*time.Millisecond),
			map[string]any{"answerToFirstAudioMs": 1346}),
		testEvent(EventFirstMedia, StageMedia, base.Add(7204*time.Millisecond),
			map[string]any{"answerToFirstMediaMs": 7204}),
		testEvent(EventProviderNoResponse, StageAI, base.Add(10*time.Second),
			map[string]any{"waitedMs": 3000}),
		testEvent(EventCallerLegEnded, StageHangup, base.Add(30*time.Second), nil),
		testEvent(EventRClawSync, StagePostCall, base.Add(31*time.Second),
			map[string]any{"result": "UNKNOWN", "reason": "HTTP 500", "callbackCount": 1}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != CodeMediaNoInboundBeforeOpening {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeMediaNoInboundBeforeOpening)
	}
	if summary.PrimaryProblemDomain != DomainMediaPath {
		t.Fatalf("primary domain = %q, want %q", summary.PrimaryProblemDomain, DomainMediaPath)
	}
	if summary.Verdict != VerdictDegraded {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictDegraded)
	}
	if summary.Outcome != OutcomeAIHandled {
		t.Fatalf("outcome = %q, want %q", summary.Outcome, OutcomeAIHandled)
	}
	if summary.HangupParty != HangupCaller {
		t.Fatalf("hangup party = %q, want %q", summary.HangupParty, HangupCaller)
	}
	if summary.SlowestStage != SlowestFirstMedia || summary.SlowestMs != 7204 {
		t.Fatalf("slowest stage = %s/%d, want %s/7204", summary.SlowestStage, summary.SlowestMs, SlowestFirstMedia)
	}
	if summary.FirstMediaMs == nil || *summary.FirstMediaMs != 7204 {
		t.Fatalf("firstMediaMs = %v, want 7204", summary.FirstMediaMs)
	}
	if summary.OpeningAudioMs == nil || *summary.OpeningAudioMs != 1346 {
		t.Fatalf("openingAudioMs = %v, want 1346", summary.OpeningAudioMs)
	}
	if !summary.HasUserImpact || !summary.HasBackofficeImpact {
		t.Fatalf("impact flags = user:%v backoffice:%v, want both true", summary.HasUserImpact, summary.HasBackofficeImpact)
	}
	if summary.WarnCount != 2 || summary.ErrorCount != 2 {
		t.Fatalf("severity counts = warn:%d error:%d, want 2/2", summary.WarnCount, summary.ErrorCount)
	}
	if !hasAnomaly(anomalies, CodeMediaFirstMediaDelay) || !hasAnomaly(anomalies, CodeAIProviderNoResponse) ||
		!hasAnomaly(anomalies, CodeRClawSyncFailed) {
		t.Fatalf("anomalies = %v, want media, provider and RClaw codes", anomalyCodes(anomalies))
	}
}

func TestBuildSummaryTreatsAnUpstreamSIPFailureAsOutage(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 0, 49, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 60, 0)
	events := []Event{
		testEvent(EventPartyStateChanged, StageHangup, base.Add(60*time.Second),
			map[string]any{"state": "RELEASED", "cause": "NORMAL_TEMPORARY_FAILURE", "sipStatus": 503}),
		testEvent(EventCallerLegEnded, StageHangup, base.Add(60*time.Second), nil),
	}
	summary, _ := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != CodeSIPUpstreamFailure {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeSIPUpstreamFailure)
	}
	if summary.Verdict != VerdictNoService || summary.Outcome != OutcomeFailed {
		t.Fatalf("verdict/outcome = %s/%s, want %s/%s", summary.Verdict, summary.Outcome, VerdictNoService, OutcomeFailed)
	}
	if summary.HangupParty != HangupUpstream {
		t.Fatalf("hangup party = %q, want %q", summary.HangupParty, HangupUpstream)
	}
	if summary.HangupCause != "NORMAL_TEMPORARY_FAILURE" {
		t.Fatalf("hangup cause = %q, want NORMAL_TEMPORARY_FAILURE", summary.HangupCause)
	}
	if summary.HangupSIPStatus != 503 {
		t.Fatalf("hangup SIP status = %d, want 503", summary.HangupSIPStatus)
	}
}

func TestBuildSummarySeparatesMediaNeverStarted(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 0, 49, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		events []Event
	}{
		{
			name: "new event",
			events: []Event{
				testEvent(EventOpeningBeforeMedia, StageMedia, base.Add(2*time.Second),
					map[string]any{"answerToFirstAudioMs": 100}),
				testEvent(EventMediaNeverStarted, StageMedia, base.Add(30*time.Second),
					map[string]any{"waitedMs": 30000}),
			},
		},
		{
			name: "legacy generic warning",
			events: []Event{
				testEvent(EventAICWarning, StageMedia, base.Add(30*time.Second),
					map[string]any{"message": "media never started"}),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cdr := testCDR(testCallID(), base, 60, 0)
			summary, anomalies := BuildSummary(testCallID(), tc.events, cdr, nil)
			if summary.PrimaryIssueCode != CodeMediaNeverStarted {
				t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeMediaNeverStarted)
			}
			if summary.Verdict != VerdictNoService {
				t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictNoService)
			}
			if !hasAnomaly(anomalies, CodeMediaNeverStarted) || hasAnomaly(anomalies, CodeUnclassifiedWarning) {
				t.Fatalf("anomalies = %v, want the dedicated media error and no generic warning",
					anomalyCodes(anomalies))
			}
		})
	}
}

func TestBuildSummaryMarksARefusedTransferAsAnExperienceProblem(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 0, 49, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 10, 0)
	events := []Event{
		testEvent(EventTransferFailed, StageQueue, base.Add(10*time.Second),
			map[string]any{"message": "transfer refused: the queue is disabled"}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != CodeTransferFailed {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeTransferFailed)
	}
	if summary.Verdict != VerdictDegraded {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictDegraded)
	}
	if summary.Outcome != OutcomeTransferMissed {
		t.Fatalf("outcome = %q, want %q", summary.Outcome, OutcomeTransferMissed)
	}
	if !summary.TransferAttempted || !hasAnomaly(anomalies, CodeTransferFailed) {
		t.Fatalf("transfer attempt/anomalies = %v / %v", summary.TransferAttempted, anomalyCodes(anomalies))
	}
}

func TestABridgedCallKeepsTheSwitchCauseAsAnObservation(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 0, 49, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 30, 0)
	queueEvents := []QueueEvent{
		{OccurredAt: base.Add(5 * time.Second), QueueID: uuid.New(), Event: "JOINED"},
		{OccurredAt: base.Add(10 * time.Second), QueueID: uuid.New(), Event: "OFFERED"},
		{OccurredAt: base.Add(15 * time.Second), QueueID: uuid.New(), Event: "BRIDGED"},
	}
	events := []Event{
		testEvent(EventPartyStateChanged, StageHangup, base.Add(30*time.Second),
			map[string]any{
				"state": "RELEASED", "cause": "NORMAL_TEMPORARY_FAILURE", "sipStatus": 503,
			}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, queueEvents)
	if summary.PrimaryIssueCode != "" || summary.Verdict != VerdictNormal {
		t.Fatalf("primary/verdict = %q/%s, want no primary and %s", summary.PrimaryIssueCode, summary.Verdict, VerdictNormal)
	}
	if summary.HangupSIPStatus != 503 {
		t.Fatalf("hangup SIP status = %d, want 503", summary.HangupSIPStatus)
	}
	if !hasAnomaly(anomalies, CodeSIPUpstreamRelease) || hasAnomaly(anomalies, CodeSIPUpstreamFailure) {
		t.Fatalf("anomalies = %v, want only the switch release observation", anomalyCodes(anomalies))
	}
}

func TestBuildSummaryCallsAnUnansweredQueueTransferAnOutage(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 0, 49, 0, time.UTC)
	callID := testCallID()
	cdr := testCDR(callID, base, 15, 77)
	queueEvents := []QueueEvent{
		{OccurredAt: base.Add(15 * time.Second), QueueID: uuid.New(), Event: "JOINED"},
		{OccurredAt: base.Add(92 * time.Second), QueueID: uuid.New(), Event: "ABANDONED", WaitMs: 77000},
	}
	events := []Event{
		testEvent(EventTransferToQueue, StageQueue, base.Add(15*time.Second),
			map[string]any{"queue": "gsdjdHotel"}),
		testEvent(EventPartyStateChanged, StageHangup, base.Add(92*time.Second),
			map[string]any{
				"state": "RELEASED", "cause": "NORMAL_TEMPORARY_FAILURE", "sipStatus": 503,
			}),
	}
	summary, anomalies := BuildSummary(callID, events, cdr, queueEvents)
	if summary.PrimaryIssueCode != CodeQueueNoOffer {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeQueueNoOffer)
	}
	if summary.Verdict != VerdictNoService || summary.Outcome != OutcomeTransferMissed {
		t.Fatalf("verdict/outcome = %s/%s, want %s/%s", summary.Verdict, summary.Outcome, VerdictNoService, OutcomeTransferMissed)
	}
	if summary.HangupParty != HangupCaller {
		t.Fatalf("hangup party = %q, want %q", summary.HangupParty, HangupCaller)
	}
	if !summary.TransferAttempted || summary.HumanAnswered {
		t.Fatalf("transfer/human = %v/%v, want true/false", summary.TransferAttempted, summary.HumanAnswered)
	}
	if summary.QueueWaitSec != 77 {
		t.Fatalf("queue wait = %d, want 77", summary.QueueWaitSec)
	}
	if !hasAnomaly(anomalies, CodeQueueWaitLong) {
		t.Fatalf("anomalies = %v, want the long-wait observation too", anomalyCodes(anomalies))
	}
	if !hasAnomaly(anomalies, CodeSIPUpstreamRelease) {
		t.Fatalf("anomalies = %v, want the switch release observation", anomalyCodes(anomalies))
	}
	for _, anomaly := range anomalies {
		if anomaly.Code == CodeSIPUpstreamRelease && anomaly.Severity != SeverityError {
			t.Fatalf("SIP release severity = %s, want %s", anomaly.Severity, SeverityError)
		}
	}
	if hasAnomaly(anomalies, CodeSIPUpstreamFailure) {
		t.Fatalf("anomalies = %v, a queue abandonment must stay the primary issue", anomalyCodes(anomalies))
	}
	if summary.HangupSIPStatus != 503 {
		t.Fatalf("hangup SIP status = %d, want 503", summary.HangupSIPStatus)
	}
}

func TestBuildSummaryCountsAnAnswerAfterAQueueTimeoutAsHumanAnswered(t *testing.T) {
	base := time.Date(2026, 12, 24, 10, 46, 14, 0, time.UTC)
	callID := testCallID()
	cdr := testCDR(callID, base, 21, 1)
	queueEvents := []QueueEvent{
		{OccurredAt: base.Add(21 * time.Second), QueueID: uuid.New(), Event: "JOINED"},
		{OccurredAt: base.Add(22 * time.Second), QueueID: uuid.New(), Event: "ABANDONED", WaitMs: 1000},
	}
	invited := testEvent(EventCallInvited, StageCall, base, map[string]any{"ani": "2123", "did": "8003"})
	invited.ChannelID = "caller-chan"
	overflow := testEvent(EventPartyStateChanged, StageCall, base.Add(25*time.Second),
		map[string]any{"state": "TALKING", "fromState": "RINGING", "trigger": "ANSWER"})
	overflow.ChannelID = "overflow-chan"
	callerReleased := testEvent(EventPartyStateChanged, StageHangup, base.Add(180*time.Second),
		map[string]any{"state": "RELEASED", "fromState": "TALKING", "trigger": "RELEASE"})
	callerReleased.ChannelID = "caller-chan"
	summary, anomalies := BuildSummary(callID, []Event{invited, overflow, callerReleased}, cdr, queueEvents)
	if !summary.HumanAnswered || summary.HumanAnsweredAt == nil ||
		!summary.HumanAnsweredAt.Equal(base.Add(25*time.Second)) {
		t.Fatalf("human answered = %v at %v, want true at %v",
			summary.HumanAnswered, summary.HumanAnsweredAt, base.Add(25*time.Second))
	}
	if summary.Outcome != OutcomeHumanAnswered {
		t.Fatalf("outcome = %q, want %q", summary.Outcome, OutcomeHumanAnswered)
	}
	if hasAnomaly(anomalies, CodeQueueNoOffer) {
		t.Fatalf("anomalies = %v, an answered overflow must not be a queue no-offer",
			anomalyCodes(anomalies))
	}
}

func TestBuildSummaryDoesNotCallAnAnswerAfterTheCallerLeftAHumanAnswer(t *testing.T) {
	base := time.Date(2026, 12, 24, 10, 46, 14, 0, time.UTC)
	callID := testCallID()
	cdr := testCDR(callID, base, 21, 1)
	queueEvents := []QueueEvent{
		{OccurredAt: base.Add(21 * time.Second), QueueID: uuid.New(), Event: "JOINED"},
		{OccurredAt: base.Add(22 * time.Second), QueueID: uuid.New(), Event: "ABANDONED", WaitMs: 1000},
	}
	invited := testEvent(EventCallInvited, StageCall, base, map[string]any{"ani": "2123", "did": "8003"})
	invited.ChannelID = "caller-chan"
	callerReleased := testEvent(EventPartyStateChanged, StageHangup, base.Add(23*time.Second),
		map[string]any{"state": "RELEASED", "fromState": "TALKING", "trigger": "RELEASE"})
	callerReleased.ChannelID = "caller-chan"
	overflow := testEvent(EventPartyStateChanged, StageCall, base.Add(25*time.Second),
		map[string]any{"state": "TALKING", "fromState": "RINGING", "trigger": "ANSWER"})
	overflow.ChannelID = "overflow-chan"
	summary, anomalies := BuildSummary(callID, []Event{invited, callerReleased, overflow}, cdr, queueEvents)
	if summary.HumanAnswered {
		t.Fatal("human answered = true after the caller had already left")
	}
	if summary.PrimaryIssueCode != CodeQueueNoOffer || !hasAnomaly(anomalies, CodeQueueNoOffer) {
		t.Fatalf("primary/anomalies = %q/%v, want %s", summary.PrimaryIssueCode,
			anomalyCodes(anomalies), CodeQueueNoOffer)
	}
}

func TestBuildSummaryAttributesAHumanAnsweredHangupFromTheReleaseSide(t *testing.T) {
	base := time.Date(2026, 12, 25, 3, 1, 42, 0, time.UTC)
	for _, tc := range []struct {
		name          string
		callerEndedBy string
		agentEndedBy  string
		want          string
	}{
		{name: "the answering side hangs up", callerEndedBy: "PLATFORM", agentEndedBy: "PEER", want: HangupAgent},
		{name: "the caller hangs up", callerEndedBy: "PEER", agentEndedBy: "PLATFORM", want: HangupCaller},
		{name: "the platform tears both sides down", callerEndedBy: "PLATFORM", agentEndedBy: "PLATFORM", want: HangupUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			callID := testCallID()
			cdr := testCDR(callID, base, 12, 1)
			queueEvents := []QueueEvent{
				{OccurredAt: base.Add(12 * time.Second), QueueID: uuid.New(), Event: "JOINED"},
				{OccurredAt: base.Add(13 * time.Second), QueueID: uuid.New(), Event: "LEFT", WaitMs: 1000},
			}
			invited := testEvent(EventCallInvited, StageCall, base,
				map[string]any{"ani": "2123", "did": "8003"})
			invited.ChannelID = "caller-chan"
			answered := testEvent(EventPartyStateChanged, StageCall, base.Add(15*time.Second),
				map[string]any{"state": "TALKING", "fromState": "RINGING", "trigger": "ANSWER"})
			answered.ChannelID = "agent-chan"
			agentReleased := testEvent(EventPartyStateChanged, StageHangup, base.Add(20*time.Second),
				map[string]any{
					"state": "RELEASED", "fromState": "TALKING", "trigger": "RELEASE",
					"cause": "NORMAL_CLEARING", "endedBy": tc.agentEndedBy, "sipStatus": 200,
				})
			agentReleased.ChannelID = "agent-chan"
			callerReleased := testEvent(EventPartyStateChanged, StageHangup, base.Add(20*time.Second+20*time.Millisecond),
				map[string]any{
					"state": "RELEASED", "fromState": "TALKING", "trigger": "RELEASE",
					"cause": "NORMAL_CLEARING", "endedBy": tc.callerEndedBy,
				})
			callerReleased.ChannelID = "caller-chan"
			summary, _ := BuildSummary(callID,
				[]Event{invited, answered, agentReleased, callerReleased}, cdr, queueEvents)
			if !summary.HumanAnswered {
				t.Fatal("human answered = false, want true")
			}
			if summary.HangupParty != tc.want {
				t.Fatalf("hangup party = %q, want %q", summary.HangupParty, tc.want)
			}
		})
	}
}

func TestBuildSummaryAggregatesDroppedModelAudio(t *testing.T) {
	base := time.Date(2026, 12, 22, 6, 20, 14, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 300, 0)
	events := []Event{
		testEvent(EventModelAudioDropped, StageMedia, base, nil),
		testEvent(EventModelAudioDropped, StageMedia, base.Add(time.Second), nil),
		testEvent(EventModelAudioDropped, StageMedia, base.Add(2*time.Second), nil),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != CodeModelAudioDropped {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeModelAudioDropped)
	}
	if summary.Verdict != VerdictDegraded {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictDegraded)
	}
	count := 0
	for _, anomaly := range anomalies {
		if anomaly.Code == CodeModelAudioDropped {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("dropped-model-audio anomalies = %d, want one aggregated row; codes = %v",
			count, anomalyCodes(anomalies))
	}
}

func TestBuildSummaryNamesALegacyModelStartFailureAsATPMFailure(t *testing.T) {
	base := time.Date(2026, 12, 21, 7, 43, 56, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 0, 9)
	events := []Event{
		testEvent(EventAICError, StageCall, base,
			map[string]any{"message": "ai call could not run"}),
	}
	summary, _ := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != CodeAIModelTPMLimit {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeAIModelTPMLimit)
	}
	if summary.Verdict != VerdictNoService {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictNoService)
	}
}

func TestBuildSummaryKeepsANonQuotaModelStartFailureUnclassified(t *testing.T) {
	base := time.Date(2026, 12, 21, 7, 43, 56, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 0, 9)
	events := []Event{
		testEvent(EventAICError, StageCall, base, map[string]any{
			"message": "ai call could not run",
			"error":   "dial tcp: lookup dashscope.aliyuncs.com: i/o timeout",
		}),
	}
	summary, _ := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != CodeUnclassifiedError {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeUnclassifiedError)
	}
}

func TestBuildSummaryDoesNotFlagTheRepeatedSilenceClosing(t *testing.T) {
	base := time.Date(2026, 12, 26, 4, 12, 34, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 71, 0)
	events := []Event{
		testEvent(EventFirstMedia, StageMedia, base, map[string]any{"answerToFirstMediaMs": 160}),
		testEvent(EventDeadAir, StageAI, base.Add(54*time.Second), nil),
		// Summaries rebuilt from logs stored before the named event still carry
		// the generic warning; neither form may become an anomaly.
		testEvent(EventAICWarning, StageCall, base.Add(66*time.Second),
			map[string]any{"message": silenceClosingMessage}),
		testEvent(EventSilenceClosing, StageHangup, base.Add(66*time.Second), nil),
		testEvent(EventAIBYESSent, StageHangup, base.Add(71*time.Second), nil),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if len(anomalies) != 0 || summary.AbnormalCount != 0 || summary.WarnCount != 0 {
		t.Fatalf("anomalies = %+v (counts %d/%d), want none",
			anomalies, summary.AbnormalCount, summary.WarnCount)
	}
	if summary.Verdict != VerdictNormal {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictNormal)
	}
}

func TestBuildSummaryNamesQwenThrottlingAsTPM(t *testing.T) {
	base := time.Date(2026, 12, 25, 4, 6, 34, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 0, 1)
	events := []Event{
		testEvent(EventAICError, StageCall, base, map[string]any{
			"message": "ai call could not run",
			"error":   "aicall: start model: session rejected: websocket: close 1007 (invalid payload data): Too many requests. Your requests are being throttled due to system capacity limits. Please try again later.",
		}),
	}
	summary, _ := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != CodeAIModelTPMLimit {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeAIModelTPMLimit)
	}
	if summary.Verdict != VerdictNoService {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictNoService)
	}
}

func TestBuildSummaryKeepsOneTPMAnomalyForTheQuotaWarningAndError(t *testing.T) {
	base := time.Date(2026, 12, 25, 4, 6, 34, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 0, 1)
	warning := "provider refused the session: its quota is spent; campaign admission holds for a minute"
	detail := "Too many requests. Your requests are being throttled due to system capacity limits. Please try again later."
	events := []Event{
		testEvent(EventAICWarning, StageCall, base, map[string]any{
			"message": warning,
			"error":   "session rejected: websocket: close 1007: " + detail,
		}),
		testEvent(EventAICError, StageCall, base.Add(time.Millisecond), map[string]any{
			"message": "ai call could not run",
			"error":   "aicall: start model: session rejected: websocket: close 1007: " + detail,
		}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != CodeAIModelTPMLimit {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeAIModelTPMLimit)
	}
	count := 0
	for _, anomaly := range anomalies {
		if anomaly.Code == CodeAIModelTPMLimit {
			count++
		}
		if anomaly.Code == CodeUnclassifiedWarning || anomaly.Code == CodeUnclassifiedError {
			t.Fatalf("unexpected unclassified anomaly: %s", anomaly.Code)
		}
	}
	if count != 1 {
		t.Fatalf("TPM anomalies = %d, want one; codes = %v", count, anomalyCodes(anomalies))
	}
	if !strings.Contains(summary.PrimaryIssueText, "aicall: start model") {
		t.Fatalf("primary issue text = %q, want the error record's evidence", summary.PrimaryIssueText)
	}
}

func TestBuildSummaryAggregatesRestartInterruptions(t *testing.T) {
	base := time.Date(2026, 12, 21, 8, 37, 44, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 0, 17)
	events := []Event{
		testEvent(EventServiceRestartCall, StageCall, base,
			map[string]any{"error": "uuid_setvar: esl link down"}),
		testEvent(EventServiceRestartCall, StageCall, base.Add(300*time.Millisecond),
			map[string]any{"error": "uuid_setvar: esl link down"}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != CodeServiceRestartCallInterrupted {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode,
			CodeServiceRestartCallInterrupted)
	}
	if summary.Verdict != VerdictNoService {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictNoService)
	}
	count := 0
	for _, anomaly := range anomalies {
		if anomaly.Code == CodeServiceRestartCallInterrupted {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("restart anomalies = %d, want one aggregated row; codes = %v",
			count, anomalyCodes(anomalies))
	}
}

func TestBuildSummaryDoesNotRaiseACallVerdictForABackofficeFailure(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 0, 49, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 20, 0)
	events := []Event{
		testEvent(EventRClawSync, StagePostCall, base.Add(1*time.Minute),
			map[string]any{"result": "UNKNOWN", "reason": "HTTP 500", "httpStatus": 500}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != CodeRClawSyncFailed {
		t.Fatalf("primary issue = %q, want %q", summary.PrimaryIssueCode, CodeRClawSyncFailed)
	}
	if summary.Verdict != VerdictBackofficeOnly {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictBackofficeOnly)
	}
	if summary.HasUserImpact || !summary.HasBackofficeImpact {
		t.Fatalf("impact flags = user:%v backoffice:%v, want false/true", summary.HasUserImpact, summary.HasBackofficeImpact)
	}
	if summary.Outcome != OutcomeAIHandled {
		t.Fatalf("outcome = %q, want %q", summary.Outcome, OutcomeAIHandled)
	}
	if len(anomalies) != 1 {
		t.Fatalf("anomaly count = %d, want 1", len(anomalies))
	}
}

func TestBuildSummaryTreatsAnHTTP200RClawSyncAsSuccessful(t *testing.T) {
	base := time.Date(2026, 12, 25, 5, 54, 59, 0, time.UTC)
	cdr := testCDR(testCallID(), base.Add(-5*time.Minute), 20, 0)
	events := []Event{
		testEvent(EventRClawSync, StagePostCall, base,
			map[string]any{
				"result": "UNKNOWN", "reason": "READ_RESPONSE", "httpStatus": 200,
				"workOrderCount": 2, "taskIdCount": 0,
			}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if summary.PrimaryIssueCode != "" || summary.Verdict != VerdictNormal {
		t.Fatalf("primary/verdict = %q/%s, want empty/%s",
			summary.PrimaryIssueCode, summary.Verdict, VerdictNormal)
	}
	if len(anomalies) != 0 {
		t.Fatalf("anomalies = %v, want none", anomalyCodes(anomalies))
	}
}

func TestBuildSummaryUsesTheOpeningTurnOnlyAsTheBaselineForTheFirstReply(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 6, 0, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 10, 0)
	events := []Event{
		testEvent(EventModelResponseStarted, StageAI, base.Add(1*time.Second), map[string]any{"turn": 1}),
		testEvent(EventCallerTranscript, StageAI, base.Add(5*time.Second), map[string]any{"textLength": 2}),
		testEvent(EventModelResponseStarted, StageAI, base.Add(6*time.Second), map[string]any{"turn": 2}),
		testEvent(EventTurnLatency, StageAI, base.Add(6400*time.Millisecond), map[string]any{"totalMs": 2500}),
	}
	summary, _ := BuildSummary(testCallID(), events, cdr, nil)
	if summary.FirstModelResponseAt == nil || !summary.FirstModelResponseAt.Equal(base.Add(6*time.Second)) {
		t.Fatalf("firstModelResponseAt = %v, want %v", summary.FirstModelResponseAt, base.Add(6*time.Second))
	}
	if summary.FirstModelReplyAt == nil || !summary.FirstModelReplyAt.Equal(base.Add(6400*time.Millisecond)) {
		t.Fatalf("firstModelReplyAt = %v, want %v", summary.FirstModelReplyAt, base.Add(6400*time.Millisecond))
	}
	if summary.FirstModelReplyMs == nil || *summary.FirstModelReplyMs != 2500 {
		t.Fatalf("firstModelReplyMs = %v, want 2500", summary.FirstModelReplyMs)
	}
}

func TestBuildSummaryDistinguishesCDROnlyDataFromANormalCall(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 6, 0, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 10, 0)
	summary, anomalies := BuildSummary(testCallID(), nil, cdr, nil)
	if summary.Verdict != VerdictDataIncomplete || summary.DataQuality != DataQualityCDROnly {
		t.Fatalf("verdict/quality = %s/%s, want %s/%s", summary.Verdict, summary.DataQuality, VerdictDataIncomplete, DataQualityCDROnly)
	}
	if len(anomalies) != 0 {
		t.Fatalf("anomalies = %v, want none", anomalyCodes(anomalies))
	}
}

func TestBuildSummaryIgnoresCallbackMessageValidationFailure(t *testing.T) {
	base := time.Date(2026, 12, 26, 4, 53, 44, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 10, 0)
	events := []Event{
		testEvent(EventCallInvited, StageCall, base, nil),
		testEvent(EventCallbackReconcile, StagePostCall, base.Add(9*time.Second),
			map[string]any{"error": `callback message contains unsupported number "88888"`, "attempt": 1}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if len(anomalies) != 0 {
		t.Fatalf("anomalies = %v, want none", anomalyCodes(anomalies))
	}
	if summary.Verdict != VerdictNormal || summary.PrimaryIssueCode != "" {
		t.Fatalf("verdict/primary = %s/%q, want %s/empty",
			summary.Verdict, summary.PrimaryIssueCode, VerdictNormal)
	}
	if summary.EventCount != 1 {
		t.Fatalf("event count = %d, want 1 (validation failure excluded)", summary.EventCount)
	}
	stale := Anomaly{Code: CodeCallbackReconcileFailed,
		Evidence: map[string]any{"error": `callback message contains unsupported number "88888"`}}
	if !IsIgnoredAnomaly(stale) {
		t.Fatal("stale callback validation anomaly was not ignored")
	}
}

func TestBuildSummaryKeepsATextModelCallbackFailure(t *testing.T) {
	base := time.Date(2026, 12, 26, 4, 53, 44, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 10, 0)
	events := []Event{
		testEvent(EventCallInvited, StageCall, base, nil),
		testEvent(EventCallbackReconcile, StagePostCall, base.Add(9*time.Second),
			map[string]any{"error": "text model: context deadline exceeded", "attempt": 1}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if !hasAnomaly(anomalies, CodeCallbackReconcileFailed) {
		t.Fatalf("anomalies = %v, want %s", anomalyCodes(anomalies), CodeCallbackReconcileFailed)
	}
	if summary.Verdict != VerdictBackofficeOnly {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictBackofficeOnly)
	}
}

func TestBuildSummaryLeavesAHealthyCallNormal(t *testing.T) {
	base := time.Date(2026, 12, 23, 9, 6, 0, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 10, 0)
	events := []Event{testEvent(EventCallInvited, StageCall, base, nil)}
	summary, _ := BuildSummary(testCallID(), events, cdr, nil)
	if summary.Verdict != VerdictNormal {
		t.Fatalf("verdict = %q, want %q", summary.Verdict, VerdictNormal)
	}
	if summary.PrimaryIssueCode != "" {
		t.Fatalf("primary issue = %q, want empty", summary.PrimaryIssueCode)
	}
}

func TestBuildSummaryMarksPostCallWarningsAndErrorsAsPostCall(t *testing.T) {
	base := time.Date(2026, 12, 26, 7, 0, 0, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 30, 0)
	events := []Event{
		testEvent(EventAICWarning, StageCall, base.Add(10*time.Second),
			map[string]any{"message": "media went dead", "level": "WARN"}),
		testEvent(EventAICWarning, StageCall, base.Add(40*time.Second),
			map[string]any{"message": "removed explicitly refused callback requests", "level": "WARN"}),
		testEvent(EventAICError, StageCall, base.Add(41*time.Second),
			map[string]any{"message": "post-call transcription: failed", "level": "ERROR"}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	for _, code := range []string{CodePostCallWarning, CodePostCallError} {
		var found *Anomaly
		for i := range anomalies {
			if anomalies[i].Code == code {
				found = &anomalies[i]
				break
			}
		}
		if found == nil {
			t.Fatalf("anomalies = %v, want %s", anomalyCodes(anomalies), code)
		}
		if found.Category != "POST_CALL" || found.Stage != StagePostCall ||
			found.UserImpact != ImpactBackoffice {
			t.Fatalf("anomaly %s = category %q stage %q impact %q, want POST_CALL/POST_CALL/%s",
				code, found.Category, found.Stage, found.UserImpact, ImpactBackoffice)
		}
	}
	if !hasAnomaly(anomalies, CodeUnclassifiedWarning) {
		t.Fatalf("call-phase warning was lost; codes = %v", anomalyCodes(anomalies))
	}
	if summary.PrimaryIssueCode != CodePostCallError || summary.PrimaryProblemStage != StagePostCall ||
		summary.PrimaryProblemDomain != DomainPostCall {
		t.Fatalf("primary = %q/%q/%q, want %s/%s/%s",
			summary.PrimaryIssueCode, summary.PrimaryProblemStage, summary.PrimaryProblemDomain,
			CodePostCallError, StagePostCall, DomainPostCall)
	}
	if summary.Verdict != VerdictBackofficeOnly || summary.HasUserImpact || !summary.HasBackofficeImpact {
		t.Fatalf("verdict/impact = %s user:%v backoffice:%v, want %s/false/true",
			summary.Verdict, summary.HasUserImpact, summary.HasBackofficeImpact, VerdictBackofficeOnly)
	}
}

func TestBuildSummaryKeepsPostCallWarningsOutOfUserImpact(t *testing.T) {
	base := time.Date(2026, 12, 26, 7, 0, 0, 0, time.UTC)
	cdr := testCDR(testCallID(), base, 30, 0)
	events := []Event{
		testEvent(EventAICWarning, StageCall, base.Add(40*time.Second),
			map[string]any{"message": "removed explicitly refused callback requests", "level": "WARN"}),
	}
	summary, anomalies := BuildSummary(testCallID(), events, cdr, nil)
	if !hasAnomaly(anomalies, CodePostCallWarning) {
		t.Fatalf("anomalies = %v, want %s", anomalyCodes(anomalies), CodePostCallWarning)
	}
	if summary.PrimaryIssueCode != CodePostCallWarning ||
		summary.PrimaryProblemDomain != DomainPostCall ||
		summary.Verdict != VerdictBackofficeOnly ||
		summary.HasUserImpact || !summary.HasBackofficeImpact {
		t.Fatalf("summary = primary %q domain %q verdict %s user:%v backoffice:%v",
			summary.PrimaryIssueCode, summary.PrimaryProblemDomain, summary.Verdict,
			summary.HasUserImpact, summary.HasBackofficeImpact)
	}
}

func hasAnomaly(anomalies []Anomaly, code string) bool {
	for _, anomaly := range anomalies {
		if anomaly.Code == code {
			return true
		}
	}
	return false
}

func anomalyCodes(anomalies []Anomaly) []string {
	out := make([]string, 0, len(anomalies))
	for _, anomaly := range anomalies {
		out = append(out, anomaly.Code)
	}
	return out
}
