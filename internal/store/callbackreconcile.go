// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

var ErrCallbackReconcileClaimLost = errors.New("store: callback reconciliation claim was superseded")

type CallbackReconcileClaim struct {
	CallID         uuid.UUID
	ClaimToken     uuid.UUID
	Attempts       int
	FlowRevisionID *uuid.UUID
}

type CallbackReconcileResult struct {
	FlowRevisionID  uuid.UUID
	PromptVersion   string
	Model           string
	ExpectedCount   int
	ExistingCount   int
	ModelInput      []byte
	ModelOutput     []byte
	PhoneNumber     string
	QueueID         *uuid.UUID
	MissingMessages []string
}

// CallbackReconciliation is one durable post-call reconciliation job as read
// by the administrative API. ModelOutput is the validated JSON answer that
// decided what to create; nil means the call was skipped before a model run.
type CallbackReconciliation struct {
	CallID             uuid.UUID      `json:"callId"`
	Status             string         `json:"status"`
	Attempts           int            `json:"attempts"`
	NextAttemptAt      time.Time      `json:"nextAttemptAt"`
	WorkerID           string         `json:"workerId"`
	ClaimToken         *uuid.UUID     `json:"claimToken,omitempty"`
	LeaseUntil         *time.Time     `json:"leaseUntil,omitempty"`
	FlowRevisionID     *uuid.UUID     `json:"flowRevisionId,omitempty"`
	PromptVersion      string         `json:"promptVersion"`
	Model              string         `json:"model"`
	ExpectedCount      int            `json:"expectedCount"`
	ExistingCount      int            `json:"existingCount"`
	CreatedCount       int            `json:"createdCount"`
	CreatedCallbackIDs []uuid.UUID    `json:"createdCallbackIds"`
	ModelInput         map[string]any `json:"modelInput,omitempty"`
	ModelOutput        map[string]any `json:"modelOutput,omitempty"`
	LastError          string         `json:"lastError"`
	CreatedAt          time.Time      `json:"createdAt"`
	StartedAt          *time.Time     `json:"startedAt,omitempty"`
	CompletedAt        *time.Time     `json:"completedAt,omitempty"`
}

type CallbackReconciliationFilter struct {
	Status              string
	CallID              *uuid.UUID
	HasCreatedCallbacks *bool
	From                time.Time
	To                  time.Time
	Limit               int
	Offset              int
}

func (l *LedgerStore) ListCallbackReconciliations(ctx context.Context, filter CallbackReconciliationFilter) ([]CallbackReconciliation, int64, error) {
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	count, err := l.q.CountCallbackReconciliations(ctx, queries.CountCallbackReconciliationsParams{
		Status: filter.Status, CallID: filter.CallID, HasCreatedCallbacks: filter.HasCreatedCallbacks,
		FromAt: stampOrNull(filter.From), ToAt: stampOrNull(filter.To),
	})
	if err != nil {
		return nil, 0, err
	}
	rows, err := l.q.ListCallbackReconciliations(ctx, queries.ListCallbackReconciliationsParams{
		Status: filter.Status, CallID: filter.CallID, HasCreatedCallbacks: filter.HasCreatedCallbacks,
		FromAt: stampOrNull(filter.From), ToAt: stampOrNull(filter.To),
		PageLimit: int32(filter.Limit), PageOffset: int32(filter.Offset),
	})
	if err != nil {
		return nil, 0, err
	}
	out := make([]CallbackReconciliation, 0, len(rows))
	for _, row := range rows {
		out = append(out, callbackReconciliationFromRow(row))
	}
	return out, count, nil
}

func (l *LedgerStore) GetCallbackReconciliation(ctx context.Context, callID uuid.UUID) (CallbackReconciliation, error) {
	row, err := l.q.GetCallbackReconciliation(ctx, callID)
	if err != nil {
		return CallbackReconciliation{}, err
	}
	return callbackReconciliationFromRow(row), nil
}

func callbackReconciliationFromRow(row queries.CallbackReconcileJob) CallbackReconciliation {
	out := CallbackReconciliation{
		CallID: row.CallID, Status: row.Status, Attempts: int(row.Attempts), NextAttemptAt: row.NextAttemptAt.Time,
		WorkerID: row.WorkerID, ClaimToken: row.ClaimToken, LeaseUntil: timeOrNil(row.LeaseUntil),
		FlowRevisionID: row.FlowRevisionID, PromptVersion: row.PromptVersion, Model: row.Model,
		ExpectedCount: int(row.ExpectedCount), ExistingCount: int(row.ExistingCount), CreatedCount: int(row.CreatedCount),
		CreatedCallbackIDs: row.CreatedCallbackIDs, LastError: row.LastError, CreatedAt: row.CreatedAt.Time,
		StartedAt: timeOrNil(row.StartedAt), CompletedAt: timeOrNil(row.CompletedAt),
	}
	if len(row.ModelOutput) > 0 {
		_ = json.Unmarshal(row.ModelOutput, &out.ModelOutput)
	}
	if len(row.ModelInput) > 0 {
		_ = json.Unmarshal(row.ModelInput, &out.ModelInput)
	}
	return out
}

func (l *LedgerStore) EnqueueCallbackReconcile(ctx context.Context, callID uuid.UUID) error {
	return l.q.EnqueueCallbackReconcile(ctx, callID)
}

func (l *LedgerStore) ClaimCallbackReconcile(ctx context.Context, workerID string, leaseUntil time.Time,
	maxAttempts int) (CallbackReconcileClaim, bool, error) {
	token, err := uuid.NewV7()
	if err != nil {
		return CallbackReconcileClaim{}, false, err
	}
	row, err := l.q.ClaimCallbackReconcile(ctx, queries.ClaimCallbackReconcileParams{
		WorkerID: workerID, ClaimToken: &token, LeaseUntil: stamp(leaseUntil), MaxAttempts: int32(maxAttempts),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return CallbackReconcileClaim{}, false, nil
	}
	if err != nil {
		return CallbackReconcileClaim{}, false, err
	}
	return CallbackReconcileClaim{CallID: row.CallID, ClaimToken: token, Attempts: int(row.Attempts),
		FlowRevisionID: row.FlowRevisionID}, true, nil
}

func (l *LedgerStore) FailExhaustedCallbackReconciles(ctx context.Context, maxAttempts int) (int64, error) {
	return l.q.FailExhaustedCallbackReconciles(ctx, int32(maxAttempts))
}

func (l *LedgerStore) PinCallbackReconcileFlow(ctx context.Context, claim CallbackReconcileClaim,
	revisionID uuid.UUID, promptVersion, model string) error {
	n, err := l.q.PinCallbackReconcileFlowRevision(ctx, queries.PinCallbackReconcileFlowRevisionParams{
		FlowRevisionID: &revisionID, PromptVersion: promptVersion, Model: model,
		CallID: claim.CallID, ClaimToken: &claim.ClaimToken,
	})
	if err == nil && n != 1 {
		return ErrCallbackReconcileClaimLost
	}
	return err
}

func (l *LedgerStore) SkipCallbackReconcile(ctx context.Context, claim CallbackReconcileClaim,
	promptVersion, model string) error {
	n, err := l.q.SkipCallbackReconcile(ctx, queries.SkipCallbackReconcileParams{
		PromptVersion: promptVersion, Model: model, CallID: claim.CallID, ClaimToken: &claim.ClaimToken,
	})
	if err == nil && n != 1 {
		return ErrCallbackReconcileClaimLost
	}
	return err
}

func (l *LedgerStore) CompleteCallbackReconcile(ctx context.Context, claim CallbackReconcileClaim,
	in CallbackReconcileResult) ([]Callback, error) {
	tx, err := l.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := l.q.WithTx(tx)
	locked, err := q.LockCallbackReconcile(ctx, claim.CallID)
	if err != nil {
		return nil, err
	}
	if locked.Status != "RUNNING" || locked.ClaimToken == nil || *locked.ClaimToken != claim.ClaimToken {
		return nil, ErrCallbackReconcileClaimLost
	}

	rows, err := q.ListCallbacks(ctx, queries.ListCallbacksParams{Status: "", CallID: &claim.CallID,
		PageLimit: 200, PageOffset: 0})
	if err != nil {
		return nil, err
	}
	existing := make(map[string]bool, len(rows))
	for _, row := range rows {
		existing[normalizeCallbackMessage(row.Callback.Message)] = true
	}
	created := make([]Callback, 0, len(in.MissingMessages))
	createdIDs := make([]uuid.UUID, 0, len(in.MissingMessages))
	for _, message := range in.MissingMessages {
		key := normalizeCallbackMessage(message)
		if existing[key] {
			continue
		}
		id, err := uuid.NewV7()
		if err != nil {
			return nil, err
		}
		row, err := q.InsertCallback(ctx, queries.InsertCallbackParams{
			ID: id, CallID: &claim.CallID, QueueID: in.QueueID, PhoneNumber: in.PhoneNumber, Message: message,
		})
		if err != nil {
			return nil, err
		}
		created = append(created, callbackFromRow(row))
		createdIDs = append(createdIDs, id)
		existing[key] = true
	}
	n, err := q.FinishCallbackReconcile(ctx, queries.FinishCallbackReconcileParams{
		FlowRevisionID: &in.FlowRevisionID, PromptVersion: in.PromptVersion, Model: in.Model,
		ExpectedCount: int32(in.ExpectedCount), ExistingCount: int32(in.ExistingCount),
		CreatedCount: int32(len(created)), CreatedCallbackIDs: createdIDs,
		ModelInput: in.ModelInput, ModelOutput: in.ModelOutput,
		CallID: claim.CallID, ClaimToken: &claim.ClaimToken,
	})
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, ErrCallbackReconcileClaimLost
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return created, nil
}

func normalizeCallbackMessage(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

func (l *LedgerStore) FailCallbackReconcile(ctx context.Context, claim CallbackReconcileClaim,
	status string, next time.Time, reason string) error {
	n, err := l.q.FailCallbackReconcile(ctx, queries.FailCallbackReconcileParams{
		Status: status, NextAttemptAt: pgtype.Timestamptz{Time: next, Valid: true}, LastError: reason,
		CallID: claim.CallID, ClaimToken: &claim.ClaimToken,
	})
	if err == nil && n != 1 {
		return ErrCallbackReconcileClaimLost
	}
	return err
}
