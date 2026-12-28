// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/callaudit"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

// GetCallAuditSettings returns the notification configuration.
func (s *Server) GetCallAuditSettings(w http.ResponseWriter, r *http.Request) {
	if s.callAudits == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "call audits are unavailable", nil)
		return
	}
	settings, err := s.callAudits.Settings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot read call-audit settings", nil)
		return
	}
	writeJSON(w, http.StatusOK, apiCallAuditSettings(settings))
}

// UpdateCallAuditSettings replaces the notification configuration.
func (s *Server) UpdateCallAuditSettings(w http.ResponseWriter, r *http.Request) {
	if s.callAudits == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "call audits are unavailable", nil)
		return
	}
	var in api.CallAuditSettingsWrite
	if !decode(w, r, &in) {
		return
	}
	settings := store.CallAuditSettings{
		IsNotifyEnabled: in.IsNotifyEnabled,
		ChannelCode:     in.ChannelCode,
		TargetType:      string(in.TargetType),
		Recipients:      callaudit.CleanRecipients(in.Recipients),
	}
	if err := callaudit.ValidateSettings(settings); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, err.Error(), nil)
		return
	}
	if in.IsAuditEnabled != nil {
		settings.IsAuditEnabled = *in.IsAuditEnabled
	} else {
		current, err := s.callAudits.Settings(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot read call-audit settings", nil)
			return
		}
		settings.IsAuditEnabled = current.IsAuditEnabled
	}
	saved, err := s.callAudits.SaveSettings(r.Context(), settings)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot save call-audit settings", nil)
		return
	}
	writeJSON(w, http.StatusOK, apiCallAuditSettings(saved))
}

// ListCallAudits pages stored audits.
func (s *Server) ListCallAudits(w http.ResponseWriter, r *http.Request, params api.ListCallAuditsParams) {
	if s.callAudits == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "call audits are unavailable", nil)
		return
	}
	filter, ok := callAuditFilter(w, params.From, params.To, uuidPtr(params.CallID), params.FlowID, params.Status, params.NextAction, params.IsActionRequired)
	if !ok {
		return
	}
	filter.Limit = intOr(params.Limit, 50)
	filter.Offset = intOr(params.Offset, 0)
	rows, total, err := s.callAudits.List(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot list call audits", nil)
		return
	}
	items := make([]api.CallAuditSummary, 0, len(rows))
	for _, row := range rows {
		items = append(items, apiCallAuditSummary(row))
	}
	writeJSON(w, http.StatusOK, api.CallAuditList{Items: items, Total: total})
}

// GetCallAuditStats aggregates stored audits.
func (s *Server) GetCallAuditStats(w http.ResponseWriter, r *http.Request, params api.GetCallAuditStatsParams) {
	if s.callAudits == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "call audits are unavailable", nil)
		return
	}
	filter, ok := callAuditFilter(w, params.From, params.To, uuidPtr(params.CallID), params.FlowID, params.Status, params.NextAction, params.IsActionRequired)
	if !ok {
		return
	}
	stats, err := s.callAudits.Stats(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot aggregate call audits", nil)
		return
	}
	writeJSON(w, http.StatusOK, api.CallAuditStats{
		Total: stats.Total, Completed: stats.Completed, FailedQuality: stats.FailedQuality,
		NotifyAttempted: stats.NotifyAttempted, NotifySucceeded: stats.NotifySucceeded,
		AvgDurationMs: stats.AvgDurationMs, Actions: stats.Actions, Issues: stats.Issues,
	})
}

// GetCallAudit returns one stored audit.
func (s *Server) GetCallAudit(w http.ResponseWriter, r *http.Request, callID uuid.UUID) {
	if s.callAudits == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "call audits are unavailable", nil)
		return
	}
	row, err := s.callAudits.Get(r.Context(), callID)
	if err != nil {
		if errors.Is(err, store.ErrCallAuditNotFound) {
			writeError(w, http.StatusNotFound, CodeNotFound, "no such call audit", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot read call audit", nil)
		return
	}
	writeJSON(w, http.StatusOK, apiCallAuditDetail(row))
}

func uuidPtr(id *uuid.UUID) *uuid.UUID { return id }

func callAuditFilter(w http.ResponseWriter, from, to *time.Time, callID, flowID *uuid.UUID, status *api.CallAuditStatus, action *api.CallAuditNextAction, isActionRequired *bool) (store.CallAuditListFilter, bool) {
	filter := store.CallAuditListFilter{From: from, To: to, CallID: callID, FlowID: flowID, IsActionRequired: isActionRequired}
	if status != nil {
		filter.Status = string(*status)
	}
	if action != nil {
		filter.NextAction = string(*action)
	}
	if filter.From != nil && filter.To != nil && !filter.From.Before(*filter.To) {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "from must be before to", map[string]any{"field": "from"})
		return store.CallAuditListFilter{}, false
	}
	return filter, true
}

func apiCallAuditSettings(in store.CallAuditSettings) api.CallAuditSettings {
	recipients := in.Recipients
	if recipients == nil {
		recipients = []string{}
	}
	return api.CallAuditSettings{
		IsAuditEnabled: in.IsAuditEnabled, IsNotifyEnabled: in.IsNotifyEnabled, ChannelCode: in.ChannelCode,
		TargetType: api.CallAuditTargetType(in.TargetType), Recipients: recipients, UpdatedAt: in.UpdatedAt,
	}
}

func apiCallAuditSummary(row store.CallAuditJob) api.CallAuditSummary {
	return api.CallAuditSummary{
		CallID: row.CallID, Status: api.CallAuditStatus(row.Status), Attempts: row.Attempts,
		FlowName: row.FlowName, FromNumber: row.FromNumber, StartedAtCall: row.StartedAtCall, NextAction: row.NextAction,
		NextActionLabel: row.NextActionLabel, Priority: row.Priority, Emotion: row.Emotion,
		IsQualityPassed: row.IsQualityPassed, DurationMs: row.DurationMs, SkipReason: row.SkipReason,
		LastError: row.LastError, NotifyStatus: row.NotifyStatus, NotifyError: row.NotifyError,
		CreatedAt: row.CreatedAt, CompletedAt: row.CompletedAt,
	}
}

func apiCallAuditDetail(row store.CallAuditJob) api.CallAuditDetail {
	summary := apiCallAuditSummary(row)
	detail := api.CallAuditDetail{
		CallID: summary.CallID, Status: summary.Status, Attempts: summary.Attempts,
		FlowName: summary.FlowName, FromNumber: summary.FromNumber, StartedAtCall: summary.StartedAtCall, NextAction: summary.NextAction,
		NextActionLabel: summary.NextActionLabel, Priority: summary.Priority, Emotion: summary.Emotion,
		IsQualityPassed: summary.IsQualityPassed, DurationMs: summary.DurationMs, SkipReason: summary.SkipReason,
		LastError: summary.LastError, NotifyStatus: summary.NotifyStatus, NotifyError: summary.NotifyError,
		CreatedAt: summary.CreatedAt, CompletedAt: summary.CompletedAt, FlowRevisionID: row.FlowRevisionID,
		Model: row.Model, Issues: []api.CallAuditIssue{},
		NotifyTitle: row.NotifyTitle, NotifyText: row.NotifyText,
	}
	if input := jsonObject(row.ModelInput); input != nil {
		detail.ModelInput = &input
	}
	if output := jsonObject(row.ModelOutput); output != nil {
		detail.ModelOutput = &output
	}
	if len(row.Answers) > 0 {
		var answers map[string]string
		if json.Unmarshal(row.Answers, &answers) == nil {
			detail.Answers = &answers
		}
	}
	if len(row.Issues) > 0 {
		_ = json.Unmarshal(row.Issues, &detail.Issues)
		if detail.Issues == nil {
			detail.Issues = []api.CallAuditIssue{}
		}
	}
	return detail
}

func jsonObject(raw json.RawMessage) map[string]interface{} {
	if len(raw) == 0 {
		return nil
	}
	var out map[string]interface{}
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}
