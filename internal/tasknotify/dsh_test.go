// SPDX-License-Identifier: Apache-2.0

package tasknotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDSHCallsVoiceNotifyWithTheSelectedAudience(t *testing.T) {
	for _, target := range []DSHTarget{DSHTargetUser, DSHTargetDepartment, DSHTargetAll} {
		for _, isSSE := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/SSE=%t", target, isSSE), func(t *testing.T) {
				var calls, closes, notifications atomic.Int32
				notice := noticeFixture()
				notice.Recipient = "2078974"
				if target == DSHTargetDepartment {
					notice.Recipient = "Customer support"
				} else if target == DSHTargetAll {
					notice.Recipient = "ALL"
				}
				notice.DSHNotification = DSHNotification{TargetType: target, ChannelCode: "10190", Title: "Queue alert", Text: "Please check the front desk."}
				server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
					if request.Header.Get("Authorization") != "Bearer private-key" {
						t.Error("missing bearer authentication")
					}
					if request.Method == http.MethodDelete {
						closes.Add(1)
						if request.Header.Get("Mcp-Session-Id") != "session-1" {
							t.Error("session was not closed by its ID")
						}
						writer.WriteHeader(http.StatusNoContent)
						return
					}
					if request.Header.Get("Accept") != "application/json, text/event-stream" {
						t.Error("MCP accept types missing")
					}
					var payload struct {
						ID     int    `json:"id"`
						Method string `json:"method"`
						Params struct {
							Name      string                     `json:"name"`
							Arguments map[string]json.RawMessage `json:"arguments"`
						} `json:"params"`
					}
					if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
						t.Error(err)
						return
					}
					var result any
					switch payload.Method {
					case "initialize":
						writer.Header().Set("Mcp-Session-Id", "session-1")
						result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "workbench", "version": "2"}}
					case "notifications/initialized":
						notifications.Add(1)
						writer.WriteHeader(http.StatusAccepted)
						return
					case "tools/call":
						calls.Add(1)
						if notifications.Load() != 1 || payload.Params.Name != "voice_notify" ||
							request.Header.Get("Mcp-Session-Id") != "session-1" || request.Header.Get("MCP-Protocol-Version") != "2025-06-18" {
							t.Error("tool called without the initialized session and version")
						}
						arguments := payload.Params.Arguments
						if string(arguments["senderType"]) != `"SYSTEM"` || string(arguments["targetType"]) != fmt.Sprintf("%q", target) ||
							string(arguments["channelType"]) != `"hotel"` || string(arguments["channelCode"]) != `"10190"` ||
							string(arguments["title"]) != `"Queue alert"` || string(arguments["text"]) != `"Please check the front desk."` {
							t.Errorf("incorrect notification arguments: %s", arguments)
						}
						switch target {
						case DSHTargetUser:
							if string(arguments["recipients"]) != `[{"userId":"2078974_hotel_10190"}]` || len(arguments) != 7 {
								t.Error("USER must combine the UID with the selected hotel channel")
							}
						case DSHTargetDepartment:
							if string(arguments["departmentNames"]) != `["Customer support"]` || len(arguments) != 7 {
								t.Error("DEPARTMENT must use exact department names only")
							}
						case DSHTargetAll:
							if len(arguments) != 6 {
								t.Error("ALL must not include recipient selectors")
							}
						}
						result = map[string]any{"content": []map[string]string{{"type": "text", "text": `{"status":"success","code":200}`}}, "isError": false}
					default:
						t.Errorf("unexpected method %s", payload.Method)
					}
					reply := map[string]any{"jsonrpc": "2.0", "id": payload.ID, "result": result}
					if isSSE {
						writer.Header().Set("Content-Type", "text/event-stream")
						encoded, _ := json.Marshal(reply)
						fmt.Fprintf(writer, ": keepalive\n\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\nevent: message\ndata: %s\n\n", encoded)
						writer.(http.Flusher).Flush()
						<-request.Context().Done()
					} else {
						writer.Header().Set("Content-Type", "application/json")
						_ = json.NewEncoder(writer).Encode(reply)
					}
				}))
				defer server.Close()
				sender, err := NewDSH(server.URL, "private-key")
				if err != nil {
					t.Fatal(err)
				}
				if _, err := sender.Send(context.Background(), notice); err != nil {
					t.Fatal(err)
				}
				if calls.Load() != 1 || closes.Load() != 1 {
					t.Fatalf("tool calls=%d, session closes=%d", calls.Load(), closes.Load())
				}
			})
		}
	}
}

func TestDSHDoesNotRetryAmbiguousToolCallsOrExposeUpstreamErrors(t *testing.T) {
	for _, test := range []struct {
		name      string
		status    int
		body      string
		wantCode  string
		isUnknown bool
		retryable bool
	}{
		{name: "forbidden before dispatch", body: `{"jsonrpc":"2.0","id":2,"result":{"isError":true,"content":[{"type":"text","text":"{\"status\":\"failed\",\"error\":true,\"dispatched\":false,\"side_effect_possible\":false,\"message\":\"private-key\"}"}]}}`, wantCode: "DSH_VOICE_NOTIFY_REJECTED"},
		{name: "unmarked business failure", body: `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"{\"success\":false,\"message\":\"private-key\"}"}]}}`, wantCode: "DSH_VOICE_NOTIFY_REJECTED", isUnknown: true},
		{name: "structured failure", body: `{"jsonrpc":"2.0","id":2,"result":{"structuredContent":{"code":500,"message":"private-key"}}}`, wantCode: "DSH_VOICE_NOTIFY_REJECTED", isUnknown: true},
		{name: "invalid tool", body: `{"jsonrpc":"2.0","id":2,"error":{"code":-32601,"message":"private-key"}}`, wantCode: "DSH_MCP_RPC_-32601"},
		{name: "internal tool failure", body: `{"jsonrpc":"2.0","id":2,"error":{"code":-32603,"message":"private-key"}}`, wantCode: "DSH_MCP_RPC_-32603", isUnknown: true},
		{name: "lost reply", body: `{`, wantCode: "DSH_MCP_INVALID_RESPONSE", isUnknown: true},
		{name: "wrong identity", body: `{"jsonrpc":"2.0","id":3,"result":{"content":[]}}`, wantCode: "DSH_MCP_INVALID_RESPONSE", isUnknown: true},
		{name: "empty result", body: `{"jsonrpc":"2.0","id":2,"result":{}}`, wantCode: "DSH_MCP_INVALID_TOOL_RESULT", isUnknown: true},
		{name: "too large", body: strings.Repeat("x", 65537), wantCode: "DSH_MCP_INVALID_RESPONSE", isUnknown: true},
		{name: "overloaded", status: 429, wantCode: "DSH_MCP_HTTP_429", retryable: true},
		{name: "unauthorized", status: 401, wantCode: "DSH_MCP_HTTP_401"},
		{name: "gateway failed after send", status: 502, wantCode: "DSH_MCP_HTTP_502", isUnknown: true},
		{name: "redirect", status: 307, wantCode: "DSH_MCP_HTTP_307"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				var payload struct {
					Method string `json:"method"`
				}
				if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
					t.Error(err)
					return
				}
				writer.Header().Set("Content-Type", "application/json")
				switch payload.Method {
				case "initialize":
					fmt.Fprint(writer, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}`)
				case "notifications/initialized":
					writer.WriteHeader(202)
				case "tools/call":
					calls.Add(1)
					if test.status != 0 {
						writer.WriteHeader(test.status)
					}
					fmt.Fprint(writer, test.body)
				}
			}))
			defer server.Close()
			sender, err := NewDSH(server.URL, "private-key")
			if err != nil {
				t.Fatal(err)
			}
			notice := noticeFixture()
			notice.DSHNotification.ChannelCode = "10190"
			_, err = sender.Send(context.Background(), notice)
			var failure *Failure
			if !errors.As(err, &failure) || failure.Code != test.wantCode || failure.IsUnknown != test.isUnknown || failure.Retryable != test.retryable {
				t.Fatalf("failure=%+v, error=%v", failure, err)
			}
			if calls.Load() != 1 || strings.Contains(err.Error(), "private-key") {
				t.Fatal("tool retried or private upstream error leaked")
			}
		})
	}
}

func TestDSHRejectsInvalidConfiguration(t *testing.T) {
	for _, test := range []struct{ endpoint, token string }{
		{"", "token"}, {"https://example.com/mcp", ""}, {"https://example.com/mcp", "token\r\ninjected"},
		{"https://user:password@example.com/mcp", "token"}, {"https://example.com/mcp#fragment", "token"},
	} {
		if _, err := NewDSH(test.endpoint, test.token); err == nil {
			t.Fatal("accepted invalid DSH configuration")
		}
	}
}

func TestDSHUsesDynamicHotelChannelsAndRejectsIncompleteDestinations(t *testing.T) {
	for _, test := range []struct {
		uid     string
		channel string
		want    string
	}{
		{uid: "2078974", channel: "10190", want: "2078974_hotel_10190"},
		{uid: "123", channel: "90001", want: "123_hotel_90001"},
		{uid: "000123", channel: "00190", want: "000123_hotel_00190"},
		{uid: "2078974_hotel_10190", channel: "10190"},
		{uid: "2078974", channel: ""},
		{uid: "2078974", channel: "hotel_10190"},
		{uid: "2078974", channel: strings.Repeat("1", 41)},
		{uid: strings.Repeat("1", 61), channel: "10190"},
	} {
		options := DSHNotification{ChannelCode: test.channel}
		got, err := options.UserID(test.uid)
		if test.want != "" {
			if err != nil || got != test.want {
				t.Fatalf("user ID=%q, %v, want %q", got, err, test.want)
			}
		} else if err == nil {
			t.Fatal("invalid channel or UID accepted")
		}
	}
	sender, err := NewDSH("https://unused.invalid/mcp", "private-key")
	if err != nil {
		t.Fatal(err)
	}
	_, err = sender.Send(context.Background(), noticeFixture())
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != "DSH_CHANNEL_NOT_CONFIGURED" || failure.IsUnknown || failure.Retryable {
		t.Fatalf("legacy notification must fail before contacting MCP: %+v, %v", failure, err)
	}
}
