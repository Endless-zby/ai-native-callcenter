// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

func TestScheduledTaskDSHOptionsCrossTheAPIBoundary(t *testing.T) {
	body := `{"name":"Front desk","flowId":"0199f3a2-7c41-7d22-9b1e-000000000001","type":"BOT_QUEUE_UNAVAILABLE","channel":"DSH_WORKBENCH","recipients":["2078974"],"dshNotification":{"targetType":"USER","channelCode":"10190","title":"Queue alert","text":"Please check availability."}}`
	writer := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/api/v1/scheduled-tasks", strings.NewReader(body))
	task, ok := decodeScheduledTask(writer, request)
	if !ok {
		t.Fatalf("decode failed: %s", writer.Body.String())
	}
	if task.DSHNotification != (tasknotify.DSHNotification{TargetType: tasknotify.DSHTargetUser, ChannelCode: "10190", Title: "Queue alert", Text: "Please check availability."}) {
		t.Fatalf("decoded DSH configuration: %+v", task.DSHNotification)
	}
	task.ID = uuid.New()
	response := apiScheduledTask(task)
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var roundtrip api.ScheduledTaskWrite
	if err := json.Unmarshal(encoded, &roundtrip); err != nil || roundtrip.DSHNotification == nil || roundtrip.DSHNotification.ChannelCode == nil || *roundtrip.DSHNotification.ChannelCode != "10190" || *roundtrip.DSHNotification.Title != "Queue alert" || *roundtrip.DSHNotification.Text != "Please check availability." {
		t.Fatalf("DSH options did not survive the API response: %s, %v", encoded, err)
	}
	if strings.Contains(string(encoded), "token") || strings.Contains(string(encoded), "MCP") {
		t.Fatal("deployment configuration leaked into task response")
	}
}

func TestScheduledTaskDSHRejectsAnInvalidAudienceObject(t *testing.T) {
	for _, options := range []string{`{}`, `{"targetType":"ORGANIZATION"}`} {
		body := `{"name":"Front desk","flowId":"0199f3a2-7c41-7d22-9b1e-000000000001","type":"BOT_QUEUE_UNAVAILABLE","channel":"DSH_WORKBENCH","recipients":["user-1"],"dshNotification":` + options + `}`
		writer := httptest.NewRecorder()
		_, ok := decodeScheduledTask(writer, httptest.NewRequest("POST", "/api/v1/scheduled-tasks", strings.NewReader(body)))
		if ok || writer.Code != 400 || !strings.Contains(writer.Body.String(), "INVALID_DSH_NOTIFICATION") {
			t.Fatalf("invalid DSH audience accepted: %s", writer.Body.String())
		}
	}
}
