// SPDX-License-Identifier: Apache-2.0

package rclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const (
	testPlatform = "22199"
	testRoom     = "0043"
	testMessage  = "1. 送一个彩色小皮筋\n2. 马桶报修"
)

var testCallID = uuid.MustParse("01a2974a-3d04-7100-afa3-e233c0c7135d")

// wantContent is the whole content of the one message the client sends.
const wantContent = requestPrefix + "\n\n" + workOrderPrompt + "\n\n" + currentMessage + "\n" +
	`{"callId":"01a2974a-3d04-7100-afa3-e233c0c7135d","source":"AI电话","roomNum":"0043","message":"1. 送一个彩色小皮筋\n2. 马桶报修"}`

func TestNewClientRequiresTheEndpointURL(t *testing.T) {
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"", false},
		{"http://jjstest.gzlex.com:20002/api/chat-messages", false},
		{"https://airouter.ymtcloud.com/hotelAi/dify/hotel/v2/chat-messages", true},
		{"https://jjstest.gzlex.com:20002/api/chat-messages", true},
		{"https://jjstest.gzlex.com:20002/api/task/list", false},
		{"https://airouter.ymtcloud.com/chat?x=1", false},
		{"https://user:pass@airouter.ymtcloud.com/chat", false},
		{"airouter.ymtcloud.com/chat", false},
	} {
		_, err := NewClient(Config{BaseURL: tc.url})
		if (err == nil) != tc.want {
			t.Errorf("NewClient(%q) error = %v, want ok = %t", tc.url, err, tc.want)
		}
	}
}

type sentRequest struct {
	AgentID            string        `json:"agentId"`
	UserID             string        `json:"userId"`
	ChannelType        string        `json:"channelType"`
	ChannelCode        string        `json:"channelCode"`
	RoleCode           string        `json:"roleCode"`
	AdditionalMessages []chatMessage `json:"additionalMessages"`
}

// chatClient returns a client whose every request is answered by reply and
// records the one request it received.
func chatClient(t *testing.T, reply func(*http.Request) (*http.Response, error)) (*Client, *sentRequest, *http.Header) {
	t.Helper()
	client, err := NewClient(Config{BaseURL: "https://jjstest.gzlex.com:20002/api/chat-messages"})
	if err != nil {
		t.Fatal(err)
	}
	var sent sentRequest
	var header http.Header
	client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.RequestURI() != "/api/chat-messages" || r.URL.Host != "jjstest.gzlex.com:20002" {
			t.Fatalf("request = %s %s", r.Method, r.URL.String())
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(body, &sent); err != nil {
			t.Fatalf("request body = %s: %v", body, err)
		}
		header = r.Header.Clone()
		return reply(r)
	})
	return client, &sent, &header
}

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"application/json"}},
		Body: io.NopCloser(strings.NewReader(body))}
}

func sseResponse(events ...string) *http.Response {
	var body strings.Builder
	for _, event := range events {
		body.WriteString("data: " + event + "\r\n\r\n")
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(body.String()))}
}

func event(t *testing.T, fields map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestChatRequestAndTaskReceipts(t *testing.T) {
	one := `{"id":"2135560622554796032","conversation_id":"c-1","status":"created"}`
	two := `{"id":"2135560622554796033","conversation_id":"c-1","status":"created"}`
	for _, tc := range []struct {
		name   string
		reply  *http.Response
		wantID []string
	}{
		{"one object", jsonResponse(200, one), []string{"2135560622554796032"}},
		{"object array", jsonResponse(200, "["+one+","+two+"]"), []string{"2135560622554796032", "2135560622554796033"}},
		{"objects one after another", jsonResponse(200, one+"\n"+two), []string{"2135560622554796032", "2135560622554796033"}},
		{"same task named twice", jsonResponse(200, one+"\n"+one), []string{"2135560622554796032"}},
		{"long numeric id", jsonResponse(200, `{"id":2135560622554796032,"conversation_id":"c-1","status":"created"}`), []string{"2135560622554796032"}},
		{"objects inside prose", jsonResponse(200, "已创建：\n"+one+"\n以及\n"+two), []string{"2135560622554796032", "2135560622554796033"}},
		{"answer text", jsonResponse(200, `{"answer":`+jsonQuote(one)+`,"conversation_id":"c-2"}`), []string{"2135560622554796032"}},
		{"data answer text", jsonResponse(200, `{"data":{"answer":`+jsonQuote("["+one+"]")+`}}`), []string{"2135560622554796032"}},
		{"split stream answer", sseResponse(
			event(t, map[string]any{"event": "message", "answer": `{"id":"2135560622554796032"`, "conversation_id": "c-3"}),
			event(t, map[string]any{"event": "message", "answer": `,"status":"created"}`}),
			`{"event":"message_end","conversation_id":"c-3"}`,
		), []string{"2135560622554796032"}},
		{"stream with two tasks", sseResponse(
			`{"event":"message","answer":`+jsonQuote("["+one+","+two+"]")+`}`,
			`{"event":"message_end"}`,
		), []string{"2135560622554796032", "2135560622554796033"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, sent, header := chatClient(t, func(*http.Request) (*http.Response, error) { return tc.reply, nil })
			ids, conversationID, result, reason, _ := client.submit(t.Context(), testCallID, testPlatform, testRoom, testMessage)
			if result != "SUCCEEDED" || reason != "" || !reflect.DeepEqual(ids, tc.wantID) || conversationID == "" {
				t.Fatalf("submit = %q %q %q %q", ids, conversationID, result, reason)
			}
			want := sentRequest{
				AgentID: "1000047", UserID: "system_hotel_22199", ChannelType: "hotel", ChannelCode: "22199", RoleCode: "2",
				AdditionalMessages: []chatMessage{{Role: "user", Content: wantContent, ContentType: "text"}},
			}
			if !reflect.DeepEqual(*sent, want) {
				t.Fatalf("request = %+v\nwant %+v\ncontent:\n%s", *sent, want, sent.AdditionalMessages[0].Content)
			}
			for name, value := range map[string]string{
				"Content-Type": "application/json", "X-Trace-ID": "",
				"X-Api-Key-Id": "", "X-Api-Signature": "", "X-Timestamp": "", "X-Nonce": "",
				"X-External-User-Id": "", "X-External-Login-Type": "",
			} {
				if value == "" && name != "X-Trace-ID" {
					if header.Get(name) != "" {
						t.Fatalf("request still carries header %s", name)
					}
				} else if value != "" && header.Get(name) != value {
					t.Fatalf("header %s = %q, want %q", name, header.Get(name), value)
				}
			}
			if header.Get("X-Trace-ID") == "" {
				t.Fatal("request carries no X-Trace-ID")
			}
		})
	}
}

func TestPromptMapsCallIDToSourceID(t *testing.T) {
	for _, want := range []string{
		"callid 取自输入的 callid，原样填写至任务的 sourceId",
		"基于同一个callid所创建的任务都应填写同一个 sourceId",
		"根据工单创建的任务需在标题前加入“加急”",
		"`voice_notify` 简洁通知该任务的执行人和协作人",
		"通知字数不超 15 字",
	} {
		if !strings.Contains(workOrderPrompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

func jsonQuote(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func TestChatOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, result, reason string
		wantStatus           int
		reply                func(*http.Request) (*http.Response, error)
	}{
		{"http error", "UNKNOWN", "HTTP 500", 500, func(*http.Request) (*http.Response, error) {
			return jsonResponse(500, `{"error":"boom"}`), nil
		}},
		{"transport error", "UNKNOWN", "REQUEST", 0, func(*http.Request) (*http.Response, error) {
			return nil, context.DeadlineExceeded
		}},
		{"answer without a task", "UNKNOWN", "NO_TASK_RECEIPT", 200, func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, `{"answer":"已为您登记"}`), nil
		}},
		{"task not created", "FAILED", "TASK_NOT_CREATED", 200, func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, `{"id":"1","status":"failed"}`), nil
		}},
		{"one of two created", "SUCCEEDED", "", 200, func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, `[{"id":"1","status":"created"},{"id":"2","status":"failed"}]`), nil
		}},
		{"stream without message_end", "UNKNOWN", "STREAM_INCOMPLETE", 200, func(*http.Request) (*http.Response, error) {
			return sseResponse(`{"event":"message","answer":"{\"id\":\"1\",\"status\":\"created\"}"}`), nil
		}},
		{"stream error", "UNKNOWN", "STREAM_ERROR", 200, func(*http.Request) (*http.Response, error) {
			return sseResponse("event: error", `{"event":"error","message":"boom"}`), nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, _, _ := chatClient(t, tc.reply)
			ids, _, result, reason, status := client.submit(t.Context(), uuid.New(), testPlatform, testRoom, testMessage)
			if result != tc.result || reason != tc.reason || status != tc.wantStatus {
				t.Fatalf("submit = %q %q %q status %d, want %q %q status %d",
					ids, result, reason, status, tc.result, tc.reason, tc.wantStatus)
			}
			if (len(ids) > 0) != (result == "SUCCEEDED") {
				t.Fatalf("task ids = %q with result %s", ids, result)
			}
		})
	}
}

func TestChatTimeoutNeverResends(t *testing.T) {
	calls := 0
	client, _, _ := chatClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		if r.GetBody != nil {
			t.Fatal("the request can be replayed by net/http")
		}
		return nil, context.DeadlineExceeded
	})
	_, _, result, reason, _ := client.submit(t.Context(), uuid.New(), testPlatform, testRoom, testMessage)
	if result != "UNKNOWN" || reason != "REQUEST" || calls != 1 {
		t.Fatalf("timeout = %s, %s, %d requests", result, reason, calls)
	}
}

func TestTransportErrorLogsTheConcreteError(t *testing.T) {
	var output bytes.Buffer
	client, err := NewClient(Config{
		BaseURL: "https://airouter.ymtcloud.com/hotelAi/dify/hotel/v2/chat-messages",
		Log:     slog.New(slog.NewJSONHandler(&output, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("dial tcp: lookup airouter.ymtcloud.com: no such host")
	client.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return nil, wantErr
	})
	callID := uuid.MustParse("01a2974a-3d04-7100-afa3-e233c0c7135d")
	_, _, result, reason, status := client.submit(t.Context(), callID, testPlatform, testRoom, testMessage)
	if result != "UNKNOWN" || reason != "REQUEST" || status != 0 {
		t.Fatalf("submit = %s, %s, %d", result, reason, status)
	}

	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	var record map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &record); err != nil {
		t.Fatalf("decode log: %v (%s)", err, output.String())
	}
	gotError, _ := record["error"].(string)
	if record["msg"] != "RClaw request failed" || record["callId"] != callID.String() ||
		record["url"] != client.endpoint || !strings.Contains(gotError, wantErr.Error()) {
		t.Fatalf("failure log = %v", record)
	}
	if _, ok := record["durationMs"]; !ok {
		t.Fatalf("failure log has no duration: %v", record)
	}
}

func TestRequestLogsTheCompleteJSONBody(t *testing.T) {
	var output bytes.Buffer
	client, err := NewClient(Config{
		BaseURL: "https://airouter.ymtcloud.com/hotelAi/dify/hotel/v2/chat-messages",
		Log:     slog.New(slog.NewJSONHandler(&output, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	client.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"id":"1","status":"created"}`), nil
	})
	callID := uuid.MustParse("01a2974a-3d04-7100-afa3-e233c0c7135d")
	if _, _, result, _, _ := client.submit(t.Context(), callID, testPlatform, testRoom, testMessage); result != "SUCCEEDED" {
		t.Fatal("submit did not succeed")
	}
	var record struct {
		Msg    string          `json:"msg"`
		CallID string          `json:"callId"`
		URL    string          `json:"url"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatalf("decode log: %v (%s)", err, output.String())
	}
	var logged map[string]any
	if err := json.Unmarshal(record.Body, &logged); err != nil {
		t.Fatalf("decode logged body: %v (%s)", err, record.Body)
	}
	if record.Msg != "RClaw request" || record.CallID != callID.String() ||
		record.URL != "https://airouter.ymtcloud.com/hotelAi/dify/hotel/v2/chat-messages" {
		t.Fatalf("log record = %+v", record)
	}
	messages, _ := logged["additionalMessages"].([]any)
	if logged["agentId"] != "1000047" || logged["userId"] != "system_hotel_22199" || len(messages) != 1 {
		t.Fatalf("logged body = %s", record.Body)
	}
}

func TestHTTPErrorLogsTheResponseBody(t *testing.T) {
	var output bytes.Buffer
	client, err := NewClient(Config{
		BaseURL: "https://airouter.ymtcloud.com/hotelAi/dify/hotel/v2/chat-messages",
		Log:     slog.New(slog.NewJSONHandler(&output, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	client.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(500, `{"code":"-500","message":"上游工作流异常"}`), nil
	})
	callID := uuid.MustParse("01a2974a-3d04-7100-afa3-e233c0c7135d")
	if _, _, result, reason, _ := client.submit(t.Context(), callID, testPlatform, testRoom, testMessage); result != "UNKNOWN" || reason != "HTTP 500" {
		t.Fatalf("submit = %s, %s", result, reason)
	}
	var record struct {
		Msg         string `json:"msg"`
		CallID      string `json:"callId"`
		Status      int    `json:"status"`
		Body        string `json:"body"`
		IsTruncated bool   `json:"isTruncated"`
		ReadError   string `json:"readError"`
	}
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var candidate struct {
			Msg string `json:"msg"`
		}
		if json.Unmarshal([]byte(line), &candidate) != nil || candidate.Msg != "RClaw error response" {
			continue
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
	}
	if record.Msg != "RClaw error response" || record.CallID != callID.String() || record.Status != 500 ||
		record.Body != `{"code":"-500","message":"上游工作流异常"}` || record.IsTruncated || record.ReadError != "" {
		t.Fatalf("error log = %+v; output=%s", record, output.String())
	}
}

func TestHTTPErrorLogIsBounded(t *testing.T) {
	var output bytes.Buffer
	client, err := NewClient(Config{
		BaseURL: "https://airouter.ymtcloud.com/hotelAi/dify/hotel/v2/chat-messages",
		Log:     slog.New(slog.NewJSONHandler(&output, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	client.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(500, strings.Repeat("x", maxErrorResponseBytes+50)), nil
	})
	client.submit(t.Context(), uuid.New(), testPlatform, testRoom, testMessage)
	var record struct {
		Msg         string `json:"msg"`
		Body        string `json:"body"`
		IsTruncated bool   `json:"isTruncated"`
	}
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		var candidate struct {
			Msg string `json:"msg"`
		}
		if json.Unmarshal([]byte(line), &candidate) == nil && candidate.Msg == "RClaw error response" {
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatal(err)
			}
		}
	}
	if record.Msg != "RClaw error response" || !record.IsTruncated || len(record.Body) != maxErrorResponseBytes {
		t.Fatalf("bounded log = %+v", record)
	}
}
func TestTaskListUsesTheEnvironmentEndpointAndQuery(t *testing.T) {
	workOrderID := uuid.MustParse("01a2974a-3d04-7100-afa3-e233c0c7135d")
	callID := uuid.MustParse("01a2a74c-ece9-7dbc-8887-81082dac4ba0")
	const response = `{"success":true,"code":"0","message":"","data":{"records":[{"taskId":"2136026271590621184","summary":"送水","status":"DONE","users":[{"userName":"前台工作机"},{"userName":"方忠菊"}],"createTime":"2026-12-24 17:08:43"}],"total":1}}`
	for _, tc := range []struct {
		name, baseURL, wantPath, wantChat string
	}{
		{"production", "https://airouter.ymtcloud.com/hotelAi/dify/hotel/v2/chat-messages",
			"/hotelAi/dify/hotel/v2/task/list", "/hotelAi/dify/hotel/v2/chat-messages"},
		{"test", "https://jjstest.gzlex.com:20002/api/chat-messages", "/api/task/list", "/api/chat-messages"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := NewClient(Config{BaseURL: tc.baseURL, TaskToken: "test-task-token"})
			if err != nil {
				t.Fatal(err)
			}
			var got *http.Request
			client.http.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				got = r.Clone(r.Context())
				return jsonResponse(200, response), nil
			})
			tasks, err := client.ListTasks(t.Context(), workOrderID, callID, "711")
			if err != nil {
				t.Fatal(err)
			}
			if got == nil || got.Method != http.MethodGet || got.URL.Path != tc.wantPath ||
				got.Header.Get("Authorization") != "Bearer test-task-token" ||
				got.URL.Query().Get("source") != sourceTag ||
				got.URL.Query().Get("sourceId") != callID.String() ||
				got.URL.Query().Get("channelType") != "hotel" ||
				got.URL.Query().Get("channelCode") != "711" {
				t.Fatalf("request = %#v", got)
			}
			if len(tasks) != 1 || tasks[0].TaskID != "2136026271590621184" ||
				!reflect.DeepEqual(tasks[0].Users, []string{"前台工作机", "方忠菊"}) ||
				tasks[0].CreateTime == nil || *tasks[0].CreateTime != "2026-12-24 17:08:43" {
				t.Fatalf("tasks = %#v", tasks)
			}
			// The chat endpoint itself is unchanged by adding task list support.
			if client.endpoint != tc.baseURL {
				t.Fatalf("chat endpoint = %q, want %q", client.endpoint, tc.baseURL)
			}
		})
	}
}

func TestTaskListLogsTheCompleteInput(t *testing.T) {
	workOrderID := uuid.MustParse("01a2974a-3d04-7100-afa3-e233c0c7135d")
	callID := uuid.MustParse("01a2a74c-ece9-7dbc-8887-81082dac4ba0")
	var output bytes.Buffer
	client, err := NewClient(Config{
		BaseURL:   "https://airouter.ymtcloud.com/hotelAi/dify/hotel/v2/chat-messages",
		TaskToken: "test-task-token",
		Log:       slog.New(slog.NewJSONHandler(&output, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	client.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"success":true,"code":"0","data":{"records":[]}}`), nil
	})
	if _, err := client.ListTasks(t.Context(), workOrderID, callID, "711"); err != nil {
		t.Fatal(err)
	}
	var record struct {
		Msg         string `json:"msg"`
		WorkOrderID string `json:"workOrderId"`
		URL         string `json:"url"`
		Source      string `json:"source"`
		SourceID    string `json:"sourceId"`
		ChannelType string `json:"channelType"`
		ChannelCode string `json:"channelCode"`
	}
	if err := json.Unmarshal(output.Bytes(), &record); err != nil {
		t.Fatalf("decode log: %v (%s)", err, output.String())
	}
	if record.Msg != "RClaw task list request" || record.WorkOrderID != workOrderID.String() ||
		record.SourceID != callID.String() || record.Source != sourceTag ||
		record.ChannelType != "hotel" || record.ChannelCode != "711" ||
		!strings.Contains(record.URL, "sourceId="+callID.String()) ||
		!strings.Contains(record.URL, "channelCode=711") {
		t.Fatalf("log = %+v", record)
	}
	if strings.Contains(output.String(), "test-task-token") {
		t.Fatalf("log leaks the bearer token: %s", output.String())
	}
}

func TestTaskListErrorsOnFailedEnvelopeAndHTTPError(t *testing.T) {
	client, err := NewClient(Config{BaseURL: "https://jjstest.gzlex.com:20002/api/chat-messages",
		TaskToken: "test-task-token"})
	if err != nil {
		t.Fatal(err)
	}
	for name, response := range map[string]*http.Response{
		"failed envelope": jsonResponse(200, `{"success":false,"code":"-500","message":"bad"}`),
		"http 500":        jsonResponse(500, `{"message":"boom"}`),
	} {
		t.Run(name, func(t *testing.T) {
			client.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
				return response, nil
			})
			if _, err := client.ListTasks(t.Context(), uuid.New(), uuid.New(), "711"); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

func TestTaskListRequiresABearerToken(t *testing.T) {
	client, err := NewClient(Config{BaseURL: "https://jjstest.gzlex.com:20002/api/chat-messages"})
	if err != nil {
		t.Fatal(err)
	}
	called := false
	client.http.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		called = true
		return jsonResponse(200, `{}`), nil
	})
	if _, err := client.ListTasks(t.Context(), uuid.New(), uuid.New(), "711"); err == nil || called {
		t.Fatalf("ListTasks error = %v, called = %t", err, called)
	}
}
