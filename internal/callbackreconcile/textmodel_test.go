// SPDX-License-Identifier: Apache-2.0

package callbackreconcile

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
	"github.com/rasonyang/ai-native-callcenter/internal/textllm"
)

func TestTextModelUsesTheAccountsCompatibleModeEndpoint(t *testing.T) {
	var path, model string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		model = body.Model
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{}"}}]}`))
	}))
	defer srv.Close()

	account := modelconfig.Account{
		ID:       uuid.New(),
		Endpoint: "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/api-ws/v1/realtime",
		APIKey:   "key",
	}
	client, err := textModelClient(account)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Complete(context.Background(), textllm.Request{User: "hi"}); err != nil {
		t.Fatal(err)
	}
	if path != "/compatible-mode/v1/chat/completions" {
		t.Errorf("path = %q, want /compatible-mode/v1/chat/completions", path)
	}
	if model != textModelName {
		t.Errorf("model = %q, want %q", model, textModelName)
	}
}

func TestTextModelBaseFallsBackToTheQwenDefault(t *testing.T) {
	base, err := textModelBase(modelconfig.Account{})
	if err != nil {
		t.Fatal(err)
	}
	if base != "https://dashscope.aliyuncs.com/compatible-mode/v1" {
		t.Errorf("base = %q", base)
	}
}
