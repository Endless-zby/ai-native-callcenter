// SPDX-License-Identifier: Apache-2.0

package webhook

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestRenderTemplateExpandsStringAndJSONValues(t *testing.T) {
	ctx := TemplateContext{
		DeliveryID:     uuid.MustParse("0199f3a2-7c41-7d22-9b1e-000000000001"),
		SubscriptionID: uuid.MustParse("0199f3a2-7c41-7d22-9b1e-000000000002"),
		Revision:       2, Attempt: 3,
		CDR: []byte(`{"callId":"call-1","totalSec":42,"isContained":true,"userData":{"guest":"张先生"}}`),
	}
	body, err := RenderTemplate(`{"id":"{cdr.callId}","duration":{cdr.totalSec},"contained":{cdr.isContained},"guest":"{cdr.userData.guest}","revision":{revision},"attempt":{attempt},"delivery":"{deliveryId}"}`, ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"id":"call-1"`, `"duration":42`, `"contained":true`, `"guest":"张先生"`, `"revision":2`, `"attempt":3`, `"delivery":"0199f3a2-7c41-7d22-9b1e-000000000001"`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("body = %s, want %s", body, want)
		}
	}
}

func TestValidateTemplateAllowsObjectPunctuationAndRejectsUnknownRoots(t *testing.T) {
	if err := ValidateTemplate(`{"a":{"b":1}}`); err != nil {
		t.Fatalf("ordinary JSON refused: %v", err)
	}
	if err := ValidateTemplate(`{"x":"{unknown.path}"}`); err == nil {
		t.Fatal("unknown placeholder root accepted")
	}
	if err := ValidateTemplate(`{"x":"{cdr.callId}"`); err == nil {
		t.Fatal("malformed JSON accepted")
	}
}

func TestDeliveryPayloadSeparatesFrozenTasksFromCDR(t *testing.T) {
	raw := []byte(`{"callId":"call-1","talkSec":40,"tasks":[{"id":"0199f3a2-7c41-7d22-9b1e-000000000001","phoneNumber":"+8613800138000","message":"请回电","status":"OPEN","createdAt":"2026-12-08T10:00:00Z"}]}`)
	cdr, tasks, err := deliveryPayload(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].Message != "请回电" {
		t.Fatalf("tasks = %+v", tasks)
	}
	if strings.Contains(string(cdr), "tasks") || !strings.Contains(string(cdr), "call-1") {
		t.Fatalf("cdr = %s", cdr)
	}
}

func TestTaskMessagesJoinsEveryTaskMessage(t *testing.T) {
	ctx := TemplateContext{Tasks: []byte(`[{"message":"请回电"},{"message":"补充早餐"}]`)}
	body, err := RenderTemplate(`{"messages":"{taskMessages}"}`, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"messages":"请回电｜补充早餐"`) {
		t.Fatalf("body = %s", body)
	}
	if err := ValidateTemplate(`{"x":"{tasks.0.message}"}`); err == nil {
		t.Fatal("tasks.0 placeholder accepted")
	}
}
