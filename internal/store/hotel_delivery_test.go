// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

func TestDiscoverHotelDeliveriesRequiresADeliveryWorkOrder(t *testing.T) {
	_, _, pool := workspaceStore(t)
	ledger := &LedgerStore{q: queries.New(pool), pool: pool}
	ctx := context.Background()
	hotelID := uuid.Must(uuid.NewV7())
	platformID := "platform-" + hotelID.String()
	if _, err := pool.Exec(ctx, `INSERT INTO hotels
		(id, platform_id, name, client_id, client_secret, store_id, scene_code, case_type,
		 start_point_id, start_point_name, is_delivery_enabled, delivery_enabled_at)
		VALUES ($1, $2, 'Test Hotel', $3, 'secret', 'store', 'scene', 'case',
		        'point', 'Front Desk', true, now() - interval '1 hour')`,
		hotelID, platformID, "client-"+hotelID.String()); err != nil {
		t.Fatalf("insert hotel: %v", err)
	}

	addCall := func(category, message string) uuid.UUID {
		t.Helper()
		callID := uuid.Must(uuid.NewV7())
		ended := time.Now().UTC().Add(-20 * time.Minute)
		if err := ledger.InsertCDR(ctx, CDR{
			CallID: callID, StartedAt: ended.Add(-30 * time.Second), EndedAt: ended,
			CallType: "INBOUND", Language: "zh", FromNumber: "0913", ToNumber: "8003",
			Status: CDRStatusAnswered, HangupCause: "NORMAL_CLEARING",
		}); err != nil {
			t.Fatalf("insert CDR: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO call_platform_bindings (id, platform_id) VALUES ($1, $2)`,
			callID, platformID); err != nil {
			t.Fatalf("insert platform binding: %v", err)
		}
		if err := ledger.EnqueueCallbackReconcile(ctx, callID); err != nil {
			t.Fatalf("enqueue callback reconcile: %v", err)
		}
		if _, err := pool.Exec(ctx, `UPDATE callback_reconcile_jobs
			SET status = 'DONE', flow_revision_id = $2, model_output = '{}'::jsonb, completed_at = $3
			WHERE call_id = $1`, callID, uuid.Must(uuid.NewV7()), time.Now().UTC().Add(-10*time.Minute)); err != nil {
			t.Fatalf("complete callback reconcile: %v", err)
		}
		if _, err := ledger.InsertCallback(ctx, &callID, nil, "0913", message); err != nil {
			t.Fatalf("insert callback: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO work_orders
			(id, call_id, phone_number, message, category) VALUES ($1, $2, '0913', $3, $4)`,
			uuid.Must(uuid.NewV7()), callID, message, category); err != nil {
			t.Fatalf("insert work order: %v", err)
		}
		return callID
	}

	deliveryCall := addCall("DELIVERY", "0913房送一瓶矿泉水。")
	otherCall := addCall("ROOM_SERVICE", "0913房安排客房打扫。")
	discovered, err := ledger.q.DiscoverHotelDeliveries(ctx)
	if err != nil {
		t.Fatalf("discover deliveries: %v", err)
	}
	if discovered != 1 {
		t.Fatalf("discovered %d calls, want only the delivery call", discovered)
	}
	for _, tc := range []struct {
		callID uuid.UUID
		want   bool
	}{{deliveryCall, true}, {otherCall, false}} {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM hotel_delivery_orders WHERE call_id=$1)`,
			tc.callID).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists != tc.want {
			t.Fatalf("delivery order exists for %s = %t, want %t", tc.callID, exists, tc.want)
		}
	}
}
