// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

// ListCallbackReconciliations pages the durable post-call reconciliation jobs.
func (s *Server) ListCallbackReconciliations(w http.ResponseWriter, r *http.Request, params api.ListCallbackReconciliationsParams) {
	filter := store.CallbackReconciliationFilter{
		CallID:              params.CallID,
		HasCreatedCallbacks: params.HasCreatedCallbacks,
		Limit:               intOr(params.Limit, 50),
		Offset:              intOr(params.Offset, 0),
	}
	if params.Status != nil {
		filter.Status = string(*params.Status)
	}
	if params.From != nil {
		filter.From = *params.From
	}
	if params.To != nil {
		filter.To = *params.To
	}
	if !filter.From.IsZero() && !filter.To.IsZero() && !filter.From.Before(filter.To) {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "from must be before to", map[string]any{"field": "from"})
		return
	}

	rows, total, err := s.ledger.ListCallbackReconciliations(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot list callback reconciliations", nil)
		return
	}
	items := make([]api.CallbackReconciliationSummary, 0, len(rows))
	for _, row := range rows {
		items = append(items, callbackReconciliationSummaryOf(row))
	}
	writeJSON(w, http.StatusOK, api.CallbackReconciliationList{Items: items, Total: int(total)})
}

// GetCallbackReconciliation returns every stored field of one reconciliation job.
func (s *Server) GetCallbackReconciliation(w http.ResponseWriter, r *http.Request, callID uuid.UUID) {
	row, err := s.ledger.GetCallbackReconciliation(r.Context(), callID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, http.StatusNotFound, CodeNotFound, "no such callback reconciliation", nil)
			return
		}
		writeError(w, http.StatusInternalServerError, CodeStorageDown, "cannot read callback reconciliation", nil)
		return
	}
	writeJSON(w, http.StatusOK, callbackReconciliationDetailOf(row))
}

func callbackReconciliationSummaryOf(row store.CallbackReconciliation) api.CallbackReconciliationSummary {
	return api.CallbackReconciliationSummary{
		Attempts:      row.Attempts,
		CallID:        row.CallID,
		CompletedAt:   row.CompletedAt,
		CreatedAt:     row.CreatedAt,
		CreatedCount:  row.CreatedCount,
		ExistingCount: row.ExistingCount,
		ExpectedCount: row.ExpectedCount,
		LastError:     row.LastError,
		Model:         row.Model,
		Status:        api.CallbackReconciliationStatus(row.Status),
	}
}

func callbackReconciliationDetailOf(row store.CallbackReconciliation) api.CallbackReconciliationDetail {
	detail := api.CallbackReconciliationDetail{
		Attempts:           row.Attempts,
		CallID:             row.CallID,
		ClaimToken:         row.ClaimToken,
		CompletedAt:        row.CompletedAt,
		CreatedAt:          row.CreatedAt,
		CreatedCallbackIDs: row.CreatedCallbackIDs,
		CreatedCount:       row.CreatedCount,
		ExistingCount:      row.ExistingCount,
		ExpectedCount:      row.ExpectedCount,
		FlowRevisionID:     row.FlowRevisionID,
		LastError:          row.LastError,
		LeaseUntil:         row.LeaseUntil,
		Model:              row.Model,
		NextAttemptAt:      row.NextAttemptAt,
		PromptVersion:      row.PromptVersion,
		StartedAt:          row.StartedAt,
		Status:             api.CallbackReconciliationStatus(row.Status),
		WorkerID:           row.WorkerID,
		ModelAttempts:      make([]api.CallbackReconciliationAttempt, 0, len(row.ModelAttempts)),
	}
	for _, attempt := range row.ModelAttempts {
		converted := api.CallbackReconciliationAttempt{
			Attempt:     attempt.Attempt,
			Status:      api.CallbackReconciliationAttemptStatus(attempt.Status),
			WorkerID:    attempt.WorkerID,
			StartedAt:   attempt.StartedAt,
			CompletedAt: attempt.CompletedAt,
			Error:       attempt.Error,
			RawOutput:   attempt.RawOutput,
		}
		if len(attempt.ModelInput) > 0 {
			var input map[string]any
			if err := json.Unmarshal(attempt.ModelInput, &input); err == nil {
				converted.ModelInput = &input
			}
		}
		detail.ModelAttempts = append(detail.ModelAttempts, converted)
	}
	if row.ModelOutput != nil {
		detail.ModelOutput = &row.ModelOutput
	}
	if row.ModelInput != nil {
		detail.ModelInput = &row.ModelInput
	}
	return detail
}
