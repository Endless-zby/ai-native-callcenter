// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

const parserTestCallID = "01a2a226-5f52-7c67-ad4c-ebf34854396c"

func logLine(t *testing.T, fields string) []byte {
	t.Helper()
	now := time.Date(2026, 12, 23, 9, 5, 53, 100_000_000, time.UTC).Format(time.RFC3339Nano)
	return []byte(fmt.Sprintf(`{"time":%q,%s}`, now, fields))
}

func TestParseLogLineMapsFirstMedia(t *testing.T) {
	event, ok := ParseLogLine("aicc-20261223-080153.log", 7, logLine(t,
		`"level":"INFO","msg":"first media","callId":"`+parserTestCallID+`","answerToFirstMediaMs":7204`))
	if !ok {
		t.Fatal("first media was dropped")
	}
	if event.Code != EventFirstMedia || event.Stage != StageMedia {
		t.Fatalf("event = %s/%s, want %s/%s", event.Code, event.Stage, EventFirstMedia, StageMedia)
	}
	if event.SourceRole != "CALLER" || event.TargetRole != "AI_UAS" || event.Transport != "RTP" {
		t.Fatalf("direction = %s -> %s over %s, want CALLER -> AI_UAS over RTP", event.SourceRole, event.TargetRole, event.Transport)
	}
	if got := attrInt(event, "answerToFirstMediaMs"); got != 7204 {
		t.Fatalf("answerToFirstMediaMs = %d, want 7204", got)
	}
}

func TestParseLogLineMapsMediaNeverStarted(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 8, logLine(t,
		`"level":"WARN","msg":"media never started","callId":"`+parserTestCallID+
			`","waited":30000000000`))
	if !ok {
		t.Fatal("media never started was dropped")
	}
	if event.Code != EventMediaNeverStarted || event.Stage != StageMedia {
		t.Fatalf("event = %s/%s, want %s/%s", event.Code, event.Stage, EventMediaNeverStarted, StageMedia)
	}
	if event.SourceRole != "CALLER" || event.TargetRole != "AI_UAS" || event.Transport != "RTP" {
		t.Fatalf("direction = %s -> %s over %s, want CALLER -> AI_UAS over RTP",
			event.SourceRole, event.TargetRole, event.Transport)
	}
	if event.Status != "NO_AUDIO" {
		t.Fatalf("status = %q, want NO_AUDIO", event.Status)
	}
	if got := attrInt(event, "waitedMs"); got != 30000 {
		t.Fatalf("waitedMs = %d, want 30000", got)
	}
}

func TestParseLogLineMapsDroppedModelAudio(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 15, logLine(t,
		`"level":"WARN","msg":"dropped model audio: the send queue is full","callId":"`+
			parserTestCallID+`"`))
	if !ok {
		t.Fatal("dropped model audio was dropped")
	}
	if event.Code != EventModelAudioDropped || event.Stage != StageMedia {
		t.Fatalf("event = %s/%s, want %s/%s", event.Code, event.Stage, EventModelAudioDropped, StageMedia)
	}
	if event.SourceRole != "AI_UAS" || event.TargetRole != "CALLER" || event.Transport != "RTP" {
		t.Fatalf("direction = %s -> %s over %s, want AI_UAS -> CALLER over RTP",
			event.SourceRole, event.TargetRole, event.Transport)
	}
}

func TestParseLogLineMapsRepeatedSilenceClosing(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 19, logLine(t,
		`"level":"WARN","msg":"phase declares no NO_INPUT rule; closing the call after repeated silence","callId":"`+
			parserTestCallID+`","node":"ask","count":3,"target":"goodbye"`))
	if !ok {
		t.Fatal("repeated silence closing was dropped")
	}
	if event.Code != EventSilenceClosing || event.Stage != StageHangup {
		t.Fatalf("event = %s/%s, want %s/%s", event.Code, event.Stage, EventSilenceClosing, StageHangup)
	}
	if event.SourceRole != "AICC" || event.TargetRole != "CALL" || event.Transport != "INTERNAL" {
		t.Fatalf("direction = %s -> %s over %s, want AICC -> CALL over INTERNAL",
			event.SourceRole, event.TargetRole, event.Transport)
	}
	if got := attrString(event, "node"); got != "ask" {
		t.Fatalf("node = %q, want ask", got)
	}
	if got := attrInt(event, "count"); got != 3 {
		t.Fatalf("count = %d, want 3", got)
	}
	if got := attrString(event, "target"); got != "goodbye" {
		t.Fatalf("target = %q, want goodbye", got)
	}
}

func TestParseLogLineMapsCallerChannelStampFailure(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 16, logLine(t,
		`"level":"WARN","msg":"could not stamp the caller's channel","callId":"`+
			parserTestCallID+`","variable":"aicc_flow_id","error":"uuid_setvar 1 aicc_flow_id x: esl link down"`))
	if !ok {
		t.Fatal("caller channel stamp failure was dropped")
	}
	if event.Code != EventServiceRestartCall || event.Stage != StageCall {
		t.Fatalf("event = %s/%s, want %s/%s", event.Code, event.Stage, EventServiceRestartCall, StageCall)
	}
	if event.SourceRole != "AICC" || event.TargetRole != "FS" || event.Transport != "ESL" {
		t.Fatalf("direction = %s -> %s over %s, want AICC -> FS over ESL",
			event.SourceRole, event.TargetRole, event.Transport)
	}
	if got := attrString(event, "variable"); got != "aicc_flow_id" {
		t.Fatalf("variable = %q, want aicc_flow_id", got)
	}
	if got := attrString(event, "error"); got != "uuid_setvar 1 aicc_flow_id x: esl link down" {
		t.Fatalf("error = %q", got)
	}
}

func TestParseLogLineMapsAQuotaFailureOfTheModelSession(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 17, logLine(t,
		`"level":"ERROR","msg":"ai call could not run","callId":"`+parserTestCallID+
			`","error":"aicall: start model: session rejected: websocket: close 1007: Allocated quota exceeded, please increase your quota limit."`))
	if !ok {
		t.Fatal("quota failure was dropped")
	}
	if event.Code != EventAIModelTPMLimit || event.Stage != StageAI {
		t.Fatalf("event = %s/%s, want %s/%s", event.Code, event.Stage, EventAIModelTPMLimit, StageAI)
	}
	if got := attrString(event, "error"); got != "aicall: start model: session rejected: websocket: close 1007: Allocated quota exceeded, please increase your quota limit." {
		t.Fatalf("error = %q", got)
	}
}

func TestParseLogLineKeepsANonQuotaStartFailureUnclassified(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 18, logLine(t,
		`"level":"ERROR","msg":"ai call could not run","callId":"`+parserTestCallID+
			`","error":"aicall: start model: dial tcp: lookup dashscope.aliyuncs.com: i/o timeout"`))
	if !ok {
		t.Fatal("start failure was dropped")
	}
	if event.Code != EventAICError {
		t.Fatalf("code = %s, want %s", event.Code, EventAICError)
	}
	if got := attrString(event, "error"); got != "aicall: start model: dial tcp: lookup dashscope.aliyuncs.com: i/o timeout" {
		t.Fatalf("error = %q", got)
	}
}

func TestParseLogLineKeepsTheBeforeMediaWarning(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 4, logLine(t,
		`"level":"WARN","msg":"first bot audio queued before any inbound media: the caller cannot have heard it","callId":"`+
			parserTestCallID+`","answerToFirstAudioMs":1346`))
	if !ok {
		t.Fatal("opening-before-media warning was dropped")
	}
	if event.Code != EventOpeningBeforeMedia {
		t.Fatalf("code = %s, want %s", event.Code, EventOpeningBeforeMedia)
	}
	if !attrBool(event, "isBeforeMedia") {
		t.Fatal("isBeforeMedia = false, want true")
	}
}

func TestParseLogLineReadsTheFSCauseFromAPartyRelease(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 9, logLine(t,
		`"level":"INFO","msg":"party state changed","callId":"`+parserTestCallID+
			`","partyId":"caller","channelId":"chan-1","fromState":"TALKING","state":"RELEASED","trigger":"HANGUP","cause":"NORMAL_TEMPORARY_FAILURE","sipStatus":503,"endedBy":"PEER"`))
	if !ok {
		t.Fatal("party state changed was dropped")
	}
	if event.Source != "FS" || event.Code != EventPartyStateChanged {
		t.Fatalf("event = %s/%s, want FS/%s", event.Source, event.Code, EventPartyStateChanged)
	}
	if event.Stage != StageHangup {
		t.Fatalf("stage = %s, want %s", event.Stage, StageHangup)
	}
	if got := attrString(event, "cause"); got != "NORMAL_TEMPORARY_FAILURE" {
		t.Fatalf("cause = %q, want NORMAL_TEMPORARY_FAILURE", got)
	}
	if got := attrInt(event, "sipStatus"); got != 503 {
		t.Fatalf("sipStatus = %d, want 503", got)
	}
	if got := attrString(event, "endedBy"); got != "PEER" {
		t.Fatalf("endedBy = %q, want PEER", got)
	}
}

func TestParseLogLineSkipsCallbackMessageValidationFailure(t *testing.T) {
	_, ok := ParseLogLine("aicc-test.log", 20, logLine(t,
		`"level":"ERROR","msg":"callback reconciliation failed","callId":"`+parserTestCallID+
			`","attempt":1,"error":"callback message contains unsupported number \"88888\""`))
	if ok {
		t.Fatal("callback message validation failure was not skipped")
	}
}

func TestParseLogLineKeepsATextModelFailure(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 21, logLine(t,
		`"level":"ERROR","msg":"callback reconciliation failed","callId":"`+parserTestCallID+
			`","attempt":1,"error":"text model: context deadline exceeded"`))
	if !ok || event.Code != EventCallbackReconcile {
		t.Fatalf("event = %s, ok = %v; want %s", event.Code, ok, EventCallbackReconcile)
	}
}

func TestParseLogLineMarksPostCallWarningsAndErrorsAsPostCall(t *testing.T) {
	for _, tc := range []struct {
		name   string
		fields string
		code   string
	}{
		{
			name: "refused callback request warning",
			fields: `"level":"WARN","msg":"removed explicitly refused callback requests","callId":"` +
				parserTestCallID + `"`,
			code: EventAICWarning,
		},
		{
			name: "corrected expected count warning",
			fields: `"level":"WARN","msg":"corrected callback reconciliation expected count","callId":"` +
				parserTestCallID + `"`,
			code: EventAICWarning,
		},
		{
			name: "post-call transcription error",
			fields: `"level":"ERROR","msg":"post-call transcription: failed","callId":"` +
				parserTestCallID + `","error":"text model: context deadline exceeded"`,
			code: EventAICError,
		},
		{
			name: "call chain read warning",
			fields: `"level":"WARN","msg":"cannot read call-chain port flow","callId":"` +
				parserTestCallID + `"`,
			code: EventAICWarning,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event, ok := ParseLogLine("aicc-test.log", 22, logLine(t, tc.fields))
			if !ok {
				t.Fatal("post-call warning or error was dropped")
			}
			if event.Code != tc.code || event.Stage != StagePostCall {
				t.Fatalf("event = %s/%s, want %s/%s", event.Code, event.Stage, tc.code, StagePostCall)
			}
		})
	}
}

func TestParseLogLineReadsRClawWorkOrderCountAndOldCallbackCount(t *testing.T) {
	for name, fields := range map[string]string{
		"new work-order log": `"level":"INFO","msg":"RClaw callback sync","callId":"` + parserTestCallID +
			`","workOrderCount":3,"taskIdCount":2,"result":"SUCCEEDED"`,
		"legacy callback log": `"level":"WARN","msg":"RClaw callback sync","callId":"` + parserTestCallID +
			`","callbackCount":3,"taskIdCount":0,"result":"UNKNOWN","reason":"HTTP 500"`,
	} {
		t.Run(name, func(t *testing.T) {
			event, ok := ParseLogLine("aicc-test.log", 10, logLine(t, fields))
			if !ok {
				t.Fatal("RClaw log line was dropped")
			}
			if event.Code != EventRClawSync || attrInt(event, "workOrderCount") != 3 {
				t.Fatalf("event = %s, workOrderCount = %d", event.Code, attrInt(event, "workOrderCount"))
			}
		})
	}
}
func TestParseLogLineTreatsRClawHTTP200AsSucceeded(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 10, logLine(t,
		`"level":"INFO","msg":"RClaw callback sync","callId":"`+parserTestCallID+
			`","workOrderCount":2,"taskIdCount":0,"result":"UNKNOWN","reason":"READ_RESPONSE","httpStatus":200`))
	if !ok {
		t.Fatal("RClaw log line was dropped")
	}
	if event.Code != EventRClawSync || event.Status != "SUCCEEDED" {
		t.Fatalf("event = %s/%s, want %s/SUCCEEDED", event.Code, event.Status, EventRClawSync)
	}
	if attrInt(event, "httpStatus") != 200 || attrString(event, "result") != "UNKNOWN" {
		t.Fatalf("httpStatus = %d, result = %q, want 200/UNKNOWN",
			attrInt(event, "httpStatus"), attrString(event, "result"))
	}
}

func TestParseLogLineMapsQwenThrottlingToTPM(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 10, logLine(t,
		`"level":"ERROR","msg":"ai call could not run","callId":"`+parserTestCallID+
			`","error":"aicall: start model: session rejected: websocket: close 1007 (invalid payload data): Too many requests. Your requests are being throttled due to system capacity limits. Please try again later."`))
	if !ok {
		t.Fatal("quota failure was dropped")
	}
	if event.Code != EventAIModelTPMLimit || event.Status != "FAILED" {
		t.Fatalf("event = %s/%s, want %s/FAILED", event.Code, event.Status, EventAIModelTPMLimit)
	}
}

func TestParseLogLineMapsQuotaWarningToTPM(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 10, logLine(t,
		`"level":"WARN","msg":"provider refused the session: its quota is spent; campaign admission holds for a minute","callId":"`+parserTestCallID+
			`","provider":"qwen","model":"qwen-audio-3.1-realtime-plus","status":"CLOSE_1007","reason":"QUOTA_EXCEEDED","error":"session rejected: websocket: close 1007 (invalid payload data): Too many requests. Your requests are being throttled due to system capacity limits. Please try again later."`))
	if !ok {
		t.Fatal("quota warning was dropped")
	}
	if event.Code != EventAIModelTPMLimit || event.Stage != StageAI || event.Status != "FAILED" {
		t.Fatalf("event = %s/%s/%s, want %s/%s/FAILED",
			event.Code, event.Stage, event.Status, EventAIModelTPMLimit, StageAI)
	}
}

func TestParseLogLineCountsAModelTranscriptLength(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 11, logLine(t,
		`"level":"INFO","msg":"model interaction content","callId":"`+parserTestCallID+
			`","event":"MODEL_CALLER_TRANSCRIPT","content":"我的车牌是贵A6518","isFinal":true`))
	if !ok {
		t.Fatal("caller transcript was dropped")
	}
	if event.Code != EventCallerTranscript {
		t.Fatalf("code = %s, want %s", event.Code, EventCallerTranscript)
	}
	if got := attrInt(event, "textLength"); got != 11 {
		t.Fatalf("textLength = %d, want 11", got)
	}
}

func TestParseLogLineKeepsUnknownCallScopedWarnings(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 14, logLine(t,
		`"level":"WARN","msg":"a new call-scoped warning","callId":"`+parserTestCallID+`","event":"SOMETHING"`))
	if !ok {
		t.Fatal("unknown warning was dropped")
	}
	if event.Code != EventAICWarning {
		t.Fatalf("code = %s, want %s", event.Code, EventAICWarning)
	}
	if got := attrString(event, "message"); got != "a new call-scoped warning" {
		t.Fatalf("message = %q", got)
	}
}

func TestParseLogLineDropsRoutineInfoAndAnonymousWarnings(t *testing.T) {
	if _, ok := ParseLogLine("aicc-test.log", 1, logLine(t,
		`"level":"INFO","msg":"routine line","callId":"`+parserTestCallID+`"`)); ok {
		t.Fatal("routine INFO line produced an event")
	}
	if _, ok := ParseLogLine("aicc-test.log", 2, logLine(t,
		`"level":"WARN","msg":"something global"`)); ok {
		t.Fatal("warning without callId produced an event")
	}
}

func TestParseLogLineRejectsAnInvalidCallID(t *testing.T) {
	if _, ok := ParseLogLine("aicc-test.log", 3, logLine(t,
		`"level":"INFO","msg":"first media","callId":"not-a-uuid","answerToFirstMediaMs":1`)); ok {
		t.Fatal("invalid callId produced an event")
	}
}

func TestParseLogLineUsesAStableEventKey(t *testing.T) {
	event, ok := ParseLogLine("aicc-test.log", 3, logLine(t,
		`"level":"INFO","msg":"first media","callId":"`+parserTestCallID+`","answerToFirstMediaMs":1`))
	if !ok {
		t.Fatal("first media was dropped")
	}
	if want := "aicc:aicc-test.log:3"; event.Key != want {
		t.Fatalf("key = %q, want %q", event.Key, want)
	}
	if event.CallID != uuid.MustParse(parserTestCallID) {
		t.Fatalf("callId = %s", event.CallID)
	}
}

func TestParseLogLineMapsTransferVariants(t *testing.T) {
	tests := []struct {
		msg  string
		code string
	}{
		{msg: "transferring the caller", code: EventTransferToQueue},
		{msg: "transferring the caller to the fallback queue", code: EventTransferToQueue},
		{msg: "transfer refused: no queue to send the caller to", code: EventTransferFailed},
		{msg: "could not tell the model the transfer failed; ending the call", code: EventTransferFailed},
		{msg: "transfer failed", code: EventTransferFailed},
	}
	for _, test := range tests {
		event, ok := ParseLogLine("aicc-test.log", 20, logLine(t,
			`"level":"INFO","msg":`+fmt.Sprintf("%q", test.msg)+`,"callId":"`+parserTestCallID+`"`))
		if !ok || event.Code != test.code {
			t.Fatalf("%q -> (%s, %v), want %s", test.msg, event.Code, ok, test.code)
		}
	}
}

func TestParseLogLineMapsEveryTimeLimitVariant(t *testing.T) {
	for _, msg := range []string{
		"call reached its time limit; waiting for the bot to finish its turn",
		"call reached its time limit while an ending was armed; the armed action ends it",
		"call reached its time limit; transferring the caller",
		"call reached its time limit and the transfer was refused; closing it",
		"call reached its time limit; closing it",
	} {
		event, ok := ParseLogLine("aicc-test.log", 21, logLine(t,
			`"level":"INFO","msg":`+fmt.Sprintf("%q", msg)+`,"callId":"`+parserTestCallID+`"`))
		if !ok || event.Code != EventCallTimeLimit {
			t.Fatalf("%q -> (%s, %v), want %s", msg, event.Code, ok, EventCallTimeLimit)
		}
	}
}
