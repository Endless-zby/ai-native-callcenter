// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/callchainmonitor"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

func TestCallChainMonitorConfigurationCrossesTheAPIBoundary(t *testing.T) {
	body := `{"name":"Call chain","scanIntervalSec":60,"isEnabled":true,"channels":["SMS","DSH_WORKBENCH"],"smsRecipients":["13800138000"],"dshRecipients":["2078974"],"dshNotification":{"targetType":"USER","channelCode":"10190"}}`
	writer := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/api/v1/call-chain-monitor-tasks", strings.NewReader(body))
	task, ok := decodeCallChainMonitorTask(writer, request)
	if !ok {
		t.Fatalf("decode failed: %s", writer.Body.String())
	}
	if !task.IsEnabled || task.ScanIntervalSec != 60 || len(task.Channels) != 2 ||
		task.Channels[0] != callchainmonitor.ChannelSMS ||
		task.Channels[1] != callchainmonitor.ChannelDSHWorkbench ||
		task.SMSRecipients[0] != "13800138000" || task.DSHRecipients[0] != "2078974" ||
		task.DSHNotification.ChannelCode != "10190" ||
		task.DSHNotification.TargetType != tasknotify.DSHTargetUser {
		t.Fatalf("decoded monitor = %+v", task)
	}
	task.ID = uuid.New()
	task.Status = callchainmonitor.StatusActive
	response := apiCallChainMonitorTask(task)
	encoded, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var roundtrip api.CallChainMonitorTask
	if err := json.Unmarshal(encoded, &roundtrip); err != nil {
		t.Fatalf("round-trip monitor response: %v", err)
	}
	if roundtrip.Name != "Call chain" || roundtrip.Status != api.CallChainMonitorTaskStatusACTIVE ||
		roundtrip.ScanIntervalSec != 60 || len(roundtrip.Channels) != 2 ||
		len(roundtrip.SMSRecipients) != 1 || len(roundtrip.DSHRecipients) != 1 ||
		roundtrip.DSHNotification == nil || roundtrip.DSHNotification.ChannelCode != "10190" ||
		roundtrip.DSHNotification.TargetType != api.CallChainMonitorDSHNotificationTargetTypeUSER {
		t.Fatalf("monitor response = %s", encoded)
	}
}

func TestCallChainMonitorDeliveryResponseKeepsTheCallSnapshot(t *testing.T) {
	callID := uuid.New()
	at := time.Now().UTC()
	items := apiCallChainMonitorDeliveries([]callchainmonitor.Delivery{{
		ID: uuid.New(), TaskID: uuid.New(), Channel: callchainmonitor.ChannelSMS,
		Recipient: "13800138000", IsTest: false, Status: callchainmonitor.DeliveryStatusFailed,
		Attempts: 2, CreatedAt: at, UpdatedAt: at, CallID: callID,
		FromNumber: "2123", ToNumber: "8003", AnomalySeverity: "ERROR",
		AnomalyCode: "SIP_UPSTREAM_FAILURE", AnomalyTitle: "Upstream SIP failure",
		AnomalySummary: "SIP 503 released the call", AnomalyOccurredAt: &at,
		LastError: "NOTIFICATION_FAILED",
	}})
	if len(items.Items) != 1 {
		t.Fatalf("delivery items = %d", len(items.Items))
	}
	row := items.Items[0]
	if row.CallID == nil || *row.CallID != callID || row.FromNumber == nil || *row.FromNumber != "2123" ||
		row.ToNumber == nil || *row.ToNumber != "8003" || row.AnomalyCode == nil ||
		*row.AnomalyCode != "SIP_UPSTREAM_FAILURE" || row.AnomalySummary == nil ||
		*row.AnomalySummary != "SIP 503 released the call" || row.LastError == nil ||
		*row.LastError != "NOTIFICATION_FAILED" {
		t.Fatalf("delivery response = %+v", row)
	}
}
