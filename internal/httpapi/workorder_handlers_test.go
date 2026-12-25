// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/rclaw"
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

func stringPtr(value string) *string { return &value }

type fakeWorkOrderTaskSource struct {
	calls       int
	workOrderID uuid.UUID
	callID      uuid.UUID
	platformID  string
	tasks       []rclaw.Task
}

func (f *fakeWorkOrderTaskSource) ListTasks(_ context.Context, workOrderID, callID uuid.UUID,
	platformID string) ([]rclaw.Task, error) {
	f.calls++
	f.workOrderID, f.callID, f.platformID = workOrderID, callID, platformID
	return f.tasks, nil
}

func TestWorkOrderTasksUsesTheStoredPlatformAndCallIDs(t *testing.T) {
	source := &fakeWorkOrderTaskSource{tasks: []rclaw.Task{{
		TaskID: "2136026271590621184", Summary: stringPtr("送水"), Status: stringPtr("DONE"),
		Users: []string{"前台工作机", "方忠菊"}, CreateTime: stringPtr("2026-12-24 17:08:43"),
	}}}
	f := newFixture(t, func(d *Deps) { d.WorkOrderTasks = source })
	admin := f.seedAdmin()
	ctx := t.Context()
	callID := uuid.Must(uuid.NewV7())
	if _, err := f.st.Ledger().InsertCallback(ctx, &callID, nil, "13800138000", "送水"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Pool.Exec(ctx, `INSERT INTO call_platform_bindings (id, platform_id) VALUES ($1, '711')`,
		callID); err != nil {
		t.Fatal(err)
	}
	if err := f.st.Ledger().EnqueueWorkOrderGeneration(ctx, callID); err != nil {
		t.Fatal(err)
	}
	claim, ok, err := f.st.Ledger().ClaimWorkOrderGeneration(ctx, "test", time.Now().Add(time.Minute), 3)
	if err != nil || !ok {
		t.Fatalf("claim = %+v, %v, %v", claim, ok, err)
	}
	if _, err := f.st.Ledger().CompleteWorkOrderGeneration(ctx, claim, []store.WorkOrderDraft{{
		Message: "送水", Category: string(store.WorkOrderCategoryDelivery),
	}}, "V2", "model"); err != nil {
		t.Fatal(err)
	}
	rows, _, err := f.st.Ledger().ListWorkOrders(ctx, "", "", nil, 50, 0)
	if err != nil || len(rows) != 1 {
		t.Fatalf("work orders = %+v, %v", rows, err)
	}
	order := rows[0]
	if order.PlatformID == nil || *order.PlatformID != "711" {
		t.Fatalf("stored platform = %v", order.PlatformID)
	}
	listed := f.do(call{method: http.MethodGet, path: "/work-orders", cookie: admin})
	if listed.status != http.StatusOK || !strings.Contains(string(listed.body), `"platformId":"711"`) {
		t.Fatalf("work-order list = %d %s", listed.status, listed.body)
	}
	filtered := f.do(call{method: http.MethodGet, path: "/work-orders?callId=" + callID.String(), cookie: admin})
	if filtered.status != http.StatusOK || !strings.Contains(string(filtered.body), `"total":1`) {
		t.Fatalf("call-filtered work orders = %d %s", filtered.status, filtered.body)
	}
	noMatch := f.do(call{method: http.MethodGet,
		path: "/work-orders?callId=" + uuid.NewString(), cookie: admin})
	if noMatch.status != http.StatusOK || !strings.Contains(string(noMatch.body), `"total":0`) {
		t.Fatalf("unmatched call filter = %d %s", noMatch.status, noMatch.body)
	}
	invalid := f.do(call{method: http.MethodGet, path: "/work-orders?callId=not-a-uuid", cookie: admin})
	if invalid.status != http.StatusBadRequest {
		t.Fatalf("invalid call filter = %d %s", invalid.status, invalid.body)
	}

	response := f.do(call{method: http.MethodGet, path: "/work-orders/" + order.ID.String() + "/tasks",
		cookie: admin})
	if response.status != http.StatusOK {
		t.Fatalf("task list: %d %s", response.status, response.body)
	}
	if source.calls != 1 || source.workOrderID != order.ID || source.callID != callID ||
		source.platformID != "711" {
		t.Fatalf("task source called with %+v", source)
	}
	var list api.WorkOrderTaskList
	if err := json.Unmarshal(response.body, &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].TaskID != "2136026271590621184" ||
		!reflect.DeepEqual(list.Items[0].Users, []string{"前台工作机", "方忠菊"}) {
		t.Fatalf("task list = %+v", list)
	}
}

func TestWorkOrderTasksRejectsAMissingPlatformWithoutCallingTheUpstream(t *testing.T) {
	source := &fakeWorkOrderTaskSource{}
	f := newFixture(t, func(d *Deps) { d.WorkOrderTasks = source })
	admin := f.seedAdmin()
	ctx := t.Context()
	callID := uuid.Must(uuid.NewV7())
	if _, err := f.st.Ledger().InsertCallback(ctx, &callID, nil, "13800138000", "送水"); err != nil {
		t.Fatal(err)
	}
	if err := f.st.Ledger().EnqueueWorkOrderGeneration(ctx, callID); err != nil {
		t.Fatal(err)
	}
	claim, ok, err := f.st.Ledger().ClaimWorkOrderGeneration(ctx, "test", time.Now().Add(time.Minute), 3)
	if err != nil || !ok {
		t.Fatalf("claim = %+v, %v, %v", claim, ok, err)
	}
	if _, err := f.st.Ledger().CompleteWorkOrderGeneration(ctx, claim, []store.WorkOrderDraft{{
		Message: "送水", Category: string(store.WorkOrderCategoryDelivery),
	}}, "V2", "model"); err != nil {
		t.Fatal(err)
	}
	rows, _, err := f.st.Ledger().ListWorkOrders(ctx, "", "", nil, 50, 0)
	if err != nil || len(rows) != 1 || rows[0].PlatformID != nil {
		t.Fatalf("work orders = %+v, %v", rows, err)
	}
	response := f.do(call{method: http.MethodGet, path: "/work-orders/" + rows[0].ID.String() + "/tasks",
		cookie: admin})
	if response.status != http.StatusConflict || source.calls != 0 {
		t.Fatalf("task list = %d %s, fake calls = %d", response.status, response.body, source.calls)
	}

	other := f.do(call{method: http.MethodGet, path: "/work-orders/" + uuid.NewString() + "/tasks",
		cookie: admin})
	if other.status != http.StatusNotFound {
		t.Fatalf("unknown work order = %d %s", other.status, other.body)
	}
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
