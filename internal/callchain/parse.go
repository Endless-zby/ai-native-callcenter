// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// silenceClosingMessage is the flow engine's WARN when its built-in NO_INPUT
// fallback moves a call to the closing target. The caller hears the goodbye and
// the call ends normally, so the line becomes a named event, never an anomaly.
const silenceClosingMessage = "phase declares no NO_INPUT rule; closing the call after repeated silence"

// ParseLogLine maps one AICC JSON log line to one high-signal chain event.
// Debug and routine provider traffic returns false. A call-scoped WARN/ERROR
// that has no dedicated mapping still returns an AICC_WARNING/AICC_ERROR event
// so the anomaly inventory cannot silently drop it.
func ParseLogLine(file string, lineNo int, raw []byte) (Event, bool) {
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err != nil {
		return Event{}, false
	}
	callID, err := uuid.Parse(valueString(record["callId"]))
	if err != nil {
		return Event{}, false
	}
	occurredAt, err := parseRecordTime(record)
	if err != nil {
		return Event{}, false
	}
	msg := valueString(record["msg"])
	if msg == "callback reconciliation failed" &&
		isIgnoredCallbackReconcileError(valueString(record["error"])) {
		return Event{}, false
	}
	level := strings.ToUpper(valueString(record["level"]))
	event := Event{
		CallID:     callID,
		Key:        fmt.Sprintf("aicc:%s:%d", file, lineNo),
		OccurredAt: occurredAt,
		Source:     "AICC",
		Actor:      "AICC",
		SourceRole: "AICC",
		TargetRole: "CALL",
		Transport:  "INTERNAL",
		Attributes: map[string]any{},
		Raw:        map[string]any{"file": file, "line": lineNo},
	}
	mapped := mapLogMessage(&event, msg, record)
	if mapped {
		return event, true
	}
	if level == "WARN" || level == "ERROR" || level == "CRITICAL" {
		event.Code = EventAICWarning
		event.Stage = StageCall
		if isPostCallLogMessage(msg) {
			event.Stage = StagePostCall
		}
		event.Status = level
		event.Attributes["level"] = level
		event.Attributes["message"] = msg
		if errText := valueString(record["error"]); errText != "" {
			event.Attributes["error"] = truncate(errText, 500)
		}
		if eventCode := valueString(record["event"]); eventCode != "" {
			event.Attributes["event"] = eventCode
		}
		if level != "WARN" {
			event.Code = EventAICError
		}
		return event, true
	}
	return Event{}, false
}

func isPostCallLogMessage(msg string) bool {
	if strings.HasPrefix(msg, "post-call transcription:") {
		return true
	}
	switch msg {
	case "removed explicitly refused callback requests",
		"corrected callback reconciliation expected count",
		"could not settle callback reconciliation failure",
		"RClaw error response",
		"RClaw task list error response",
		"cannot record work order generation failure",
		"cannot read call-chain port flow",
		"cannot read call chain",
		"cannot read call chain events",
		"cannot read call chain anomalies":
		return true
	}
	return false
}

func mapLogMessage(event *Event, msg string, record map[string]any) bool {
	if strings.HasPrefix(msg, "transferring the caller") {
		event.Code = EventTransferToQueue
		event.Stage = StageQueue
		event.SourceRole, event.TargetRole = "AI_UAS", "QUEUE"
		event.Transport = "SIP"
		event.Attributes["queue"] = valueString(record["queue"])
		event.Attributes["did"] = valueString(record["did"])
		return true
	}
	if msg == "transfer failed" || strings.HasPrefix(msg, "transfer refused") ||
		msg == "could not tell the model the transfer failed; ending the call" {
		event.Code = EventTransferFailed
		event.Stage = StageQueue
		event.SourceRole, event.TargetRole = "AI_UAS", "QUEUE"
		event.Transport = "SIP"
		event.Status = "FAILED"
		event.Attributes["message"] = msg
		event.Attributes["queue"] = valueString(record["queue"])
		if asked := valueString(record["asked"]); asked != "" {
			event.Attributes["queue"] = asked
		}
		if errText := valueString(record["error"]); errText != "" {
			event.Attributes["error"] = truncate(errText, 500)
		}
		return true
	}
	if strings.HasPrefix(msg, "call reached its time limit") {
		event.Code = EventCallTimeLimit
		event.Stage = StageHangup
		event.SourceRole, event.TargetRole = "AICC", "CALL"
		event.Attributes["message"] = msg
		if queue := valueString(record["queue"]); queue != "" {
			event.Attributes["queue"] = queue
		}
		return true
	}
	if isModelQuotaWarning(msg) {
		event.Code = EventAIModelTPMLimit
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "AI_UAS", "QWEN"
		event.Transport = "WS"
		event.Status = "FAILED"
		event.Attributes["message"] = msg
		event.Attributes["error"] = truncate(valueString(record["error"]), 500)
		event.Attributes["provider"] = valueString(record["provider"])
		event.Attributes["model"] = valueString(record["model"])
		event.Attributes["reason"] = valueString(record["reason"])
		return true
	}
	switch msg {
	case "invite accepted":
		event.Code = EventCallInvited
		event.SourceRole, event.TargetRole = "FS", "AI_UAS"
		event.Transport, event.Protocol = "SIP", "INVITE"
		headers, _ := record["headers"].(map[string]any)
		event.ChannelID = headerValue(headers, "x-aicc-channel-id")
		event.Attributes["ani"] = headerValue(headers, "x-aicc-ani")
		event.Attributes["did"] = headerValue(headers, "x-aicc-did")
		event.Attributes["language"] = headerValue(headers, "x-aicc-language")
		event.Attributes["callType"] = headerValue(headers, "x-aicc-call-type")
		event.Attributes["sipCallId"] = valueString(record["sipCallId"])
	case "rtp started":
		event.Code = EventRTPStarted
		event.Stage = StageMedia
		event.SourceRole, event.TargetRole = "AI_UAS", "FS"
		event.Transport = "RTP"
		event.Attributes["port"] = valueInt(record["port"])
		event.Attributes["remote"] = valueString(record["remote"])
		event.Attributes["codec"] = valueString(record["codec"])
	case "ai call bridged":
		event.Code = EventAIBridged
		event.Stage = StageMedia
		event.SourceRole, event.TargetRole = "FS", "AI_UAS"
		event.Transport = "RTP"
		event.Attributes["law"] = valueString(record["law"])
		event.Attributes["isPassthrough"] = valueBool(record["isPassthrough"])
	case "dropped model audio: the send queue is full":
		event.Code = EventModelAudioDropped
		event.Stage = StageMedia
		event.SourceRole, event.TargetRole = "AI_UAS", "CALLER"
		event.Transport = "RTP"
		event.Status = "DROPPED"
		event.Attributes["message"] = msg
	case "could not stamp the caller's channel":
		event.Code = EventServiceRestartCall
		event.Stage = StageCall
		event.SourceRole, event.TargetRole = "AICC", "FS"
		event.Transport = "ESL"
		event.Status = "FAILED"
		event.Attributes["message"] = msg
		event.Attributes["variable"] = valueString(record["variable"])
		event.Attributes["error"] = truncate(valueString(record["error"]), 500)
	case "ai call could not run":
		errorText := valueString(record["error"])
		event.Attributes["error"] = truncate(errorText, 500)
		event.Attributes["message"] = msg
		if !isModelQuotaError(errorText) {
			return false
		}
		event.Code = EventAIModelTPMLimit
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "AI_UAS", "QWEN"
		event.Transport = "WS"
		event.Status = "FAILED"
	case "ai conversation started":
		event.Code = EventAIConversation
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "AI_UAS", "QWEN"
		event.Transport = "WS"
		event.Attributes["provider"] = valueString(record["provider"])
		event.Attributes["model"] = valueString(record["model"])
		event.Attributes["language"] = valueString(record["language"])
		event.Attributes["flowId"] = valueString(record["flowId"])
	case "provider session created":
		event.Code = EventProviderSession
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "AI_UAS", "QWEN"
		event.Transport = "WS"
		event.Attributes["provider"] = valueString(record["provider"])
		event.Attributes["model"] = valueString(record["model"])
		event.Attributes["providerSessionId"] = valueString(record["providerSessionId"])
	case "caller audio level":
		event.Code = EventCallerAudioLevel
		event.Stage = StageMedia
		event.SourceRole, event.TargetRole = "CALLER", "AI_UAS"
		event.Transport = "RTP"
		if value, ok := record["callerSpeechLevelDb"]; ok {
			event.Attributes["callerSpeechLevelDb"] = valueFloat(value)
		}
		if value, ok := record["callerNoiseFloorDb"]; ok {
			event.Attributes["callerNoiseFloorDb"] = valueFloat(value)
		}
		event.Attributes["callerSpeechMs"] = valueInt(record["callerSpeechMs"])
		event.Attributes["callerNoiseMs"] = valueInt(record["callerNoiseMs"])
	case "first media":
		event.Code = EventFirstMedia
		event.Stage = StageMedia
		event.SourceRole, event.TargetRole = "CALLER", "AI_UAS"
		event.Transport = "RTP"
		event.Attributes["answerToFirstMediaMs"] = valueInt(record["answerToFirstMediaMs"])
	case "media never started":
		event.Code = EventMediaNeverStarted
		event.Stage = StageMedia
		event.SourceRole, event.TargetRole = "CALLER", "AI_UAS"
		event.Transport = "RTP"
		event.Status = "NO_AUDIO"
		event.Attributes["waitedMs"] = valueInt(record["waited"]) / int(time.Millisecond)
		event.Attributes["message"] = msg
	case "first bot audio":
		event.Code = EventFirstBotAudio
		event.Stage = StageMedia
		event.SourceRole, event.TargetRole = "AI_UAS", "CALLER"
		event.Transport = "RTP"
		event.Attributes["answerToFirstAudioMs"] = valueInt(record["answerToFirstAudioMs"])
		event.Attributes["isBeforeMedia"] = valueBool(record["isBeforeMedia"])
	case "first bot audio queued before any inbound media: the caller cannot have heard it":
		event.Code = EventOpeningBeforeMedia
		event.Stage = StageMedia
		event.SourceRole, event.TargetRole = "AI_UAS", "CALLER"
		event.Transport = "RTP"
		event.Attributes["answerToFirstAudioMs"] = valueInt(record["answerToFirstAudioMs"])
		event.Attributes["isBeforeMedia"] = true
	case "model response started":
		event.Code = EventModelResponseStarted
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "QWEN", "AI_UAS"
		event.Transport = "WS"
		event.Attributes["turn"] = valueInt(record["turn"])
		event.Attributes["isSpokenLine"] = valueBool(record["isSpokenLine"])
	case "model playback drained":
		event.Code = EventModelPlaybackDrained
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "AI_UAS", "CALLER"
		event.Transport = "RTP"
		event.Attributes["turn"] = valueInt(record["turn"])
		event.Attributes["hasAudio"] = valueBool(record["hasAudio"])
		event.Attributes["isAside"] = valueBool(record["isAside"])
	case "turn latency":
		event.Code = EventTurnLatency
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "QWEN", "AI_UAS"
		event.Transport = "WS"
		totalMs := valueInt(record["totalMs"])
		event.Attributes["totalMs"] = totalMs
		event.Attributes["providerMs"] = valueInt(record["providerMs"])
		event.DurationMs = intPtr(totalMs)
	case "the provider never answered the caller's turn; asking for it":
		event.Code = EventProviderNoResponse
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "AI_UAS", "QWEN"
		event.Transport = "WS"
		event.Attributes["waitedMs"] = valueInt(record["waitedMs"])
		event.Attributes["isResponseOpen"] = valueBool(record["isResponseOpen"])
		event.Attributes["wasOwed"] = valueBool(record["wasOwed"])
	case "model reported a recoverable error":
		event.Code = EventProviderError
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "QWEN", "AI_UAS"
		event.Transport = "WS"
		event.Status = "ERROR"
		event.Attributes["error"] = valueString(record["error"])
	case "model tool requested":
		event.Code = EventToolRequested
		event.Stage = StageTool
		event.SourceRole, event.TargetRole = "AI_UAS", "TOOL"
		event.Transport = "TOOL"
		event.Protocol = valueString(record["tool"])
		event.Attributes["tool"] = valueString(record["tool"])
		event.Attributes["turn"] = valueInt(record["turn"])
		event.Attributes["node"] = valueString(record["node"])
		event.Attributes["toolCallId"] = valueString(record["toolCallId"])
	case "tool ran":
		event.Code = EventToolRan
		event.Stage = StageTool
		event.SourceRole, event.TargetRole = "TOOL", "AI_UAS"
		event.Transport = "TOOL"
		event.Protocol = valueString(record["tool"])
		event.Attributes["tool"] = valueString(record["tool"])
		event.Attributes["node"] = valueString(record["node"])
		event.Attributes["isOk"] = valueBool(record["isOk"])
		event.Attributes["movedTo"] = valueString(record["movedTo"])
		if !valueBool(record["isOk"]) {
			event.Status = "FAILED"
		}
	case "model tool handled":
		event.Code = EventToolHandled
		event.Stage = StageTool
		event.SourceRole, event.TargetRole = "TOOL", "AI_UAS"
		event.Transport = "TOOL"
		event.Protocol = valueString(record["tool"])
		event.Attributes["tool"] = valueString(record["tool"])
		event.Attributes["isOk"] = valueBool(record["isOk"])
		event.Attributes["movedTo"] = valueString(record["movedTo"])
		event.Attributes["isGuardRefusal"] = valueBool(record["isGuardRefusal"])
		event.Attributes["durationMs"] = valueInt(record["durationMs"])
		if !valueBool(record["isOk"]) {
			event.Status = "FAILED"
		}
	case "caller leg ended, closing the model session":
		event.Code = EventCallerLegEnded
		event.Stage = StageHangup
		event.SourceRole, event.TargetRole = "CALLER", "AI_UAS"
		event.Transport = "SIP"
	case "sip bye sent":
		event.Code = EventAIBYESSent
		event.Stage = StageHangup
		event.SourceRole, event.TargetRole = "AI_UAS", "FS"
		event.Transport, event.Protocol = "SIP", "BYE"
		event.Attributes["to"] = valueString(record["to"])
		event.Attributes["sipCause"] = valueInt(record["sipCause"])
		event.Attributes["q850Cause"] = valueInt(record["q850Cause"])
	case "party state changed":
		event.Source, event.Actor = "FS", "PARTY"
		event.SourceRole, event.TargetRole = "FS", "AICC"
		event.Transport = "ESL"
		event.Code = EventPartyStateChanged
		event.PartyID = valueString(record["partyId"])
		event.ChannelID = valueString(record["channelId"])
		event.Attributes["fromState"] = valueString(record["fromState"])
		event.Attributes["state"] = valueString(record["state"])
		event.Attributes["trigger"] = valueString(record["trigger"])
		event.Attributes["cause"] = valueString(record["cause"])
		event.Attributes["sipStatus"] = valueInt(record["sipStatus"])
		event.Attributes["endedBy"] = valueString(record["endedBy"])
		event.Status = valueString(record["state"])
		if valueString(record["state"]) == "RELEASED" {
			event.Stage = StageHangup
		} else {
			event.Stage = StageCall
		}
	case "ai rtp summary":
		event.Code = EventRTP_Summary
		event.Stage = StageMedia
		event.SourceRole, event.TargetRole = "AI_UAS", "FS"
		event.Transport = "RTP"
		for _, key := range []string{"framesSent", "idleFrames", "lateTicks", "framesLost",
			"framesDroppedLate", "framesFilled", "framesDroppedRx"} {
			event.Attributes[key] = valueInt(record[key])
		}
	case "RClaw callback sync":
		event.Code = EventRClawSync
		event.Stage = StagePostCall
		event.SourceRole, event.TargetRole = "AICC", "RCLAW"
		event.Transport = "HTTP"
		result := valueString(record["result"])
		httpStatus := valueInt(record["httpStatus"])
		event.Attributes["result"] = result
		event.Attributes["reason"] = valueString(record["reason"])
		event.Attributes["httpStatus"] = httpStatus
		count := record["workOrderCount"]
		if _, ok := record["workOrderCount"]; !ok {
			count = record["callbackCount"]
		}
		event.Attributes["workOrderCount"] = valueInt(count)
		event.Attributes["callbackCount"] = valueInt(record["callbackCount"])
		event.Attributes["taskIdCount"] = valueInt(record["taskIdCount"])
		event.Attributes["taskId"] = valueString(record["taskId"])
		if httpStatus == http.StatusOK {
			// An HTTP 200 is a successful sync, even when the answer did not
			// carry every task id; result and reason remain in the attributes.
			event.Status = "SUCCEEDED"
		} else if result == "FAILED" || result == "UNKNOWN" {
			event.Status = "FAILED"
		}
	case "callback reconciliation failed":
		event.Code = EventCallbackReconcile
		event.Stage = StagePostCall
		event.SourceRole, event.TargetRole = "AICC", "TEXT_MODEL"
		event.Transport = "HTTP"
		event.Status = "FAILED"
		event.Attributes["attempt"] = valueInt(record["attempt"])
		event.Attributes["error"] = truncate(valueString(record["error"]), 500)
	case "callback reconciliation completed":
		event.Code = EventCallbackCompleted
		event.Stage = StagePostCall
		event.SourceRole, event.TargetRole = "AICC", "TEXT_MODEL"
		event.Transport = "HTTP"
		event.Attributes["expectedCount"] = valueInt(record["expectedCount"])
		event.Attributes["existingCount"] = valueInt(record["existingCount"])
		event.Attributes["createdCount"] = valueInt(record["createdCount"])
		event.Attributes["model"] = valueString(record["model"])
	case "work orders generated":
		event.Code = EventWorkOrderGenerated
		event.Stage = StagePostCall
		event.SourceRole, event.TargetRole = "AICC", "DB"
		event.Transport = "DB"
		event.Attributes["workOrderCount"] = valueInt(record["workOrderCount"])
		event.Attributes["callbackCount"] = valueInt(record["callbackCount"])
		event.Attributes["model"] = valueString(record["model"])
	case "work order generation failed":
		event.Code = EventWorkOrderFailed
		event.Stage = StagePostCall
		event.SourceRole, event.TargetRole = "AICC", "TEXT_MODEL"
		event.Transport = "HTTP"
		event.Status = "FAILED"
		event.Attributes["error"] = truncate(valueString(record["error"]), 500)
	case "recording not ingested":
		event.Code = EventRecordingNotIngested
		event.Stage = StagePostCall
		event.SourceRole, event.TargetRole = "AICC", "STORAGE"
		event.Transport = "DB"
		event.Status = "FAILED"
	case "the bot claimed an action no tool call backs":
		event.Code = EventUnbackedClaim
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "AI_UAS", "CALLER"
		event.Transport = "RTP"
		event.Attributes["claim"] = valueString(record["claim"])
		event.Attributes["turn"] = valueInt(record["turn"])
	case "the bot said goodbye without a tool call; closing the call":
		event.Code = EventGoodbyeWithoutTool
		event.Stage = StageHangup
		event.Attributes["node"] = valueString(record["node"])
		event.Attributes["target"] = valueString(record["target"])
	case "the bot's own goodbye played in full and the caller stayed quiet; hanging up without the closing line":
		event.Code = EventGoodbyeGraceHangup
		event.Stage = StageHangup
		event.Attributes["turn"] = valueInt(record["turn"])
		event.Attributes["rule"] = valueString(record["rule"])
		event.Attributes["node"] = valueString(record["node"])
		event.Attributes["closingTarget"] = valueString(record["closingTarget"])
	case "dead air":
		event.Code = EventDeadAir
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "AI_UAS", "CALLER"
		event.Transport = "RTP"
	case silenceClosingMessage:
		event.Code = EventSilenceClosing
		event.Stage = StageHangup
		event.SourceRole, event.TargetRole = "AICC", "CALL"
		event.Attributes["message"] = msg
		event.Attributes["node"] = valueString(record["node"])
		event.Attributes["count"] = valueInt(record["count"])
		event.Attributes["target"] = valueString(record["target"])
	case "model interaction content":
		return mapModelInteraction(event, record)
	default:
		return false
	}
	if event.Code == "" {
		return false
	}
	if event.Stage == "" {
		event.Stage = StageCall
	}
	return true
}

func mapModelInteraction(event *Event, record map[string]any) bool {
	switch valueString(record["event"]) {
	case "MODEL_CALLER_TRANSCRIPT":
		event.Code = EventCallerTranscript
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "CALLER", "AI_UAS"
		event.Transport = "RTP"
		event.Attributes["textLength"] = utf8.RuneCountInString(valueString(record["content"]))
		event.Attributes["isFinal"] = valueBool(record["isFinal"])
		event.Attributes["isAside"] = valueBool(record["isAside"])
	case "MODEL_BOT_TRANSCRIPT":
		event.Code = EventBotTranscript
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "AI_UAS", "CALLER"
		event.Transport = "RTP"
		event.Attributes["textLength"] = utf8.RuneCountInString(valueString(record["content"]))
		event.Attributes["turn"] = valueInt(record["turn"])
		event.Attributes["isMuted"] = valueBool(record["isMuted"])
		event.Attributes["isAside"] = valueBool(record["isAside"])
	case "MODEL_ROUND_FINISHED":
		event.Code = EventModelRoundFinished
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "QWEN", "AI_UAS"
		event.Transport = "WS"
		event.Attributes["generationMs"] = valueInt(record["generationMs"])
		event.Attributes["firstAudioMs"] = valueInt(record["firstAudioMs"])
		event.Attributes["callerToFirstAudioMs"] = valueInt(record["callerToFirstAudioMs"])
	case "MODEL_RESPONSE_INTERRUPTED":
		event.Code = EventResponseInterrupted
		event.Stage = StageAI
		event.SourceRole, event.TargetRole = "CALLER", "AI_UAS"
		event.Transport = "RTP"
	default:
		return false
	}
	return true
}

func parseRecordTime(record map[string]any) (time.Time, error) {
	value := valueString(record["time"])
	if value == "" {
		return time.Time{}, fmt.Errorf("missing time")
	}
	return time.Parse(time.RFC3339Nano, value)
}

func valueString(value any) string {
	if value == nil {
		return ""
	}
	if s, ok := value.(string); ok {
		return s
	}
	return fmt.Sprint(value)
}

func valueFloat(value any) float64 {
	switch v := value.(type) {
	case float64:
		return v
	case float32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	case string:
		var f float64
		_, _ = fmt.Sscanf(v, "%g", &f)
		return f
	default:
		return 0
	}
}

func valueInt(value any) int {
	switch v := value.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	case string:
		var n int
		_, _ = fmt.Sscanf(v, "%d", &n)
		return n
	default:
		return 0
	}
}

func valueBool(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(v, "true")
	default:
		return false
	}
}

func headerValue(headers map[string]any, name string) string {
	for key, value := range headers {
		if strings.EqualFold(key, name) {
			return valueString(value)
		}
	}
	return ""
}

func truncate(value string, limit int) string {
	if limit <= 0 || utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit])
}

func isModelQuotaWarning(message string) bool {
	return message == "provider refused the session: its quota is spent; campaign admission holds for a minute" ||
		message == "provider said its quota is spent during a call; campaign admission holds for a minute"
}

func isModelQuotaError(message string) bool {
	lower := strings.ToLower(message)
	// Match the provider's quotaWords list: qwen closes a throttled session
	// with "Too many requests" and "throttled due to system capacity limits",
	// while other vendors use quota, rate-limit and concurrent-limit wording.
	return strings.Contains(lower, "quota") ||
		strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "rate_limit") ||
		strings.Contains(lower, "ratelimit") ||
		strings.Contains(lower, "throttl") ||
		strings.Contains(lower, "too many requests") ||
		strings.Contains(lower, "concurrentlimit") ||
		strings.Contains(lower, "tpm")
}

func intPtr(value int) *int {
	return &value
}
