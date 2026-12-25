// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/config"
	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
)

func TestGetModelAccountUsageMapsHistory(t *testing.T) {
	history := modelconfig.NewUsageHistory(2*time.Hour, 3600)
	id := uuid.New()
	at := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	history.Record([]modelconfig.Account{{
		ID: id, Name: "primary", KeyHint: "sk-...", TPMUsed: 12, TPMLimit: 100,
		ActiveSessions: 2, SessionStarts: 3,
	}}, at)

	srv := New(config.Config{}, Deps{ModelUsage: history})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/model-account-usage", nil)
	res := httptest.NewRecorder()
	srv.GetModelAccountUsage(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("status %d: %s", res.Code, res.Body)
	}
	var body api.ModelAccountUsageHistory
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.WindowSeconds != 7200 || len(body.Samples) != 1 {
		t.Fatalf("history = %+v", body)
	}
	sample := body.Samples[0]
	if !sample.SampledAt.Equal(at) || len(sample.Accounts) != 1 {
		t.Fatalf("sample = %+v", sample)
	}
	account := sample.Accounts[0]
	if account.AccountID != id || account.Name != "primary" || account.TpmUsed != 12 || account.ActiveSessions != 2 {
		t.Fatalf("account = %+v", account)
	}
}
