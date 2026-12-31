// SPDX-License-Identifier: Apache-2.0

package textllm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompleteSendsAChatRequestAndReturnsTheText(t *testing.T) {
	var got chatRequest
	var auth, path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, path = r.Header.Get("Authorization"), r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"note\":\"hi\"}"}}]}`))
	}))
	defer srv.Close()

	c, err := New(Config{Endpoint: srv.URL + "/v1/", Model: "m", APIKey: "k"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	text, err := c.Complete(context.Background(), Request{System: "sys", User: "usr", JSON: true})
	if err != nil {
		t.Fatal(err)
	}
	if text != `{"note":"hi"}` {
		t.Errorf("text = %q", text)
	}
	if path != "/v1/chat/completions" || auth != "Bearer k" {
		t.Errorf("path %q auth %q", path, auth)
	}
	if got.Model != "m" || len(got.Messages) != 2 || got.Messages[0].Role != "system" ||
		got.ResponseFormat["type"] != "json_object" {
		t.Errorf("request = %+v", got)
	}
}

func TestCompleteReportsAnErrorStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"slow down"}}`))
	}))
	defer srv.Close()
	c, _ := New(Config{Endpoint: srv.URL, Model: "m", APIKey: "k"}, nil)
	_, err := c.Complete(context.Background(), Request{User: "u"})
	if err == nil || !strings.Contains(err.Error(), "429") || !strings.Contains(err.Error(), "slow down") {
		t.Errorf("err = %v", err)
	}
}

func TestRequestJSONIsTheExactCredentialFreeBody(t *testing.T) {
	c, err := New(Config{Endpoint: "https://example.test/v1", Model: "qwen-plus", APIKey: "secret"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := c.RequestJSON(Request{System: "sys", User: `{"deliverableItems":["矿泉水"]}`, JSON: true})
	if err != nil {
		t.Fatal(err)
	}
	var got chatRequest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Model != "qwen-plus" || len(got.Messages) != 2 || got.Messages[0].Content != "sys" ||
		got.Messages[1].Content != `{"deliverableItems":["矿泉水"]}` ||
		got.ResponseFormat["type"] != "json_object" {
		t.Fatalf("request = %+v", got)
	}
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "Authorization") {
		t.Fatalf("credential leaked into request body: %s", raw)
	}
}

func TestRequestJSONCanDisableThinking(t *testing.T) {
	c, err := New(Config{Endpoint: "https://example.test/v1", Model: "deepseek-v4.1-flash", APIKey: "secret"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	withThinking := Request{User: "u", JSON: true, DisableThinking: true}
	var got struct {
		EnableThinking *bool `json:"enable_thinking"`
	}
	raw, err := c.RequestJSON(withThinking)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.EnableThinking == nil || *got.EnableThinking {
		t.Fatalf("enable_thinking = %v, want false", got.EnableThinking)
	}

	raw, err = c.RequestJSON(Request{User: "u", JSON: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "enable_thinking") {
		t.Fatalf("default request unexpectedly sets enable_thinking: %s", raw)
	}
}

func TestNewRefusesAnIncompleteConfiguration(t *testing.T) {
	for _, cfg := range []Config{{}, {Endpoint: "http://x", Model: "m"}, {Endpoint: "ftp://x", Model: "m", APIKey: "k"}} {
		if _, err := New(cfg, nil); err == nil {
			t.Errorf("accepted %+v", cfg)
		}
	}
}
