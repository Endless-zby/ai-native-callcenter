// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

var (
	ErrWorkOrderGenerationClaimLost = errors.New("store: work order generation claim was superseded")
	ErrWorkOrderGenerationNotFound  = errors.New("store: no work order generation for this call")
)

type WorkOrderCategory string

const (
	WorkOrderCategoryDelivery    WorkOrderCategory = "DELIVERY"
	WorkOrderCategoryRoomService WorkOrderCategory = "ROOM_SERVICE"
	WorkOrderCategoryFacility    WorkOrderCategory = "FACILITY_REPAIR"
	WorkOrderCategoryComplaint   WorkOrderCategory = "COMPLAINT"
	WorkOrderCategoryBooking     WorkOrderCategory = "BOOKING_INQUIRY"
	WorkOrderCategoryOther       WorkOrderCategory = "OTHER"
)

type WorkOrderTaskStatus string

const (
	WorkOrderTaskPendingReceipt WorkOrderTaskStatus = "PENDING_RECEIPT"
	WorkOrderTaskInProgress     WorkOrderTaskStatus = "IN_PROGRESS"
	WorkOrderTaskDone           WorkOrderTaskStatus = "DONE"
	WorkOrderTaskException      WorkOrderTaskStatus = "EXCEPTION"
)

// WorkOrder is a reconstructed task.  Status is the reserved callback status
// column and is never written yet; TaskStatus is the independently dispatched
// task lifecycle.
type WorkOrder struct {
	ID                  uuid.UUID  `json:"id"`
	CallID              uuid.UUID  `json:"callId"`
	PlatformID          *string    `json:"platformId,omitempty"`
	QueueID             *uuid.UUID `json:"queueId,omitempty"`
	PhoneNumber         string     `json:"phoneNumber"`
	Message             string     `json:"message"`
	Category            string     `json:"category"`
	Status              *string    `json:"status"`
	TaskStatus          string     `json:"taskStatus"`
	RobotDeliveryStatus *string    `json:"robotDeliveryStatus,omitempty"`
	CreatedAt           time.Time  `json:"createdAt"`
	HandledBy           *uuid.UUID `json:"handledBy,omitempty"`
	HandledAt           *time.Time `json:"handledAt,omitempty"`
	LastAttemptCallID   *uuid.UUID `json:"lastAttemptCallId,omitempty"`
	LastAttemptAt       *time.Time `json:"lastAttemptAt,omitempty"`
	LastAttemptStatus   *string    `json:"lastAttemptStatus,omitempty"`
}

// WorkOrderDraft is one item of a validated model reconstruction.
type WorkOrderDraft struct {
	Message  string
	Category string
}

type WorkOrderGenerationClaim struct {
	CallID     uuid.UUID
	ClaimToken uuid.UUID
	Attempts   int
	TaskStatus string
}

type WorkOrderTaskStatusUpdate struct {
	CallID     uuid.UUID
	TaskStatus string
}

func workOrderFromRow(row queries.WorkOrder) WorkOrder {
	return WorkOrder{
		ID: row.ID, CallID: row.CallID, PlatformID: row.PlatformID, QueueID: row.QueueID,
		PhoneNumber: row.PhoneNumber, Message: row.Message, Category: row.Category,
		Status: row.Status, TaskStatus: row.TaskStatus, RobotDeliveryStatus: row.RobotDeliveryStatus,
		CreatedAt: row.CreatedAt.Time, HandledBy: row.HandledBy, HandledAt: timeOrNil(row.HandledAt),
		LastAttemptCallID: row.LastAttemptCallID, LastAttemptAt: timeOrNil(row.LastAttemptAt),
		LastAttemptStatus: row.LastAttemptStatus,
	}
}

// EnqueueWorkOrderGeneration records the one generation job for a finished
// call.  Repeated call-end notifications are harmless.
func (l *LedgerStore) EnqueueWorkOrderGeneration(ctx context.Context, callID uuid.UUID) error {
	return l.q.EnqueueWorkOrderGeneration(ctx, callID)
}

// EnqueueMissingWorkOrderGenerations backfills jobs for calls that ended
// before this feature existed, and recovers calls whose in-memory finish hook
// was lost.  Completed jobs conflict and are never scheduled a second time.
func (l *LedgerStore) EnqueueMissingWorkOrderGenerations(ctx context.Context) (int64, error) {
	return l.q.EnqueueMissingWorkOrderGenerations(ctx)
}

// ClaimWorkOrderGeneration leases one due job.  An expired RUNNING lease is
// claimable again, and a worker that lost its lease cannot commit its result.
func (l *LedgerStore) ClaimWorkOrderGeneration(ctx context.Context, workerID string,
	leaseUntil time.Time, maxAttempts int) (WorkOrderGenerationClaim, bool, error) {
	token, err := uuid.NewV7()
	if err != nil {
		return WorkOrderGenerationClaim{}, false, err
	}
	row, err := l.q.ClaimWorkOrderGeneration(ctx, queries.ClaimWorkOrderGenerationParams{
		WorkerID: workerID, ClaimToken: &token, LeaseUntil: stamp(leaseUntil),
		MaxAttempts: int32(maxAttempts),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkOrderGenerationClaim{}, false, nil
	}
	if err != nil {
		return WorkOrderGenerationClaim{}, false, err
	}
	return WorkOrderGenerationClaim{
		CallID: row.CallID, ClaimToken: token, Attempts: int(row.Attempts), TaskStatus: row.TaskStatus,
	}, true, nil
}

func (l *LedgerStore) FailExhaustedWorkOrderGenerations(ctx context.Context, maxAttempts int) (int64, error) {
	return l.q.FailExhaustedWorkOrderGenerations(ctx, int32(maxAttempts))
}

func (l *LedgerStore) FailWorkOrderGeneration(ctx context.Context, claim WorkOrderGenerationClaim,
	status string, next time.Time, reason string) error {
	n, err := l.q.FailWorkOrderGeneration(ctx, queries.FailWorkOrderGenerationParams{
		Status: status, NextAttemptAt: stamp(next), LastError: reason,
		CallID: claim.CallID, ClaimToken: &claim.ClaimToken,
	})
	if err == nil && n != 1 {
		return ErrWorkOrderGenerationClaimLost
	}
	return err
}

// CompleteWorkOrderGeneration writes the whole reconstructed set for one call
// atomically.  The callback rows are read again under the job lock so the
// copied phone, queue and final task status cannot come from a different
// moment than the one this completion represents.
func (l *LedgerStore) CompleteWorkOrderGeneration(ctx context.Context, claim WorkOrderGenerationClaim,
	drafts []WorkOrderDraft, promptVersion, model string) (int, error) {
	tx, err := l.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := l.q.WithTx(tx)

	job, err := q.LockWorkOrderGeneration(ctx, claim.CallID)
	if err != nil {
		return 0, err
	}
	if job.Status != "RUNNING" || job.ClaimToken == nil || *job.ClaimToken != claim.ClaimToken {
		return 0, ErrWorkOrderGenerationClaimLost
	}
	if err := q.LockWorkOrderRobotSync(ctx, claim.CallID.String()); err != nil {
		return 0, err
	}

	rows, err := q.ListCallbacks(ctx, queries.ListCallbacksParams{
		Status: "", CallID: &claim.CallID, IncludeUnassigned: true,
		PageLimit: 1000000, PageOffset: 0,
	})
	if err != nil {
		return 0, err
	}
	phone := ""
	var queueID *uuid.UUID
	for _, row := range rows {
		if phone == "" && strings.TrimSpace(row.Callback.PhoneNumber) != "" {
			phone = row.Callback.PhoneNumber
		}
		if queueID == nil && row.Callback.QueueID != nil {
			queue := *row.Callback.QueueID
			queueID = &queue
		}
	}
	if len(drafts) > 0 && phone == "" {
		return 0, errors.New("a call with reconstructed work orders has no callback phone number")
	}

	var robotStatus *string
	status, err := q.GetRobotDeliveryStatusForCall(ctx, claim.CallID)
	if err == nil {
		robotStatus = &status
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}

	platformID, err := q.GetCallPlatformID(ctx, claim.CallID)
	if errors.Is(err, pgx.ErrNoRows) {
		platformID = nil
	} else if err != nil {
		return 0, err
	}
	if platformID != nil && strings.TrimSpace(*platformID) == "" {
		platformID = nil
	}

	for _, draft := range drafts {
		id, err := uuid.NewV7()
		if err != nil {
			return 0, err
		}
		var delivery *string
		if draft.Category == string(WorkOrderCategoryDelivery) {
			delivery = robotStatus
		}
		if err := q.InsertWorkOrder(ctx, queries.InsertWorkOrderParams{
			ID: id, CallID: claim.CallID, PlatformID: platformID, QueueID: queueID, PhoneNumber: phone,
			Message: draft.Message, Category: draft.Category, TaskStatus: job.TaskStatus,
			RobotDeliveryStatus: delivery,
		}); err != nil {
			return 0, err
		}
	}

	n, err := q.FinishWorkOrderGeneration(ctx, queries.FinishWorkOrderGenerationParams{
		PromptVersion: promptVersion, Model: model,
		CallID: claim.CallID, ClaimToken: &claim.ClaimToken,
	})
	if err != nil {
		return 0, err
	}
	if n != 1 {
		return 0, ErrWorkOrderGenerationClaimLost
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(drafts), nil
}

// SetWorkOrderTaskStatuses applies one external callback batch atomically.
// Task status belongs to the call's generation job, so callbacks arriving
// before the model has created rows are inherited by those rows later.
func (l *LedgerStore) SetWorkOrderTaskStatuses(ctx context.Context,
	updates []WorkOrderTaskStatusUpdate) (int, error) {
	tx, err := l.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := l.q.WithTx(tx)

	total := 0
	for _, update := range updates {
		if _, err := q.LockWorkOrderGeneration(ctx, update.CallID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return 0, ErrWorkOrderGenerationNotFound
			}
			return 0, err
		}
		if _, err := q.SetWorkOrderGenerationTaskStatus(ctx, queries.SetWorkOrderGenerationTaskStatusParams{
			TaskStatus: update.TaskStatus, CallID: update.CallID,
		}); err != nil {
			return 0, err
		}
		n, err := q.SetWorkOrdersTaskStatusByCall(ctx, queries.SetWorkOrdersTaskStatusByCallParams{
			TaskStatus: update.TaskStatus, CallID: update.CallID,
		})
		if err != nil {
			return 0, err
		}
		total += int(n)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return total, nil
}

func (l *LedgerStore) ListWorkOrders(ctx context.Context, category, taskStatus string, callID *uuid.UUID,
	limit, offset int) ([]WorkOrder, int64, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	total, err := l.q.CountWorkOrders(ctx, queries.CountWorkOrdersParams{
		Category: category, TaskStatus: taskStatus, CallID: callID,
	})
	if err != nil {
		return nil, 0, err
	}
	rows, err := l.q.ListWorkOrders(ctx, queries.ListWorkOrdersParams{
		Category: category, TaskStatus: taskStatus, CallID: callID,
		PageLimit: int32(limit), PageOffset: int32(offset),
	})
	if err != nil {
		return nil, 0, err
	}
	out := make([]WorkOrder, 0, len(rows))
	for _, row := range rows {
		out = append(out, workOrderFromRow(row))
	}
	return out, total, nil
}

// ListWorkOrderMessagesForCall reads the reconstructed task texts in their
// generation order.  RClaw sends these rows, not the callbacks they came from.
func (l *LedgerStore) ListWorkOrderMessagesForCall(ctx context.Context, callID uuid.UUID) ([]string, error) {
	return l.q.ListWorkOrderMessagesForCall(ctx, callID)
}

// ListDeliveryWorkOrderMessagesForCall reads the reconstructed delivery work
// orders in generation order. The robot delivery order's remark and room come
// from these rows only, never from the callbacks or the other categories.
func (l *LedgerStore) ListDeliveryWorkOrderMessagesForCall(ctx context.Context, callID uuid.UUID) ([]string, error) {
	return l.q.ListDeliveryWorkOrderMessagesForCall(ctx, callID)
}

// GetWorkOrderByID reads one work order, including the platform snapshot
// used when a remote task query needs the work order's call and platform.
func (l *LedgerStore) GetWorkOrderByID(ctx context.Context, id uuid.UUID) (WorkOrder, error) {
	row, err := l.q.GetWorkOrderByID(ctx, id)
	if err != nil {
		return WorkOrder{}, err
	}
	return workOrderFromRow(row), nil
}
