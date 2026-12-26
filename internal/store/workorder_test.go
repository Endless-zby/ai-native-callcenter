// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

func TestWorkOrderGenerationIsAtomicAndInheritsCallTaskStatus(t *testing.T) {
	_, _, pool := workspaceStore(t)
	ledger := &LedgerStore{q: queries.New(pool), pool: pool}
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV7())
	for _, message := range []string{"送两瓶水到713", "空调不制冷"} {
		if _, err := ledger.InsertCallback(ctx, &callID, nil, "13800138000", message); err != nil {
			t.Fatalf("insert callback: %v", err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO call_platform_bindings (id, platform_id) VALUES ($1, $2)`,
		callID, "711"); err != nil {
		t.Fatalf("insert platform binding: %v", err)
	}
	if err := ledger.EnqueueWorkOrderGeneration(ctx, callID); err != nil {
		t.Fatal(err)
	}
	claim, ok, err := ledger.ClaimWorkOrderGeneration(ctx, "worker-a", time.Now().Add(time.Minute), 3)
	if err != nil || !ok || claim.CallID != callID {
		t.Fatalf("claim = %+v, %v, %v", claim, ok, err)
	}

	// The callback arrives before the model has created any rows.  It must
	// stay on the call and be inherited when those rows are inserted.
	updated, err := ledger.SetWorkOrderTaskStatuses(ctx, []WorkOrderTaskStatusUpdate{{
		CallID: callID, TaskStatus: string(WorkOrderTaskInProgress),
	}})
	if err != nil || updated != 0 {
		t.Fatalf("early task-status update = %d, %v", updated, err)
	}
	created, err := ledger.CompleteWorkOrderGeneration(ctx, claim, []WorkOrderDraft{
		{Message: "送两瓶水到713", Category: string(WorkOrderCategoryDelivery)},
		{Message: "空调不制冷", Category: string(WorkOrderCategoryFacility)},
	}, "V1", "model")
	if err != nil || created != 2 {
		t.Fatalf("complete = %d, %v", created, err)
	}
	if _, err := ledger.CompleteWorkOrderGeneration(ctx, claim, []WorkOrderDraft{{
		Message: "重复提交", Category: string(WorkOrderCategoryOther),
	}}, "V1", "model"); !errors.Is(err, ErrWorkOrderGenerationClaimLost) {
		t.Fatalf("repeat completion error = %v, want claim lost", err)
	}

	rows, total, err := ledger.ListWorkOrders(ctx, "", "", nil, 50, 0)
	if err != nil || total != 2 || len(rows) != 2 {
		t.Fatalf("list = %d / %d, %v", len(rows), total, err)
	}
	for _, row := range rows {
		if row.CallID != callID || row.PhoneNumber != "13800138000" ||
			row.TaskStatus != string(WorkOrderTaskInProgress) || row.Status != nil ||
			row.PlatformID == nil || *row.PlatformID != "711" {
			t.Fatalf("row = %+v", row)
		}
	}
	if rows, total, err = ledger.ListWorkOrders(ctx, string(WorkOrderCategoryDelivery), "", nil, 50, 0); err != nil ||
		total != 1 || len(rows) != 1 || rows[0].Message != "送两瓶水到713" {
		t.Fatalf("delivery filter = %d / %d, %v", len(rows), total, err)
	}
	if messages, err := ledger.ListDeliveryWorkOrderMessagesForCall(ctx, callID); err != nil ||
		len(messages) != 1 || messages[0] != "送两瓶水到713" {
		t.Fatalf("delivery messages = %q, %v", messages, err)
	}
	if rows, total, err = ledger.ListWorkOrders(ctx, "", "", &callID, 50, 0); err != nil ||
		total != 2 || len(rows) != 2 {
		t.Fatalf("call filter = %d / %d, %v", len(rows), total, err)
	}
	otherCallID := uuid.Must(uuid.NewV7())
	if rows, total, err = ledger.ListWorkOrders(ctx, "", "", &otherCallID, 50, 0); err != nil ||
		total != 0 || len(rows) != 0 {
		t.Fatalf("other call filter = %d / %d, %v", len(rows), total, err)
	}

	updated, err = ledger.SetWorkOrderTaskStatuses(ctx, []WorkOrderTaskStatusUpdate{{
		CallID: callID, TaskStatus: string(WorkOrderTaskDone),
	}})
	if err != nil || updated != 2 {
		t.Fatalf("task-status update = %d, %v", updated, err)
	}
	rows, _, err = ledger.ListWorkOrders(ctx, "", string(WorkOrderTaskDone), nil, 50, 0)
	if err != nil || len(rows) != 2 {
		t.Fatalf("task-status filter = %d, %v", len(rows), err)
	}
	var jobTaskStatus string
	if err := pool.QueryRow(ctx, `SELECT task_status FROM work_order_generation_jobs WHERE call_id=$1`, callID).
		Scan(&jobTaskStatus); err != nil || jobTaskStatus != string(WorkOrderTaskDone) {
		t.Fatalf("job task_status = %q, %v", jobTaskStatus, err)
	}

	if _, err := ledger.SetWorkOrderTaskStatuses(ctx, []WorkOrderTaskStatusUpdate{{
		CallID: uuid.Must(uuid.NewV7()), TaskStatus: string(WorkOrderTaskDone),
	}}); !errors.Is(err, ErrWorkOrderGenerationNotFound) {
		t.Fatalf("unknown call error = %v, want not found", err)
	}
}

func TestTerminalCallbackReconciliationQueuesWorkOrderGeneration(t *testing.T) {
	_, _, pool := workspaceStore(t)
	ledger := &LedgerStore{q: queries.New(pool), pool: pool}
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV7())
	if err := ledger.EnqueueCallbackReconcile(ctx, callID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE callback_reconcile_jobs SET status='DONE' WHERE call_id=$1`, callID); err != nil {
		t.Fatalf("mark callback reconcile done: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM work_order_generation_jobs WHERE call_id=$1`, callID).
		Scan(&count); err != nil || count != 1 {
		t.Fatalf("generation jobs = %d, %v", count, err)
	}
}

func TestRobotDeliveryStatusUpdatesOnlyDeliveryWorkOrders(t *testing.T) {
	_, _, pool := workspaceStore(t)
	ctx := context.Background()
	callID, hotelID := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	if _, err := pool.Exec(ctx, `INSERT INTO callback_reconcile_jobs (call_id, status)
		VALUES ($1, 'PENDING')`, callID); err != nil {
		t.Fatalf("insert callback reconcile job: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hotels (id, platform_id, name, client_id, client_secret)
		VALUES ($1, $2, 'Test Hotel', $3, 'secret')`, hotelID, "platform-"+hotelID.String(), "client-"+hotelID.String()); err != nil {
		t.Fatalf("insert hotel: %v", err)
	}
	deliveryID, otherID := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	if _, err := pool.Exec(ctx, `INSERT INTO work_orders
		(id, call_id, phone_number, message, category) VALUES
		($1, $3, '13800138000', '送水', 'DELIVERY'),
		($2, $3, '13800138000', '修空调', 'FACILITY_REPAIR')`, deliveryID, otherID, callID); err != nil {
		t.Fatalf("insert work orders: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO hotel_delivery_orders
		(call_id, hotel_id, flow_revision_id, room_number, remark, store_id, scene_code, case_type,
		 start_point_id, start_point_name, status)
		VALUES ($1, $2, $3, '713', '送水', 'store', 'scene', 'case', 'point', 'Front Desk', 'DELIVERING')`,
		callID, hotelID, uuid.Must(uuid.NewV7())); err != nil {
		t.Fatalf("insert delivery order: %v", err)
	}
	var deliveryStatus, otherStatus *string
	if err := pool.QueryRow(ctx, `SELECT robot_delivery_status FROM work_orders WHERE id=$1`, deliveryID).Scan(&deliveryStatus); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT robot_delivery_status FROM work_orders WHERE id=$1`, otherID).Scan(&otherStatus); err != nil {
		t.Fatal(err)
	}
	if deliveryStatus == nil || *deliveryStatus != "DELIVERING" || otherStatus != nil {
		t.Fatalf("insert sync: delivery=%v other=%v", deliveryStatus, otherStatus)
	}
	if _, err := pool.Exec(ctx, `UPDATE hotel_delivery_orders SET status='COMPLETED' WHERE call_id=$1`, callID); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT robot_delivery_status FROM work_orders WHERE id=$1`, deliveryID).Scan(&deliveryStatus); err != nil {
		t.Fatal(err)
	}
	if deliveryStatus == nil || *deliveryStatus != "COMPLETED" {
		t.Fatalf("update sync: delivery=%v", deliveryStatus)
	}
}

func TestMissingHistoricalWorkOrderJobsAreQueuedOnce(t *testing.T) {
	_, _, pool := workspaceStore(t)
	ledger := &LedgerStore{q: queries.New(pool), pool: pool}
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV7())
	ended := time.Now().UTC().Truncate(time.Second)
	if err := ledger.InsertCDR(ctx, CDR{
		CallID: callID, StartedAt: ended.Add(-30 * time.Second), EndedAt: ended,
		CallType: "INBOUND", Language: "zh", FromNumber: "13800138000", ToNumber: "1001",
		Status: CDRStatusAnswered, HangupCause: "NORMAL_CLEARING",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ledger.InsertCallback(ctx, &callID, nil, "13800138000", "送两瓶水"); err != nil {
		t.Fatal(err)
	}
	queued, err := ledger.EnqueueMissingWorkOrderGenerations(ctx)
	if err != nil || queued != 1 {
		t.Fatalf("first backfill = %d, %v", queued, err)
	}
	queued, err = ledger.EnqueueMissingWorkOrderGenerations(ctx)
	if err != nil || queued != 0 {
		t.Fatalf("second backfill = %d, %v", queued, err)
	}
}
