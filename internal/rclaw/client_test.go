// SPDX-License-Identifier: Apache-2.0

package rclaw

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSignedMergedCallbackAndReceipt(t *testing.T) {
	callID := uuid.New()
	session := hex.EncodeToString(callID[:])
	for _, tc := range []struct {
		name, stream, channel, receipt, result, executor string
	}{
		{"success", "event: done\r\ndata: {}\r\n\r\n", "hotel-1", `{"success":true,"taskId":"T-9"}`, "SUCCEEDED", "2103084_hotel_10004"},
		{"lost stream still checks receipt", "", "hotel-1", `{"success":true,"taskId":"T-9"}`, "SUCCEEDED", "2103084_hotel_10004"},
		{"different hotel", "event: done\n\n", "hotel-2", `{"taskId":"T-9"}`, "UNKNOWN", "2103084_hotel_10004"},
		{"different executor", "event: done\n\n", "hotel-1", `{"taskId":"T-9"}`, "UNKNOWN", "someone-else"},
		{"explicit error", "event: done\n\n", "hotel-1", `{"success":false}`, "FAILED", "2103084_hotel_10004"},
		{"error and task number", "event: done\n\n", "hotel-1", `{"success":false,"taskId":"T-9"}`, "UNKNOWN", "2103084_hotel_10004"},
		{"no task number", "event: done\n\n", "hotel-1", `{"success":true}`, "UNKNOWN", "2103084_hotel_10004"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := NewClient(Config{BaseURL: "https://rclaw.example/agents", AgentID: 8, KeyID: "key",
				Secret: "test-secret", ExternalUserID: "tester", LoginType: "test", SourceTag: "AI电话",
				FixedPlatformID: "hotel-1", FixedExecutorID: "2103084_hotel_10004"})
			if err != nil {
				t.Fatal(err)
			}
			nonces := make(map[string]bool)
			var paths []string
			client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				path := strings.TrimPrefix(r.URL.EscapedPath(), "/agents")
				paths = append(paths, r.Method+" "+path)
				var body []byte
				if r.Body != nil {
					defer r.Body.Close()
					body, err = io.ReadAll(r.Body)
					if err != nil {
						t.Fatal(err)
					}
				}
				ts, nonce := r.Header.Get("X-Timestamp"), r.Header.Get("X-Nonce")
				if _, err := strconv.ParseInt(ts, 10, 64); err != nil || len(nonce) != 32 || nonces[nonce] {
					t.Fatal("invalid or repeated signing timestamp/nonce")
				}
				nonces[nonce] = true
				mac := hmac.New(sha256.New, []byte("test-secret"))
				io.WriteString(mac, strings.Join([]string{r.Method, path, string(body), ts, nonce}, "\n"))
				if r.Header.Get("X-Api-Signature") != hex.EncodeToString(mac.Sum(nil)) || r.Header.Get("X-Trace-ID") != callID.String() ||
					r.Header.Get("X-Api-Key-Id") != "key" || r.Header.Get("X-External-User-Id") != "tester" || r.Header.Get("X-External-Login-Type") != "test" {
					t.Fatal("request signature or headers do not match the captured request")
				}
				var reply string
				switch path {
				case conversations:
					var in struct {
						SessionID string `json:"session_id"`
						AgentID   int    `json:"agent_id"`
					}
					if err := json.Unmarshal(body, &in); err != nil || in.SessionID != session || in.AgentID != 8 {
						t.Fatalf("create request = %s", body)
					}
					reply = `{"code":0,"data":{"id":"` + session + `"}}`
				case conversations + "/" + session + "/messages/stream":
					var in struct {
						Message  string            `json:"message"`
						TurnID   string            `json:"client_turn_id"`
						Metadata map[string]string `json:"message_metadata"`
						Prompt   string            `json:"prompt"`
					}
					if err := json.Unmarshal(body, &in); err != nil || in.Message != "1. 送两瓶水\n2. 空调不制冷" ||
						in.TurnID != callID.String() || in.Metadata["roomNum"] != "A102" || in.Metadata["platformId"] != "hotel-1" ||
						in.Metadata["source"] != "AI电话" || !strings.Contains(in.Prompt, "2103084_hotel_10004") {
						t.Fatalf("message request = %s", body)
					}
					reply = tc.stream
				case conversations + "/" + session + "/tool-calls":
					if r.URL.Query().Get("after_sequence") != "0" || r.URL.Query().Get("page_size") != "10" {
						t.Fatalf("unexpected query: %s", r.URL.RawQuery)
					}
					input, _ := json.Marshal(`{"channelType":"hotel","channelCode":"` + tc.channel + `","tag":"AI电话","originalRequest":{"sourceConversationId":"` + session + `"},"users":[{"userRole":"EXECUTOR","userId":"` + tc.executor + `"}]}`)
					reply = `{"code":0,"data":{"items":[{"tool_name":"create_task","sequence":1,"status":"completed","output":{"error":"missing field"}},{"tool_call_id":"tool-1","model_tool_name":"connector__task-collaboration-mcp__create_task","sequence":2,"status":"completed","input":` + string(input) + `}],"has_more":false}}`
				case conversations + "/" + session + "/tool-results/tool-1":
					part, _ := json.Marshal(tc.receipt)
					reply = `{"code":0,"data":{"output":{"content":[{"type":"text","text":` + string(part) + `}]}}}`
				default:
					t.Fatalf("unexpected path %q", path)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(reply))}, nil
			})
			id, result, reason := client.submit(t.Context(), callID, "hotel-1", "A102", "1. 送两瓶水\n2. 空调不制冷")
			if result != tc.result || (result == "SUCCEEDED" && id != "T-9") {
				t.Fatalf("receipt = %q %q %q", id, result, reason)
			}
			want := 4
			if len(paths) != want || paths[1] != "POST "+conversations+"/"+session+"/messages/stream" {
				t.Fatalf("requests = %v", paths)
			}
		})
	}
}

func TestMessageTimeoutNeverResends(t *testing.T) {
	client, err := NewClient(Config{BaseURL: "https://rclaw.example/agents", AgentID: 8, KeyID: "key",
		Secret: "test-secret", ExternalUserID: "tester", LoginType: "test", SourceTag: "aicc_phone"})
	if err != nil {
		t.Fatal(err)
	}
	callID := uuid.New()
	calls := 0
	client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		switch calls {
		case 1:
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
				`{"code":0,"data":{"id":"` + hex.EncodeToString(callID[:]) + `"}}`))}, nil
		case 2:
			if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/messages/stream") {
				t.Fatalf("second request = %s %s", r.Method, r.URL.Path)
			}
			return nil, context.DeadlineExceeded
		case 3:
			if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/tool-calls") {
				t.Fatalf("timeout recovery request = %s %s", r.Method, r.URL.Path)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
				`{"code":0,"data":{"items":[],"has_more":false}}`))}, nil
		default:
			t.Fatal("the timed out message was retried")
			return nil, context.DeadlineExceeded
		}
	})
	_, result, reason := client.submit(t.Context(), callID, "hotel-1", "0801", "1. Send water")
	if result != "UNKNOWN" || reason != "MESSAGE_STREAM" || calls != 3 {
		t.Fatalf("timeout = %s, %s, %d requests", result, reason, calls)
	}
}

func TestFixedExecutorList(t *testing.T) {
	cfg := Config{BaseURL: "https://rclaw.example/agents", AgentID: 8, KeyID: "key",
		Secret: "test-secret", ExternalUserID: "tester", LoginType: "test", SourceTag: "AI电话",
		FixedPlatformID: "10004", FixedExecutorID: "2103084_hotel_10004, 2079026_hotel_10004,2084774_hotel_10004"}
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		users string
		want  bool
	}{
		{"all in different order", `[{"userRole":"EXECUTOR","userId":"2084774_hotel_10004"},{"userRole":"EXECUTOR","userId":"2103084_hotel_10004"},{"userRole":"EXECUTOR","userId":"2079026_hotel_10004"}]`, true},
		{"missing two", `[{"userRole":"EXECUTOR","userId":"2103084_hotel_10004"}]`, false},
		{"duplicate", `[{"userRole":"EXECUTOR","userId":"2103084_hotel_10004"},{"userRole":"EXECUTOR","userId":"2103084_hotel_10004"},{"userRole":"EXECUTOR","userId":"2079026_hotel_10004"}]`, false},
		{"wrong role", `[{"userRole":"CREATOR","userId":"2084774_hotel_10004"},{"userRole":"EXECUTOR","userId":"2103084_hotel_10004"},{"userRole":"EXECUTOR","userId":"2079026_hotel_10004"}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input taskInput
			if err := json.Unmarshal([]byte(`{"users":`+tc.users+`}`), &input); err != nil {
				t.Fatal(err)
			}
			if got := client.matchesFixedExecutors(input); got != tc.want {
				t.Errorf("matchesFixedExecutors = %t, want %t", got, tc.want)
			}
		})
	}
	cfg.FixedExecutorID = "2103084_hotel_10004, 2103084_hotel_10004"
	if _, err := NewClient(cfg); err == nil {
		t.Fatal("duplicate configured IDs were accepted")
	}
}

func TestRequestLogsTheCompleteJSONBody(t *testing.T) {
	var output bytes.Buffer
	client, err := NewClient(Config{
		BaseURL: "https://rclaw.example/agents", AgentID: 8, KeyID: "key",
		Secret: "test-secret", ExternalUserID: "tester", LoginType: "test", SourceTag: "AI电话",
		Log: slog.New(slog.NewJSONHandler(&output, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{}}`))}, nil
	})

	payload := map[string]any{
		"message": "1. 矿泉水一瓶，尽快送达",
		"message_metadata": map[string]string{
			"roomNum": "9898", "platformId": "10004",
		},
	}
	path := conversations + "/01a2974a3d047100afa3e233c0c7135d/messages/stream"
	resp, err := client.request(t.Context(), "01a2974a-3d04-7100-afa3-e233c0c7135d", http.MethodPost, path, "", payload)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	var record struct {
		Msg    string          `json:"msg"`
		CallID string          `json:"callId"`
		Method string          `json:"method"`
		Path   string          `json:"path"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatalf("decode log: %v (%s)", err, output.String())
	}
	if record.Msg != "RClaw request" || record.CallID != "01a2974a-3d04-7100-afa3-e233c0c7135d" ||
		record.Method != http.MethodPost || record.Path != path {
		t.Fatalf("log record = %+v", record)
	}
	var got map[string]any
	if err := json.Unmarshal(record.Body, &got); err != nil {
		t.Fatalf("decode logged body: %v (%s)", err, record.Body)
	}
	want := map[string]any{
		"message": "1. 矿泉水一瓶，尽快送达",
		"message_metadata": map[string]any{
			"roomNum": "9898", "platformId": "10004",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("logged body = %#v, want %#v", got, want)
	}
	if strings.Contains(output.String(), "test-secret") || strings.Contains(output.String(), "X-Api-Signature") {
		t.Fatal("request log contains signing material")
	}
}
