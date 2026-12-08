// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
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
	ModelOutput     []byte
	PhoneNumber     string
	QueueID         *uuid.UUID
	MissingMessages []string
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
		CreatedCount: int32(len(created)), CreatedCallbackIDs: createdIDs, ModelOutput: in.ModelOutput,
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
