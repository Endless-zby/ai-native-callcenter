// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

func TestWorkOrderTaskStatusCallbackUpdatesTheCallsAndKeepsPendingRows(t *testing.T) {
	f := newFixture(t)
	admin := f.seedAdmin()
	_, readKey := f.issueKey(admin, "workorders:read")

	ctx := t.Context()
	callID := uuid.Must(uuid.NewV7())
	if _, err := f.st.Ledger().InsertCallback(ctx, &callID, nil, "13800138000",
		"送两瓶水到713，顺便修空调"); err != nil {
		t.Fatal(err)
	}
	if err := f.st.Ledger().EnqueueWorkOrderGeneration(ctx, callID); err != nil {
		t.Fatal(err)
	}
	claim, ok, err := f.st.Ledger().ClaimWorkOrderGeneration(ctx, "test", time.Now().Add(time.Minute), 3)
	if err != nil || !ok {
		t.Fatalf("claim = %+v, %v, %v", claim, ok, err)
	}

	// The external callback can arrive before the worker has committed rows.
	early := f.do(call{method: http.MethodPost, path: "/work-orders/task-status",
		body: map[string]any{"items": []map[string]any{{
			"callId": callID, "taskStatus": "IN_PROGRESS",
		}}}})
	if early.status != http.StatusOK {
		t.Fatalf("early callback: %d %s", early.status, early.body)
	}
	var earlyResult apiSetTaskStatusResult
	if err := json.Unmarshal(early.body, &earlyResult); err != nil || earlyResult.UpdatedWorkOrders != 0 {
		t.Fatalf("early result = %+v, %v", earlyResult, err)
	}

	if _, err := f.st.Ledger().CompleteWorkOrderGeneration(ctx, claim, []store.WorkOrderDraft{
		{Message: "送两瓶水到713", Category: string(store.WorkOrderCategoryDelivery)},
		{Message: "修713房空调", Category: string(store.WorkOrderCategoryFacility)},
	}, "V1", "model"); err != nil {
		t.Fatal(err)
	}

	list := f.do(call{method: http.MethodGet, path: "/work-orders?category=DELIVERY",
		cookie: admin})
	if list.status != http.StatusOK {
		t.Fatalf("list: %d %s", list.status, list.body)
	}
	var got struct {
		Items []map[string]any `json:"items"`
		Total int              `json:"total"`
	}
	if err := json.Unmarshal(list.body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Total != 1 || len(got.Items) != 1 {
		t.Fatalf("delivery list = %+v", got)
	}
	item := got.Items[0]
	if item["taskStatus"] != "IN_PROGRESS" || item["category"] != "DELIVERY" {
		t.Fatalf("created row did not inherit callback status: %v", item)
	}
	if value, present := item["status"]; !present || value != nil {
		t.Fatalf("reserved callback status = %v, present=%v; want null", value, present)
	}

	done := f.do(call{method: http.MethodPost, path: "/work-orders/task-status",
		body: map[string]any{"items": []map[string]any{
			{"callId": callID, "taskStatus": "DONE"},
			{"callId": callID, "taskStatus": "DONE"},
		}}})
	if done.status != http.StatusOK {
		t.Fatalf("done callback: %d %s", done.status, done.body)
	}
	var doneResult apiSetTaskStatusResult
	if err := json.Unmarshal(done.body, &doneResult); err != nil || doneResult.UpdatedWorkOrders != 2 {
		t.Fatalf("done result = %+v, %v", doneResult, err)
	}
	list = f.do(call{method: http.MethodGet, path: "/work-orders?taskStatus=DONE", bearer: readKey})
	if list.status != http.StatusOK || !strings.Contains(string(list.body), `"total":2`) {
		t.Fatalf("updated list: %d %s", list.status, list.body)
	}
}

type apiSetTaskStatusResult struct {
	UpdatedWorkOrders int `json:"updatedWorkOrders"`
}

func TestWorkOrderTaskStatusCallbackIsAnonymousAndRejectsBadBatches(t *testing.T) {
	f := newFixture(t)
	callID := uuid.Must(uuid.NewV7())

	empty := f.do(call{method: http.MethodPost, path: "/work-orders/task-status",
		body: map[string]any{"items": []any{}}})
	if empty.status != http.StatusBadRequest {
		t.Fatalf("empty batch = %d %s", empty.status, empty.body)
	}
	bad := f.do(call{method: http.MethodPost, path: "/work-orders/task-status",
		body: map[string]any{"items": []map[string]any{
			{"callId": callID, "taskStatus": "DONE"},
			{"callId": callID, "taskStatus": "EXCEPTION"},
		}}})
	if bad.status != http.StatusBadRequest {
		t.Fatalf("conflicting batch = %d %s", bad.status, bad.body)
	}

	// A valid anonymous call reaches storage and gets its normal not-found
	// answer; authentication no longer rejects it before that point.
	missing := f.do(call{method: http.MethodPost, path: "/work-orders/task-status",
		body: map[string]any{"items": []map[string]any{{"callId": callID, "taskStatus": "DONE"}}}})
	if missing.status != http.StatusNotFound {
		t.Fatalf("unknown call = %d %s", missing.status, missing.body)
	}
	if list := f.do(call{method: http.MethodGet, path: "/work-orders"}); list.status != http.StatusUnauthorized {
		t.Fatalf("work-order list without a credential = %d %s", list.status, list.body)
	}
}
