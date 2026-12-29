// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	FirstMediaSlowMs = 1000
	FirstModelSlowMs = 2000
	QueueWaitSlowSec = 30
	// CallerAudioLowDb is the caller speech level below which the phone is too
	// quiet for the model to hear reliably. The level is the energy-weighted
	// RMS of voiced caller frames, in dBFS; soft speakers down to -35 dBFS are
	// still heard reliably.
	CallerAudioLowDb = -35.0
	// CallerNoiseFloorHighDb is the median non-voiced caller frame level at or
	// above which the uplink carries a persistent background noise, in dBFS.
	// Ordinary handsets and G.711 lines idle around -55 to -60 dBFS, so only a
	// clearly audible floor counts.
	CallerNoiseFloorHighDb = -45.0
)

// BuildSummary turns the ordered event chain, the finished CDR when there is
// one, and the queue journey into the single row the dashboard searches. It
// also returns the newly derived anomaly set; callers persist both together.
func BuildSummary(callID uuid.UUID, events []Event, cdr *CDR, queueEvents []QueueEvent) (Summary, []Anomaly) {
	filtered := make([]Event, 0, len(events))
	for _, event := range events {
		if IsIgnoredEvent(event) {
			continue
		}
		filtered = append(filtered, event)
	}
	events = filtered
	sort.SliceStable(events, func(i, j int) bool {
		if !events[i].OccurredAt.Equal(events[j].OccurredAt) {
			return events[i].OccurredAt.Before(events[j].OccurredAt)
		}
		return events[i].Key < events[j].Key
	})
	events, _ = markPostCallEvents(events, cdr)
	summary := Summary{CallID: callID, DataQuality: DataQualityNone}
	applyCDR(&summary, cdr)
	applyEvents(&summary, events, queueEvents)
	summary.IsFinished = isFinished(cdr, events, queueEvents)
	applyHangup(&summary, events, queueEvents)
	anomalies := detectAnomalies(&summary, events, queueEvents)
	summary.AbnormalCount = len(anomalies)
	for _, anomaly := range anomalies {
		switch anomaly.Severity {
		case SeverityWarn:
			summary.WarnCount++
		case SeverityError, SeverityCritical:
			summary.ErrorCount++
		}
	}
	summary.AbnormalCodes = uniqueCodes(anomalies)
	summary.AbnormalCategories = uniqueCategories(anomalies)
	summary.HasUserImpact = hasUserImpact(anomalies)
	summary.HasBackofficeImpact = hasBackofficeImpact(anomalies)
	for _, anomaly := range anomalies {
		if severityRank(anomaly.Severity) > severityRank(summary.HighestSeverity) {
			summary.HighestSeverity = anomaly.Severity
		}
	}
	if primary, ok := SelectPrimary(anomalies); ok {
		summary.PrimaryIssueCode = primary.Code
		summary.PrimaryIssueText = primary.Summary
		if summary.PrimaryIssueText == "" {
			summary.PrimaryIssueText = primary.Title
		}
		summary.PrimaryProblemStage = primary.Stage
		def := definition(primary.Code)
		summary.PrimaryProblemDomain = def.ProblemDomain
		if summary.PrimaryProblemDomain == "" {
			summary.PrimaryProblemDomain = DomainUnknown
		}
		summary.PrimaryUserImpact = primary.UserImpact
		summary.PrimaryConfidence = def.Confidence
		summary.PrimaryEvidence = primary.Evidence
	} else {
		summary.PrimaryProblemDomain = ""
	}
	summary.DataQuality = dataQuality(cdr, events)
	summary.Outcome = callOutcome(summary, cdr)
	if summary.Verdict == "" {
		summary.Verdict = verdict(summary, anomalies, cdr)
	}
	summary.SlowestStage, summary.SlowestMs = slowestStage(summary)
	return summary, anomalies
}

func applyCDR(summary *Summary, cdr *CDR) {
	if cdr == nil {
		return
	}
	summary.HasCDR = true
	summary.TransferAttempted = cdr.QueueID != nil || cdr.QueueWaitSec > 0
	summary.HasRecording = cdr.HasRecording
	summary.IsContained = cdr.IsContained
	summary.Status = cdr.Status
	summary.HangupCause = cdr.HangupCause
	summary.MissedReason = cdr.MissedReason
	summary.CallType = cdr.CallType
	summary.FromNumber = cdr.FromNumber
	summary.ToNumber = cdr.ToNumber
	summary.DID = cdr.DID
	summary.Language = cdr.Language
	summary.FlowID = cdr.FlowID
	summary.QueueID = cdr.QueueID
	summary.AgentIDs = append([]uuid.UUID(nil), cdr.AgentIDs...)
	summary.PrimaryAgentID = cdr.PrimaryAgentID
	summary.RingSec = cdr.RingSec
	summary.BotSec = cdr.BotSec
	summary.QueueWaitSec = cdr.QueueWaitSec
	summary.TalkSec = cdr.TalkSec
	summary.TotalSec = cdr.TotalSec
	summary.StartedAt = timePtr(cdr.StartedAt)
	if !cdr.AnsweredAt.IsZero() {
		summary.AnsweredAt = timePtr(cdr.AnsweredAt)
	}
	summary.EndedAt = timePtr(cdr.EndedAt)
}

func applyEvents(summary *Summary, events []Event, queueEvents []QueueEvent) {
	summary.EventCount = len(events)
	for i := range events {
		event := &events[i]
		if summary.StartedAt == nil && event.Code == EventCallInvited {
			summary.StartedAt = timePtr(event.OccurredAt)
		}
		if summary.StartedAt == nil {
			summary.StartedAt = timePtr(event.OccurredAt)
		}
		switch event.Code {
		case EventCallInvited:
			if summary.SIPCallID == "" {
				summary.SIPCallID = attrString(*event, "sipCallId")
			}
			if summary.FromNumber == "" {
				summary.FromNumber = attrString(*event, "ani")
			}
			if summary.DID == "" {
				summary.DID = attrString(*event, "did")
			}
			if summary.ToNumber == "" {
				summary.ToNumber = summary.DID
			}
			if summary.Language == "" {
				summary.Language = attrString(*event, "language")
			}
			if summary.CallType == "" {
				summary.CallType = attrString(*event, "callType")
			}
			if summary.SIPCallID == "" {
				if sip := event.Attributes["sipCallId"]; sip != nil {
					summary.SIPCallID = valueString(sip)
				}
			}
		case EventFirstMedia:
			if summary.FirstMediaAt == nil {
				summary.FirstMediaAt = timePtr(event.OccurredAt)
				summary.FirstMediaMs = intPtr(attrInt(*event, "answerToFirstMediaMs"))
			}
		case EventFirstBotAudio, EventOpeningBeforeMedia:
			if summary.OpeningAudioAt == nil {
				summary.OpeningAudioAt = timePtr(event.OccurredAt)
				summary.OpeningAudioMs = intPtr(attrInt(*event, "answerToFirstAudioMs"))
			}
		case EventCallerTranscript:
			if attrInt(*event, "textLength") > 0 && summary.FirstCallerSpeechAt == nil {
				summary.FirstCallerSpeechAt = timePtr(event.OccurredAt)
			}
		case EventCallerAudioLevel:
			if level, ok := attrFloat(*event, "callerSpeechLevelDb"); ok {
				summary.CallerSpeechLevelDb = floatPtr(level)
			}
			if floor, ok := attrFloat(*event, "callerNoiseFloorDb"); ok {
				summary.CallerNoiseFloorDb = floatPtr(floor)
			}
		case EventModelResponseStarted:
			if summary.FirstModelResponseAt == nil && attrInt(*event, "turn") > 1 {
				summary.FirstModelResponseAt = timePtr(event.OccurredAt)
			}
		case EventTurnLatency:
			if summary.FirstModelReplyAt == nil {
				if summary.FirstCallerSpeechAt == nil || !event.OccurredAt.Before(*summary.FirstCallerSpeechAt) {
					summary.FirstModelReplyAt = timePtr(event.OccurredAt)
					summary.FirstModelReplyMs = intPtr(attrInt(*event, "totalMs"))
				}
			}
		case EventTransferToQueue:
			summary.TransferAttempted = true
		case EventTransferFailed:
			summary.TransferAttempted = true
		case EventCallTimeLimit:
			// Anomaly detection uses the event; the field remains in the chain.
		}
	}
	// Flows that start without a spoken opening can put the first response to
	// the caller on turn 1. Prefer turn>1 (the opening is turn 1 in inbound
	// flows), then fall back to the first response after the caller's first
	// words. Without caller words there is no first caller-turn response.
	if summary.FirstModelResponseAt == nil && summary.FirstCallerSpeechAt != nil {
		for _, event := range events {
			if event.Code != EventModelResponseStarted || event.OccurredAt.Before(*summary.FirstCallerSpeechAt) {
				continue
			}
			summary.FirstModelResponseAt = timePtr(event.OccurredAt)
			break
		}
	}
	queueJourney(summary, events, queueEvents)
}

func queueJourney(summary *Summary, partyEvents []Event, queueEvents []QueueEvent) {
	for _, event := range queueEvents {
		switch strings.ToUpper(event.Event) {
		case "JOINED":
			summary.TransferAttempted = true
			if summary.QueueJoinedAt == nil {
				summary.QueueJoinedAt = timePtr(event.OccurredAt)
			}
		case "OFFERED":
			summary.TransferAttempted = true
		case "BRIDGED":
			summary.TransferAttempted = true
			summary.HumanAnswered = true
			if summary.HumanAnsweredAt == nil {
				summary.HumanAnsweredAt = timePtr(event.OccurredAt)
			}
		case "ABANDONED":
			summary.TransferAttempted = true
		}
	}
	if summary.HumanAnsweredAt == nil && summary.TalkSec > 0 {
		summary.HumanAnswered = true
	}
	if !summary.HumanAnswered {
		if at, ok := postQueueAnswer(partyEvents, queueEvents); ok {
			summary.HumanAnswered = true
			summary.HumanAnsweredAt = timePtr(at)
		}
	}
	if summary.QueueWaitSec == 0 && len(queueEvents) > 0 {
		summary.QueueWaitSec = lastQueueWaitSec(queueEvents)
	}
}

// postQueueAnswer recognises a caller that left a queue without a bridge but
// was then answered by another leg. mod_callcenter reports the queue timeout
// before the overflow dialplan answers the overflow target, so the caller
// remains on the call and a new party starts ringing and then talking. The
// caller channel must still be alive at that answer: an agent leg answering
// after the caller has hung up is not a human answer to this call.
func postQueueAnswer(partyEvents []Event, queueEvents []QueueEvent) (time.Time, bool) {
	callerChannel := callerChannelOf(partyEvents)
	if callerChannel == "" {
		return time.Time{}, false
	}
	var callerReleased time.Time
	for _, event := range partyEvents {
		if event.Code != EventPartyStateChanged || event.ChannelID != callerChannel {
			continue
		}
		if attrString(event, "state") == "RELEASED" &&
			(callerReleased.IsZero() || event.OccurredAt.Before(callerReleased)) {
			callerReleased = event.OccurredAt
		}
	}
	for _, exit := range queueEvents {
		name := strings.ToUpper(exit.Event)
		if name != "ABANDONED" && name != "LEFT" {
			continue
		}
		for _, event := range partyEvents {
			if event.Code != EventPartyStateChanged || !event.OccurredAt.After(exit.OccurredAt) {
				continue
			}
			if attrString(event, "state") != "TALKING" || attrString(event, "fromState") != "RINGING" {
				continue
			}
			if event.ChannelID == callerChannel {
				continue
			}
			if !callerReleased.IsZero() && !callerReleased.After(event.OccurredAt) {
				continue
			}
			return event.OccurredAt, true
		}
	}
	return time.Time{}, false
}

func callerChannelOf(events []Event) string {
	for _, event := range events {
		if event.Code == EventCallInvited && event.ChannelID != "" {
			return event.ChannelID
		}
	}
	return ""
}

// humanHangupParty attributes the end of a human-answered call from the
// switch's own release evidence. A PEER release on the caller's channel is the
// caller hanging up; a PEER release on the other side's channel is the
// answering person or extension hanging up. A PLATFORM release is the
// switch's reaction, not a side, and leaves the caller to the next rule.
func humanHangupParty(events []Event, since *time.Time) string {
	callerChannel := callerChannelOf(events)
	if callerChannel == "" {
		return ""
	}
	start := time.Time{}
	if since != nil {
		start = *since
	}
	if endedBy := latestReleaseEndedBy(events, callerChannel, start); strings.EqualFold(endedBy, "PEER") {
		return HangupCaller
	}
	if endedBy := latestOtherReleaseEndedBy(events, callerChannel, start); strings.EqualFold(endedBy, "PEER") {
		return HangupAgent
	}
	return ""
}

func latestReleaseEndedBy(events []Event, channel string, since time.Time) string {
	endedBy := ""
	for _, event := range events {
		if event.Code != EventPartyStateChanged || event.ChannelID != channel {
			continue
		}
		if attrString(event, "state") != "RELEASED" {
			continue
		}
		if !since.IsZero() && event.OccurredAt.Before(since) {
			continue
		}
		endedBy = attrString(event, "endedBy")
	}
	return endedBy
}

func latestOtherReleaseEndedBy(events []Event, callerChannel string, since time.Time) string {
	endedBy := ""
	var latest time.Time
	for _, event := range events {
		if event.Code != EventPartyStateChanged || event.ChannelID == "" ||
			event.ChannelID == callerChannel {
			continue
		}
		if attrString(event, "state") != "RELEASED" {
			continue
		}
		if !since.IsZero() && event.OccurredAt.Before(since) {
			continue
		}
		if endedBy == "" || !event.OccurredAt.Before(latest) {
			latest = event.OccurredAt
			endedBy = attrString(event, "endedBy")
		}
	}
	return endedBy
}

func applyHangup(summary *Summary, events []Event, queueEvents []QueueEvent) {
	joined, _, bridged, abandoned := queueFlags(queueEvents)
	release := findUpstreamRelease(events)
	if release.found {
		summary.HangupSIPStatus = release.sipStatus
	}
	cause := release.cause
	var aiBye, callerEnded bool
	for _, event := range events {
		switch event.Code {
		case EventAIBYESSent:
			aiBye = true
		case EventCallerLegEnded:
			callerEnded = true
		}
	}
	if joined && !bridged && abandoned && !summary.HumanAnswered {
		summary.HangupParty = HangupCaller
		return
	}
	if callerEnded {
		if release.found {
			summary.HangupParty = HangupUpstream
			summary.HangupCause = cause
		} else {
			summary.HangupParty = HangupCaller
		}
		return
	}
	if aiBye && !joined {
		summary.HangupParty = HangupAI
		return
	}
	if summary.HumanAnswered {
		if party := humanHangupParty(events, summary.HumanAnsweredAt); party != "" {
			summary.HangupParty = party
			return
		}
		summary.HangupParty = HangupUnknown
		return
	}
	if release.found {
		summary.HangupParty = HangupUpstream
		summary.HangupCause = cause
		return
	}
	if summary.MissedReason == "ABANDONED_WAITING" {
		summary.HangupParty = HangupCaller
		return
	}
	if summary.HangupCause != "" && upstreamFailures[summary.HangupCause] {
		summary.HangupParty = HangupUpstream
		return
	}
	summary.HangupParty = HangupUnknown
}

func detectAnomalies(summary *Summary, events []Event, queueEvents []QueueEvent) []Anomaly {
	var anomalies []Anomaly
	add := func(code string, at time.Time, text string, evidence map[string]any) {
		if code == "" {
			return
		}
		if evidence == nil {
			evidence = map[string]any{}
		}
		anomalies = append(anomalies, Anomaly{
			CallID: summary.CallID, Code: code, Category: definition(code).Category,
			Stage: definition(code).Stage, Source: definition(code).Source,
			Severity: definition(code).Severity, UserImpact: definition(code).UserImpact,
			OccurredAt: at, Title: definition(code).Title, Summary: text,
			Evidence: evidence, RuleVersion: RuleVersion,
		})
	}

	// A provider quota refusal reaches the log twice: the warning that the
	// session was refused and the error that ends the call. Keep one TPM
	// anomaly per call, preferring the error record's fuller evidence text.
	tpmIndex := -1
	addTPM := func(at time.Time, event Event) {
		message := attrString(event, "message")
		errorText := attrString(event, "error")
		evidence := map[string]any{"message": message, "error": errorText}
		if tpmIndex >= 0 {
			if message == "ai call could not run" && errorText != "" {
				anomalies[tpmIndex].Summary = "模型TPM超过阈值：" + errorText
				anomalies[tpmIndex].Evidence = evidence
			}
			return
		}
		text := "模型TPM超过阈值"
		if errorText != "" {
			text += "：" + errorText
		}
		add(CodeAIModelTPMLimit, at, text, evidence)
		tpmIndex = len(anomalies) - 1
	}

	// Media: the opening can be generated before any RTP, and the first media
	// timestamp is the earliest observable point of the caller's audio path.
	for _, event := range events {
		switch event.Code {
		case EventCallerAudioLevel:
			evidence := map[string]any{
				"callerSpeechMs": attrInt(event, "callerSpeechMs"),
				"callerNoiseMs":  attrInt(event, "callerNoiseMs"),
			}
			level, hasLevel := attrFloat(event, "callerSpeechLevelDb")
			floor, hasFloor := attrFloat(event, "callerNoiseFloorDb")
			if hasLevel {
				evidence["callerSpeechLevelDb"] = level
			}
			if hasFloor {
				evidence["callerNoiseFloorDb"] = floor
			}
			if hasLevel && level < CallerAudioLowDb {
				low := cloneEvidence(evidence)
				low["thresholdDb"] = CallerAudioLowDb
				add(CodeCallerAudioTooQuiet, event.OccurredAt,
					fmt.Sprintf("话机声音太小，ai听不到（主叫语音 %.1f dBFS，低于 %.0f dBFS）",
						level, CallerAudioLowDb),
					low)
			}
			if hasFloor && floor >= CallerNoiseFloorHighDb {
				high := cloneEvidence(evidence)
				high["thresholdDb"] = CallerNoiseFloorHighDb
				add(CodeCallerNoiseFloorHigh, event.OccurredAt,
					fmt.Sprintf("客户上行持续存在底噪（底噪 %.1f dBFS，达到 %.0f dBFS）",
						floor, CallerNoiseFloorHighDb),
					high)
			}
		case EventOpeningBeforeMedia:
			add(CodeMediaNoInboundBeforeOpening, event.OccurredAt,
				"ai开场白说完了，用户没听到",
				map[string]any{"firstMediaMs": summary.FirstMediaMs, "openingAudioMs": summary.OpeningAudioMs})
		case EventMediaNeverStarted:
			add(CodeMediaNeverStarted, event.OccurredAt,
				"AI 30秒听不到话机声音",
				map[string]any{"waitedMs": attrInt(event, "waitedMs")})
		case EventFirstMedia:
			if summary.FirstMediaMs != nil && *summary.FirstMediaMs > FirstMediaSlowMs {
				add(CodeMediaFirstMediaDelay, event.OccurredAt,
					fmt.Sprintf("首媒体延迟 %s", formatMillis(summary.FirstMediaMs)),
					map[string]any{"answerToFirstMediaMs": *summary.FirstMediaMs, "thresholdMs": FirstMediaSlowMs})
			}
		case EventRTP_Summary:
			lost := attrInt(event, "framesLost") + attrInt(event, "framesDroppedRx")
			if lost > 0 {
				add(CodeMediaRTPLoss, event.OccurredAt,
					fmt.Sprintf("媒体丢帧 %d", lost),
					map[string]any{"framesLost": attrInt(event, "framesLost"), "framesDroppedRx": attrInt(event, "framesDroppedRx")})
			}
		case EventProviderNoResponse:
			add(CodeAIProviderNoResponse, event.OccurredAt,
				fmt.Sprintf("provider %dms 内未响应，应用已强制补问", attrInt(event, "waitedMs")),
				map[string]any{"waitedMs": attrInt(event, "waitedMs")})
		case EventProviderError:
			add(CodeAIProviderRecoverableError, event.OccurredAt,
				"provider 返回可恢复错误："+attrString(event, "error"),
				map[string]any{"error": attrString(event, "error")})
		case EventResponseInterrupted:
			add(CodeAIResponseInterrupted, event.OccurredAt, "模型响应被中断", nil)
		case EventToolHandled:
			if attrBool(event, "isGuardRefusal") {
				add(CodeAIToolGuardRefusal, event.OccurredAt,
					"工具调用被流程保护拒绝："+attrString(event, "tool"),
					map[string]any{"tool": attrString(event, "tool"), "isGuardRefusal": true})
			} else if !attrBool(event, "isOk") {
				add(CodeAIToolFailed, event.OccurredAt,
					"工具执行失败："+attrString(event, "tool"),
					map[string]any{"tool": attrString(event, "tool"), "isGuardRefusal": false})
			}
		case EventUnbackedClaim:
			add(CodeAIUnbackedClaim, event.OccurredAt,
				"机器人声称办理（"+attrString(event, "claim")+"）但未调用工具(不一定准确，请人工核实)",
				map[string]any{"claim": attrString(event, "claim"), "turn": attrInt(event, "turn")})
		case EventRClawSync:
			result := attrString(event, "result")
			httpStatus := attrInt(event, "httpStatus")
			if httpStatus != http.StatusOK && (result == "FAILED" || result == "UNKNOWN") {
				count := attrInt(event, "workOrderCount")
				if count == 0 {
					count = attrInt(event, "callbackCount")
				}
				add(CodeRClawSyncFailed, event.OccurredAt,
					fmt.Sprintf("酒店任务平台同步失败：%s（%s）", result, attrString(event, "reason")),
					map[string]any{
						"result": result, "reason": attrString(event, "reason"),
						"httpStatus":     httpStatus,
						"workOrderCount": count,
						"callbackCount":  attrInt(event, "callbackCount"),
					})
			}
		case EventCallbackReconcile:
			add(CodeCallbackReconcileFailed, event.OccurredAt,
				"大模型调用失败："+attrString(event, "error"),
				map[string]any{"error": attrString(event, "error"), "attempt": attrInt(event, "attempt")})
		case EventWorkOrderFailed:
			add(CodeWorkOrderGenerationFailed, event.OccurredAt,
				"工单生成失败："+attrString(event, "error"),
				map[string]any{"error": attrString(event, "error")})
		case EventRecordingNotIngested:
			add(CodeRecordingNotIngested, event.OccurredAt, "录音未入库", nil)
		case EventCallTimeLimit:
			add(CodeCallMaxDuration, event.OccurredAt, "通话达到时长上限", nil)
		case EventTransferFailed:
			text := attrString(event, "message")
			if detail := attrString(event, "error"); detail != "" {
				text += "：" + detail
			}
			add(CodeTransferFailed, event.OccurredAt, text,
				map[string]any{
					"message": attrString(event, "message"),
					"queue":   attrString(event, "queue"),
					"error":   attrString(event, "error"),
				})
		case EventAICWarning:
			message := attrString(event, "message")
			// Older stored events predate the named SILENCE_CLOSING event; the
			// fallback is a normal ending, so neither form is an anomaly.
			if message == silenceClosingMessage {
				continue
			}
			if isModelQuotaWarning(message) {
				addTPM(event.OccurredAt, event)
			} else if message == "media never started" {
				add(CodeMediaNeverStarted, event.OccurredAt,
					"AI 30秒听不到话机声音",
					map[string]any{"message": attrString(event, "message")})
			} else {
				code := CodeUnclassifiedWarning
				if event.Stage == StagePostCall {
					code = CodePostCallWarning
				}
				add(code, event.OccurredAt,
					attrString(event, "message"), map[string]any{"message": attrString(event, "message")})
			}
		case EventAIModelTPMLimit:
			addTPM(event.OccurredAt, event)
		case EventAICError:
			message := attrString(event, "message")
			errorText := attrString(event, "error")
			if message == "ai call could not run" &&
				(errorText == "" || isModelQuotaError(errorText)) {
				addTPM(event.OccurredAt, event)
			} else {
				code := CodeUnclassifiedError
				if event.Stage == StagePostCall {
					code = CodePostCallError
				}
				add(code, event.OccurredAt, message,
					map[string]any{"message": message})
			}
		}
	}

	// A full model-audio queue drops frames that the caller would otherwise
	// hear. The transport logs one line per dropped frame, so the call gets one
	// anomaly carrying the count rather than hundreds of identical rows.
	var audioDropped, stampFailed int
	var firstAudioDrop, firstStampFailure time.Time
	var firstStampError string
	for _, event := range events {
		switch event.Code {
		case EventModelAudioDropped:
			if audioDropped == 0 {
				firstAudioDrop = event.OccurredAt
			}
			audioDropped++
		case EventServiceRestartCall:
			if stampFailed == 0 {
				firstStampFailure = event.OccurredAt
				firstStampError = attrString(event, "error")
			}
			stampFailed++
		}
	}
	if audioDropped > 0 {
		add(CodeModelAudioDropped, firstAudioDrop, "客户听到缺字、断句",
			map[string]any{"count": audioDropped})
	}
	if stampFailed > 0 {
		text := "重启服务导致通话中断"
		if firstStampError != "" {
			text += "：" + firstStampError
		}
		add(CodeServiceRestartCallInterrupted, firstStampFailure, text,
			map[string]any{"count": stampFailed, "error": firstStampError})
	}

	// A provider response that is late but did arrive still deserves its own
	// observation; the provider-no-response rule above covers the forced case.
	if summary.FirstModelReplyMs != nil && *summary.FirstModelReplyMs > FirstModelSlowMs {
		at := time.Time{}
		if summary.FirstModelReplyAt != nil {
			at = *summary.FirstModelReplyAt
		}
		add(CodeAITurnLatencyHigh, at,
			fmt.Sprintf("模型首音延迟 %s", formatMillis(summary.FirstModelReplyMs)),
			map[string]any{"totalMs": *summary.FirstModelReplyMs, "thresholdMs": FirstModelSlowMs})
	}

	// Queue no-offer is a terminal fact, not just a long wait.
	joined, offered, bridged, abandoned := queueFlags(queueEvents)
	queueWait := summary.QueueWaitSec
	if queueWait == 0 && len(queueEvents) > 0 {
		queueWait = lastQueueWaitSec(queueEvents)
	}
	if joined && !offered && abandoned && !bridged && !summary.HumanAnswered {
		at := queueEventTime(queueEvents)
		add(CodeQueueNoOffer, at,
			fmt.Sprintf("转人工后等待 %ds 无人接听，主叫放弃", queueWait),
			map[string]any{"queueWaitSec": queueWait, "offered": false, "abandoned": true})
	}
	if queueWait > QueueWaitSlowSec {
		at := queueEventTime(queueEvents)
		if at.IsZero() {
			at = eventTime(summary.QueueJoinedAt)
		}
		add(CodeQueueWaitLong, at,
			fmt.Sprintf("队列等待 %ds", queueWait),
			map[string]any{"queueWaitSec": queueWait, "thresholdSec": QueueWaitSlowSec})
	}

	// The caller-side cause is emitted by the switch as a PARTY_STATE_CHANGED
	// release, with the final SIP status when the switch knows it. A queue
	// abandonment or a human-answered call must not be re-labelled as an
	// upstream failure merely because a leg ended with one; keep that fact as a
	// separate observation so the switch's view is not hidden.
	if release := findUpstreamRelease(events); release.found {
		evidence := map[string]any{
			"cause": release.cause, "sipStatus": release.sipStatus,
		}
		if release.endedBy != "" {
			evidence["endedBy"] = release.endedBy
		}
		text := upstreamReleaseText(release)
		if (joined && abandoned && !bridged) || summary.HumanAnswered {
			add(CodeSIPUpstreamRelease, release.at, text, evidence)
		} else {
			add(CodeSIPUpstreamFailure, release.at, text, evidence)
		}
	}
	if summary.HangupCause == "SESSION_LIMIT" || summary.HangupCause == "MAX_CALL_DURATION" {
		at := time.Time{}
		if summary.EndedAt != nil {
			at = *summary.EndedAt
		}
		add(CodeCallMaxDuration, at, "通话达到最长时长："+summary.HangupCause,
			map[string]any{"cause": summary.HangupCause})
	}
	// De-duplicate identical code/time pairs, keeping first evidence.
	seen := make(map[string]bool, len(anomalies))
	out := anomalies[:0]
	for _, anomaly := range anomalies {
		key := anomaly.Code + "|" + anomaly.OccurredAt.UTC().Format(time.RFC3339Nano)
		if anomaly.Code == CodeCallMaxDuration || anomaly.Code == CodeTransferFailed {
			key = anomaly.Code
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, anomaly)
	}
	return out
}

func isFinished(cdr *CDR, events []Event, queueEvents []QueueEvent) bool {
	if cdr != nil {
		return true
	}
	joined, _, _, abandoned := queueFlags(queueEvents)
	if joined && !abandoned {
		return false
	}
	for _, event := range events {
		switch event.Code {
		case EventAIBYESSent, EventGoodbyeGraceHangup, EventCallerLegEnded, EventGoodbyeWithoutTool:
			return true
		}
	}
	return abandoned
}

func dataQuality(cdr *CDR, events []Event) string {
	switch {
	case cdr != nil && len(events) > 0:
		return DataQualityFull
	case cdr != nil:
		return DataQualityCDROnly
	case len(events) > 0:
		return DataQualityEventOnly
	default:
		return DataQualityNone
	}
}

func verdict(summary Summary, anomalies []Anomaly, cdr *CDR) string {
	if !summary.IsFinished {
		return VerdictInProgress
	}
	if cdr != nil && len(anomalies) == 0 && summary.EventCount == 0 {
		return VerdictDataIncomplete
	}
	if primary, ok := SelectPrimary(anomalies); ok {
		return VerdictFromPrimary(primary)
	}
	return VerdictNormal
}

func callOutcome(summary Summary, cdr *CDR) string {
	if !summary.IsFinished {
		return OutcomeInProgress
	}
	if summary.HumanAnswered {
		return OutcomeHumanAnswered
	}
	if summary.TransferAttempted {
		return OutcomeTransferMissed
	}
	if summary.PrimaryUserImpact == ImpactOutage {
		return OutcomeFailed
	}
	if cdr != nil {
		switch cdr.Status {
		case "FAILED", "BUSY":
			return OutcomeFailed
		case "NO_ANSWER":
			return OutcomeNoAnswer
		}
		if cdr.BotSec > 0 || cdr.IsContained {
			return OutcomeAIHandled
		}
	}
	return OutcomeOther
}

func slowestStage(summary Summary) (string, int) {
	stage, actual, excess := "", 0, 0
	consider := func(name string, value int, threshold int) {
		if value <= threshold {
			return
		}
		if value-threshold > excess {
			stage, actual, excess = name, value, value-threshold
		}
	}
	if summary.FirstMediaMs != nil {
		consider(SlowestFirstMedia, *summary.FirstMediaMs, FirstMediaSlowMs)
	}
	if summary.FirstModelReplyMs != nil {
		consider(SlowestFirstModel, *summary.FirstModelReplyMs, FirstModelSlowMs)
	}
	consider(SlowestQueueWait, summary.QueueWaitSec*1000, QueueWaitSlowSec*1000)
	return stage, actual
}

func queueFlags(events []QueueEvent) (joined, offered, bridged, abandoned bool) {
	for _, event := range events {
		switch strings.ToUpper(event.Event) {
		case "JOINED":
			joined = true
		case "OFFERED":
			offered = true
		case "BRIDGED":
			bridged = true
		case "ABANDONED":
			abandoned = true
		}
	}
	return
}

func queueEventTime(events []QueueEvent) time.Time {
	var latest time.Time
	for _, event := range events {
		if event.OccurredAt.After(latest) {
			latest = event.OccurredAt
		}
	}
	return latest
}

func lastQueueWaitSec(events []QueueEvent) int {
	last := 0
	for _, event := range events {
		if event.WaitMs > 0 {
			last = event.WaitMs
		}
	}
	return last / 1000
}

var upstreamFailures = map[string]bool{
	"NORMAL_TEMPORARY_FAILURE":  true,
	"RECOVERY_ON_TIMER_EXPIRE":  true,
	"NETWORK_OUT_OF_ORDER":      true,
	"DESTINATION_OUT_OF_ORDER":  true,
	"FACILITY_REJECTED":         true,
	"BEARERCAPABILITY_NOTAVAIL": true,
	"INCOMPATIBLE_DESTINATION":  true,
	"SERVICE_UNAVAILABLE":       true,
	"GATEWAY_DOWN":              true,
	"MANDATORY_IE_MISSING":      true,
	"PROTOCOL_ERROR":            true,
	"MEDIA_TIMEOUT":             true,
	"RTP_TIMEOUT":               true,
	"BOT_BRIDGE_UNCONFIRMED":    true,
}

type upstreamRelease struct {
	cause     string
	sipStatus int
	endedBy   string
	at        time.Time
	found     bool
}

func findUpstreamRelease(events []Event) upstreamRelease {
	for i := len(events) - 1; i >= 0; i-- {
		event := events[i]
		if event.Code != EventPartyStateChanged {
			continue
		}
		cause := attrString(event, "cause")
		sipStatus := attrInt(event, "sipStatus")
		if upstreamFailures[cause] || isUpstreamSIPStatus(sipStatus) {
			return upstreamRelease{
				cause: cause, sipStatus: sipStatus, endedBy: attrString(event, "endedBy"),
				at: event.OccurredAt, found: true,
			}
		}
	}
	return upstreamRelease{}
}

func isUpstreamSIPStatus(status int) bool {
	return status >= 500 || status == 408
}

func upstreamReleaseText(release upstreamRelease) string {
	switch {
	case release.cause != "" && release.sipStatus > 0:
		return fmt.Sprintf("上游 SIP/FS 以 %s（SIP %d）结束", release.cause, release.sipStatus)
	case release.cause != "":
		return "上游 SIP/FS 以 " + release.cause + " 结束"
	case release.sipStatus > 0:
		return fmt.Sprintf("上游 SIP/FS 返回 SIP %d", release.sipStatus)
	default:
		return "上游 SIP/FS 异常结束"
	}
}

func uniqueCodes(anomalies []Anomaly) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(anomalies))
	for _, anomaly := range anomalies {
		if !seen[anomaly.Code] {
			seen[anomaly.Code] = true
			out = append(out, anomaly.Code)
		}
	}
	return out
}

func uniqueCategories(anomalies []Anomaly) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(anomalies))
	for _, anomaly := range anomalies {
		if !seen[anomaly.Category] {
			seen[anomaly.Category] = true
			out = append(out, anomaly.Category)
		}
	}
	return out
}

func hasUserImpact(anomalies []Anomaly) bool {
	for _, anomaly := range anomalies {
		if impactRank(anomaly.UserImpact) >= impactRank(ImpactExperience) {
			return true
		}
	}
	return false
}

func hasBackofficeImpact(anomalies []Anomaly) bool {
	for _, anomaly := range anomalies {
		if anomaly.UserImpact == ImpactBackoffice {
			return true
		}
	}
	return false
}

func attrString(event Event, key string) string {
	if event.Attributes == nil {
		return ""
	}
	return valueString(event.Attributes[key])
}

func attrInt(event Event, key string) int {
	if event.Attributes == nil {
		return 0
	}
	return valueInt(event.Attributes[key])
}

func attrFloat(event Event, key string) (float64, bool) {
	if event.Attributes == nil {
		return 0, false
	}
	value, ok := event.Attributes[key]
	if !ok || value == nil {
		return 0, false
	}
	return valueFloat(value), true
}

func cloneEvidence(source map[string]any) map[string]any {
	out := make(map[string]any, len(source)+1)
	for key, value := range source {
		out[key] = value
	}
	return out
}

func floatPtr(value float64) *float64 {
	return &value
}

func attrBool(event Event, key string) bool {
	if event.Attributes == nil {
		return false
	}
	return valueBool(event.Attributes[key])
}

func timePtr(value time.Time) *time.Time {
	if value.IsZero() {
		return nil
	}
	value = value.UTC()
	return &value
}

func eventTime(value *time.Time) time.Time {
	if value == nil {
		return time.Time{}
	}
	return *value
}

func formatMillis(value *int) string {
	if value == nil {
		return "未知"
	}
	return fmt.Sprintf("%.1fs", float64(*value)/1000)
}
