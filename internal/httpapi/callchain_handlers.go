// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/callchain"
)

// ListCallChain searches the persisted call-chain projection.
func (s *Server) ListCallChain(w http.ResponseWriter, r *http.Request, params api.ListCallChainParams) {
	if s.callChain == nil {
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "call chain is not configured", nil)
		return
	}
	items, total, err := s.callChain.ListSummaries(r.Context(), callChainFilter(params))
	if err != nil {
		slog.ErrorContext(r.Context(), "cannot list call chains", "error", err)
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot list call chains", nil)
		return
	}
	out := make([]api.CallChainSummary, 0, len(items))
	for _, item := range items {
		out = append(out, apiCallChainSummary(item))
	}
	writeJSON(w, http.StatusOK, api.CallChainList{Items: out, Total: int(total)})
}

// GetCallChainStats returns the distributions and latency aggregates over a
// selected call-start window.
func (s *Server) GetCallChainStats(w http.ResponseWriter, r *http.Request, params api.GetCallChainStatsParams) {
	if s.callChain == nil {
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "call chain is not configured", nil)
		return
	}
	stats, err := s.callChain.Stats(r.Context(), callChainStatsFilter(params))
	if err != nil {
		slog.ErrorContext(r.Context(), "cannot aggregate call chains", "error", err)
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot aggregate call chains", nil)
		return
	}
	writeJSON(w, http.StatusOK, apiCallChainStats(stats))
}

// GetCallChain returns the summary, stored anomalies and, unless disabled by
// the caller, the ordered events and the link-port table. The optional parts
// are separate so the detail screen can paint the diagnosis first and load the
// slow viewer-backed port table and the event list on demand.
func (s *Server) GetCallChain(w http.ResponseWriter, r *http.Request, callID uuid.UUID, params api.GetCallChainParams) {
	if s.callChain == nil {
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "call chain is not configured", nil)
		return
	}
	includeEvents := params.IncludeEvents == nil || *params.IncludeEvents
	includePortFlow := params.IncludePortFlow == nil || *params.IncludePortFlow
	summary, err := s.callChain.GetSummary(r.Context(), callID)
	if err != nil {
		if errors.Is(err, callchain.ErrNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "no such call chain", nil)
			return
		}
		slog.ErrorContext(r.Context(), "cannot read call chain", "error", err, "callId", callID)
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot read call chain", nil)
		return
	}
	outEvents := make([]api.CallChainEvent, 0)
	if includeEvents {
		events, err := s.callChain.LoadEvents(r.Context(), callID)
		if err != nil {
			slog.ErrorContext(r.Context(), "cannot read call chain events", "error", err, "callId", callID)
			writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot read call chain events", nil)
			return
		}
		outEvents = make([]api.CallChainEvent, 0, len(events))
		for _, event := range events {
			if callchain.IsIgnoredEvent(event) {
				continue
			}
			outEvents = append(outEvents, apiCallChainEvent(event))
		}
	}
	anomalies, err := s.callChain.ListAnomalies(r.Context(), callID)
	if err != nil {
		slog.ErrorContext(r.Context(), "cannot read call chain anomalies", "error", err, "callId", callID)
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot read call chain anomalies", nil)
		return
	}
	outAnomalies := make([]api.CallChainAnomaly, 0, len(anomalies))
	for _, anomaly := range anomalies {
		if callchain.IsIgnoredAnomaly(anomaly) {
			continue
		}
		outAnomalies = append(outAnomalies, apiCallChainAnomaly(anomaly))
	}
	var portFlow *api.CallChainPortFlow
	if includePortFlow {
		flow := api.CallChainPortFlow{Rows: []api.CallChainPortRow{}, Warnings: []string{}}
		if s.callChainPortFlow == nil {
			flow.Warnings = append(flow.Warnings, "未配置 SIP/RTP 链路端口数据源。")
		} else {
			loaded, err := s.callChainPortFlow.Load(r.Context(), callID)
			if err != nil {
				slog.WarnContext(r.Context(), "cannot read call-chain port flow",
					"error", err, "callId", callID)
				flow.Warnings = append(flow.Warnings, "读取 SIP/RTP 链路端口失败，请检查日志查看器。")
			} else {
				flow = apiCallChainPortFlow(loaded)
			}
		}
		portFlow = &flow
	}
	writeJSON(w, http.StatusOK, api.CallChainDetail{
		Summary:   apiCallChainSummary(summary),
		Events:    outEvents,
		Anomalies: outAnomalies,
		PortFlow:  portFlow,
	})
}

func callChainFilter(params api.ListCallChainParams) callchain.Filter {
	return callchain.Filter{
		From: params.From, To: params.To, CallID: params.CallID,
		SIPCallID: stringOr(params.SIPCallID), Number: stringOr(params.Number),
		Caller: stringOr(params.Caller), Callee: stringOr(params.Callee),
		Callers: callChainValues(params.Callers), Callees: callChainValues(params.Callees),
		DID: stringOr(params.DID), QueueID: params.QueueID, AgentID: params.AgentID,
		CallType: stringOr(params.CallType), Status: stringOr(params.Status),
		Outcome: stringOr(params.Outcome), Verdict: stringOr(params.Verdict),
		HangupParty:       stringOr(params.HangupParty),
		PrimaryIssueCodes: callChainIssueCodes(params),
		AnomalyCode:       stringOr(params.AnomalyCode), AnomalyCategory: stringOr(params.AnomalyCategory),
		Severity:      stringOr(params.Severity),
		IsTransferred: params.IsTransferred, IsHumanAnswered: params.IsHumanAnswered,
		HasUserImpact: params.HasUserImpact, HasBackofficeImpact: params.HasBackofficeImpact,
		HasError: params.HasError, HasWarningOnly: params.HasWarningOnly,
		MinFirstMediaMs: params.MinFirstMediaMs, MinFirstModelMs: params.MinFirstModelMs,
		MinQueueWaitSec: params.MinQueueWaitSec,
		Limit:           intOr(params.Limit, 50), Offset: intOr(params.Offset, 0),
	}
}

func callChainStatsFilter(params api.GetCallChainStatsParams) callchain.Filter {
	codes := make([]string, 0)
	if params.PrimaryIssueCodes != nil {
		for _, code := range *params.PrimaryIssueCodes {
			if code != "" {
				codes = append(codes, code)
			}
		}
	}
	if code := stringOr(params.PrimaryIssueCode); code != "" {
		codes = append(codes, code)
	}
	return callchain.Filter{
		From: params.From, To: params.To, CallID: params.CallID,
		SIPCallID: stringOr(params.SIPCallID), Number: stringOr(params.Number),
		Caller: stringOr(params.Caller), Callee: stringOr(params.Callee),
		Callers: callChainValues(params.Callers), Callees: callChainValues(params.Callees),
		DID: stringOr(params.DID), QueueID: params.QueueID, AgentID: params.AgentID,
		CallType: stringOr(params.CallType), Status: stringOr(params.Status),
		Outcome: stringOr(params.Outcome), Verdict: stringOr(params.Verdict),
		HangupParty: stringOr(params.HangupParty), PrimaryIssueCodes: codes,
		AnomalyCode: stringOr(params.AnomalyCode), AnomalyCategory: stringOr(params.AnomalyCategory),
		Severity:      stringOr(params.Severity),
		IsTransferred: params.IsTransferred, IsHumanAnswered: params.IsHumanAnswered,
		HasUserImpact: params.HasUserImpact, HasBackofficeImpact: params.HasBackofficeImpact,
		HasError: params.HasError, HasWarningOnly: params.HasWarningOnly,
		MinFirstMediaMs: params.MinFirstMediaMs, MinFirstModelMs: params.MinFirstModelMs,
		MinQueueWaitSec: params.MinQueueWaitSec,
	}
}

func callChainValues(values *[]string) []string {
	out := make([]string, 0)
	if values == nil {
		return out
	}
	for _, value := range *values {
		if value != "" {
			out = append(out, value)
		}
	}
	return out
}

func callChainIssueCodes(params api.ListCallChainParams) []string {
	codes := make([]string, 0)
	if params.PrimaryIssueCodes != nil {
		for _, code := range *params.PrimaryIssueCodes {
			if code != "" {
				codes = append(codes, code)
			}
		}
	}
	if code := stringOr(params.PrimaryIssueCode); code != "" {
		codes = append(codes, code)
	}
	return codes
}

func apiCallChainSummary(summary callchain.Summary) api.CallChainSummary {
	return api.CallChainSummary{
		CallID: summary.CallID, StartedAt: summary.StartedAt, AnsweredAt: summary.AnsweredAt,
		EndedAt: summary.EndedAt, CallType: callChainStringPtr(summary.CallType),
		FromNumber: callChainStringPtr(summary.FromNumber),
		ToNumber:   callChainStringPtr(summary.ToNumber),
		DID:        callChainStringPtr(summary.DID),
		SIPCallID:  callChainStringPtr(summary.SIPCallID),
		Language:   callChainStringPtr(summary.Language),
		FlowID:     summary.FlowID, QueueID: summary.QueueID,
		AgentIDs:       callChainUUIDSlicePtr(summary.AgentIDs),
		PrimaryAgentID: summary.PrimaryAgentID,
		Status:         callChainStringPtr(summary.Status), Outcome: summary.Outcome,
		IsFinished: summary.IsFinished, IsContained: callChainBoolPtr(summary.IsContained),
		MissedReason:      callChainStringPtr(summary.MissedReason),
		HangupParty:       callChainStringPtr(summary.HangupParty),
		HangupCause:       callChainStringPtr(summary.HangupCause),
		HangupSIPStatus:   intPtr(summary.HangupSIPStatus),
		TransferAttempted: callChainBoolPtr(summary.TransferAttempted),
		HumanAnswered:     callChainBoolPtr(summary.HumanAnswered),
		HumanAnsweredAt:   summary.HumanAnsweredAt, QueueJoinedAt: summary.QueueJoinedAt,
		QueueWaitSec: intPtr(summary.QueueWaitSec), BotSec: intPtr(summary.BotSec),
		TalkSec: intPtr(summary.TalkSec), TotalSec: intPtr(summary.TotalSec),
		RingSec:      intPtr(summary.RingSec),
		FirstMediaAt: summary.FirstMediaAt, FirstMediaMs: summary.FirstMediaMs,
		FirstCallerSpeechAt:  summary.FirstCallerSpeechAt,
		CallerSpeechLevelDB:  callChainFloat32Ptr(summary.CallerSpeechLevelDb),
		CallerNoiseFloorDB:   callChainFloat32Ptr(summary.CallerNoiseFloorDb),
		OpeningAudioAt:       summary.OpeningAudioAt,
		OpeningAudioMs:       summary.OpeningAudioMs,
		FirstModelResponseAt: summary.FirstModelResponseAt,
		FirstModelReplyAt:    summary.FirstModelReplyAt,
		FirstModelReplyMs:    summary.FirstModelReplyMs,
		Verdict:              summary.Verdict,
		PrimaryIssueCode:     callChainStringPtr(summary.PrimaryIssueCode),
		PrimaryIssueText:     callChainStringPtr(summary.PrimaryIssueText),
		PrimaryProblemStage:  callChainStringPtr(summary.PrimaryProblemStage),
		PrimaryProblemDomain: callChainStringPtr(summary.PrimaryProblemDomain),
		PrimaryUserImpact:    callChainStringPtr(summary.PrimaryUserImpact),
		PrimaryConfidence:    callChainStringPtr(summary.PrimaryConfidence),
		PrimaryEvidence:      callChainMapPtr(summary.PrimaryEvidence),
		AbnormalCount:        summary.AbnormalCount,
		WarnCount:            intPtr(summary.WarnCount),
		ErrorCount:           intPtr(summary.ErrorCount),
		HighestSeverity:      callChainStringPtr(summary.HighestSeverity),
		AbnormalCodes:        callChainStringSlicePtr(summary.AbnormalCodes),
		AbnormalCategories:   callChainStringSlicePtr(summary.AbnormalCategories),
		HasUserImpact:        summary.HasUserImpact,
		HasBackofficeImpact:  summary.HasBackofficeImpact,
		SlowestStage:         callChainStringPtr(summary.SlowestStage),
		SlowestMs:            intPtr(summary.SlowestMs), DataQuality: summary.DataQuality,
		EventCount: summary.EventCount, HasCDR: callChainBoolPtr(summary.HasCDR),
		HasRecording: callChainBoolPtr(summary.HasRecording),
	}
}

func apiCallChainEvent(event callchain.Event) api.CallChainEvent {
	return api.CallChainEvent{
		OccurredAt: event.OccurredAt, Stage: event.Stage, EventCode: event.Code,
		Source: event.Source, Actor: callChainStringPtr(event.Actor),
		SourceRole: callChainStringPtr(event.SourceRole),
		TargetRole: callChainStringPtr(event.TargetRole),
		Transport:  callChainStringPtr(event.Transport),
		Protocol:   callChainStringPtr(event.Protocol),
		Status:     callChainStringPtr(event.Status),
		Leg:        callChainStringPtr(event.Leg),
		PartyID:    callChainStringPtr(event.PartyID),
		ChannelID:  callChainStringPtr(event.ChannelID),
		QueueID:    event.QueueID, AgentID: event.AgentID, DurationMs: event.DurationMs,
		Attributes: callChainMapPtr(event.Attributes), RawRef: callChainMapPtr(event.Raw),
	}
}

func apiCallChainAnomaly(anomaly callchain.Anomaly) api.CallChainAnomaly {
	return api.CallChainAnomaly{
		Code: anomaly.Code, Category: anomaly.Category,
		Stage: anomaly.Stage, Source: anomaly.Source, Severity: anomaly.Severity,
		UserImpact: anomaly.UserImpact, OccurredAt: anomaly.OccurredAt,
		Title: anomaly.Title, Summary: anomaly.Summary,
		Evidence:    callChainMapPtr(anomaly.Evidence),
		RuleVersion: callChainStringPtr(anomaly.RuleVersion),
	}
}

func apiCallChainPortFlow(flow callchain.PortFlow) api.CallChainPortFlow {
	rows := make([]api.CallChainPortRow, 0, len(flow.Rows))
	for _, row := range flow.Rows {
		rows = append(rows, api.CallChainPortRow{
			OccurredAt:         row.OccurredAt,
			Leg:                api.CallChainPortRowLeg(row.Leg),
			Protocol:           api.CallChainPortRowProtocol(row.Protocol),
			SourceAddress:      row.SourceAddress,
			SourcePort:         row.SourcePort,
			Direction:          api.CallChainPortRowDirection(row.Direction),
			DestinationAddress: row.DestinationAddress,
			DestinationPort:    row.DestinationPort,
			Content:            row.Content,
			Note:               row.Note,
		})
	}
	warnings := append([]string(nil), flow.Warnings...)
	if warnings == nil {
		warnings = []string{}
	}
	return api.CallChainPortFlow{Rows: rows, Warnings: warnings}
}

func apiCallChainStats(stats callchain.Stats) api.CallChainStats {
	return api.CallChainStats{
		Total: stats.Total, Verdicts: callChainIntMapPtr(stats.Verdicts),
		Outcomes:          callChainIntMapPtr(stats.Outcomes),
		HangupParties:     callChainIntMapPtr(stats.HangupParties),
		PrimaryIssues:     callChainIntMapPtr(stats.PrimaryIssues),
		AnomalyCategories: callChainIntMapPtr(stats.AnomalyCategories),
		AnomalyCodes:      callChainIntMapPtr(stats.AnomalyCodes),
		Severities:        callChainIntMapPtr(stats.Severities),
		Callers:           callChainIntMapPtr(stats.Callers),
		Callees:           callChainIntMapPtr(stats.Callees),
		ErrorCalls:        callChainIntPtr(stats.ErrorCalls),
		WarnCalls:         callChainIntPtr(stats.WarnCalls),
		AvgFirstMediaMs:   callChainFloat32Ptr(stats.AvgFirstMediaMs),
		P95FirstMediaMs:   callChainFloat32Ptr(stats.P95FirstMediaMs),
		AvgFirstModelMs:   callChainFloat32Ptr(stats.AvgFirstModelMs),
		P95FirstModelMs:   callChainFloat32Ptr(stats.P95FirstModelMs),
		AvgBotSec:         callChainFloat32Ptr(stats.AvgBotSec),
		AvgTalkSec:        callChainFloat32Ptr(stats.AvgTalkSec),
		AvgQueueWaitSec:   callChainFloat32Ptr(stats.AvgQueueWaitSec),
		P95QueueWaitSec:   callChainFloat32Ptr(stats.P95QueueWaitSec),
		AvgTotalSec:       callChainFloat32Ptr(stats.AvgTotalSec),
	}
}

func callChainIntPtr(value int) *int { return &value }

func callChainStringPtr(value string) *string { return &value }

func callChainBoolPtr(value bool) *bool { return &value }

func callChainMapPtr(value map[string]any) *map[string]any {
	if value == nil {
		return nil
	}
	return &value
}

func callChainStringSlicePtr(value []string) *[]string {
	if value == nil {
		value = []string{}
	}
	return &value
}

func callChainUUIDSlicePtr(value []uuid.UUID) *[]uuid.UUID {
	if value == nil {
		value = []uuid.UUID{}
	}
	return &value
}

func callChainIntMapPtr(value map[string]int) *map[string]int {
	if value == nil {
		value = map[string]int{}
	}
	return &value
}

func callChainFloat32Ptr(value *float64) *float32 {
	if value == nil {
		return nil
	}
	out := float32(*value)
	return &out
}
