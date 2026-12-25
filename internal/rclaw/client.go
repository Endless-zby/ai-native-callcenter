// SPDX-License-Identifier: Apache-2.0

package rclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

const (
	maxResponseBytes = 1 << 20
	// Error responses are diagnostic data. Keep a bounded copy so a large
	// stack trace or HTML error page cannot flood the application log.
	maxErrorResponseBytes = 64 << 10
)

// The hotel chat API's fixed request values.  The endpoint itself differs
// between test and production, so it is the one configured setting.
const (
	agentID      = "1000047"
	channelType  = "hotel"
	roleCode     = "2"
	sourceTag    = "AI电话"
	userIDPrefix = "system_hotel_"
)

const (
	// requestPrefix opens every callback message.
	requestPrefix = "根据以下信息，直接使用 hotel-task-management 生成服务动作并创建任务并返回 response："
	// currentMessage labels the JSON that carries the call's own data.
	currentMessage = "本次消息"
)

// workOrderPrompt is the fixed dispatch instruction sent with every callback
// message.  The room number and the message content come from the JSON that
// follows it (callbackPayload).
const workOrderPrompt = `工单派单规则
适用来源：消息来源（source）为"AI电话"或前端小程序扫码提交，两种来源适用同一套派单规则。

字段取值：
- 来源取自消息的 source 字段（如"AI电话"），原样记录到任务的 source 字段，不要改写；
- callId 取自消息的 callId 字段，创建任务时原样映射到任务的 sourceId 字段，不得改写或截断；同一通电话派发的所有任务使用同一个 sourceId；
- 通话/消息内容取自 message 字段，房号取自 roomNum 字段；
- message 中按"1. 2. 3."编号或多个并列需求列出时，每个需求单独派发一个任务，有几个需求派几个任务，不得合并；任务内容须带上房号（如"9898房-衣架"）。

监督人（协作人）：
- 22:00-次日10:00：只有前台工作机（值班人员）一个；
- 10:00-22:00：前台工作机（值班人员）和当日上班的文员，共两人，均须填入协作人，不得漏派。

执行人：仅由当时排班、处于上班时间内的对应岗位工作人员担任，不在班人员不派单；执行岗位以各标准服务动作中写明的岗位为准；支持多人协同，不得只派给单个人员。

派单对象必须明确到岗到人，避免工单漏发。`

type Config struct {
	// BaseURL is the complete URL of the chat endpoint.
	BaseURL string
	// TaskToken is the bearer token the hotel task list requires. It is never
	// logged.
	TaskToken string
	// Log receives the JSON request bodies sent to the chat API.  Nil uses
	// the process-wide default logger.
	Log *slog.Logger
}

type Client struct {
	endpoint    string
	taskListURL string
	taskToken   string
	http        *http.Client
	log         *slog.Logger
}

// Task is the task-platform row the admin page needs.  Summary, Status and
// CreateTime are nullable in the upstream contract.
type Task struct {
	TaskID     string
	Summary    *string
	Status     *string
	Users      []string
	CreateTime *string
}

func NewClient(cfg Config) (*Client, error) {
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("AICC_RCLAW_BASE_URL must be the absolute HTTPS URL of the hotel chat endpoint")
	}
	path := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(path, "/chat-messages") {
		return nil, errors.New("AICC_RCLAW_BASE_URL must end with /chat-messages")
	}
	taskList := *u
	taskList.Path = strings.TrimSuffix(path, "/chat-messages") + "/task/list"
	taskList.RawPath = ""
	log := cfg.Log
	if log == nil {
		log = slog.Default()
	}
	return &Client{endpoint: strings.TrimRight(u.String(), "/"), taskListURL: taskList.String(),
		taskToken: strings.TrimSpace(cfg.TaskToken), log: log, http: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}}, nil
}

// ListTasks calls the hotel task-platform list endpoint for one call.  It uses
// the configured chat endpoint's sibling task/list path and relies only on the
// work order's snapshotted call and platform identifiers.
func (c *Client) ListTasks(ctx context.Context, workOrderID, callID uuid.UUID, platformID string) ([]Task, error) {
	if strings.TrimSpace(platformID) == "" {
		return nil, errors.New("RClaw task list requires a platform id")
	}
	if c.taskToken == "" {
		return nil, errors.New("RClaw task list requires a bearer token")
	}
	target, err := url.Parse(c.taskListURL)
	if err != nil {
		return nil, fmt.Errorf("parse RClaw task list URL: %w", err)
	}
	query := target.Query()
	query.Set("source", sourceTag)
	query.Set("sourceId", callID.String())
	query.Set("channelType", channelType)
	query.Set("channelCode", platformID)
	target.RawQuery = query.Encode()

	c.log.Info("RClaw task list request",
		slog.String("workOrderId", workOrderID.String()),
		slog.String("method", http.MethodGet),
		slog.String("url", target.String()),
		slog.String("source", sourceTag),
		slog.String("sourceId", callID.String()),
		slog.String("channelType", channelType),
		slog.String("channelCode", platformID),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("build RClaw task list request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.taskToken)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request RClaw task list: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorResponseBytes+1))
		isTruncated := len(body) > maxErrorResponseBytes
		if isTruncated {
			body = body[:maxErrorResponseBytes]
		}
		c.log.Warn("RClaw task list error response",
			slog.String("workOrderId", workOrderID.String()),
			slog.String("callId", callID.String()),
			slog.Int("status", resp.StatusCode),
			slog.Int("responseBytes", len(body)),
			slog.Bool("isTruncated", isTruncated),
			slog.String("body", string(body)),
		)
		return nil, fmt.Errorf("RClaw task list returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(body) > maxResponseBytes {
		return nil, errors.New("cannot read RClaw task list response")
	}
	var envelope struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
		Message string `json:"message"`
		Data    *struct {
			Records []struct {
				TaskID     string  `json:"taskId"`
				Summary    *string `json:"summary"`
				Status     *string `json:"status"`
				CreateTime *string `json:"createTime"`
				Users      []struct {
					UserName string `json:"userName"`
				} `json:"users"`
			} `json:"records"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("decode RClaw task list response: %w", err)
	}
	if !envelope.Success || envelope.Code != "0" {
		message := strings.TrimSpace(envelope.Message)
		if message == "" {
			message = "no message"
		}
		return nil, fmt.Errorf("RClaw task list failed: code=%s message=%s", envelope.Code, message)
	}
	if envelope.Data == nil {
		return nil, errors.New("RClaw task list response has no data")
	}
	tasks := make([]Task, 0, len(envelope.Data.Records))
	for _, record := range envelope.Data.Records {
		users := make([]string, 0, len(record.Users))
		for _, user := range record.Users {
			if name := strings.TrimSpace(user.UserName); name != "" {
				users = append(users, name)
			}
		}
		tasks = append(tasks, Task{
			TaskID: record.TaskID, Summary: record.Summary, Status: record.Status,
			Users: users, CreateTime: record.CreateTime,
		})
	}
	return tasks, nil
}

type chatRequest struct {
	AgentID            string        `json:"agentId"`
	UserID             string        `json:"userId"`
	ChannelType        string        `json:"channelType"`
	ChannelCode        string        `json:"channelCode"`
	RoleCode           string        `json:"roleCode"`
	AdditionalMessages []chatMessage `json:"additionalMessages"`
}

type chatMessage struct {
	Role        string `json:"role"`
	Content     string `json:"content"`
	ContentType string `json:"contentType"`
}

// callbackPayload is the JSON placed after currentMessage.
type callbackPayload struct {
	CallID  string `json:"callId"`
	Source  string `json:"source"`
	RoomNum string `json:"roomNum"`
	Message string `json:"message"`
}

// buildContent joins the fixed instruction and the call's own message.
func buildContent(callID uuid.UUID, room, message string) (string, error) {
	payload, err := json.Marshal(callbackPayload{
		CallID: callID.String(), Source: sourceTag, RoomNum: room, Message: message,
	})
	if err != nil {
		return "", err
	}
	return requestPrefix + "\n\n" + workOrderPrompt + "\n\n" + currentMessage + "\n" + string(payload), nil
}

// submit sends one callback message and returns the numbers of the tasks the
// chat API reported as created.  A request that may have reached the API but
// whose answer cannot be read is UNKNOWN and is never sent again: a second
// request would create the same work orders twice.
func (c *Client) submit(ctx context.Context, callID uuid.UUID, platformID, room, message string) (taskIDs []string, conversationID, result, reason string, httpStatus int) {
	content, err := buildContent(callID, room, message)
	if err != nil {
		return nil, "", "UNKNOWN", "BUILD_REQUEST", 0
	}
	body, err := json.Marshal(chatRequest{
		AgentID: agentID, UserID: userIDPrefix + platformID, ChannelType: channelType,
		ChannelCode: platformID, RoleCode: roleCode,
		AdditionalMessages: []chatMessage{{Role: "user", Content: content, ContentType: "text"}},
	})
	if err != nil {
		return nil, "", "UNKNOWN", "BUILD_REQUEST", 0
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "", "UNKNOWN", "BUILD_REQUEST", 0
	}
	// Prevent replay of the POST by net/http on a stale reused connection.
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Trace-ID", callID.String())
	c.log.Info("RClaw request",
		slog.String("callId", callID.String()),
		slog.String("method", http.MethodPost),
		slog.String("url", c.endpoint),
		slog.Any("body", json.RawMessage(body)),
	)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", "UNKNOWN", "REQUEST", 0
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxErrorResponseBytes+1))
		isTruncated := len(body) > maxErrorResponseBytes
		if isTruncated {
			body = body[:maxErrorResponseBytes]
		}
		attrs := []any{
			"callId", callID.String(),
			"status", resp.StatusCode,
			"contentType", resp.Header.Get("Content-Type"),
			"responseBytes", len(body),
			"isTruncated", isTruncated,
			"body", string(body),
		}
		if readErr != nil {
			attrs = append(attrs, "readError", readErr.Error())
		}
		c.log.Warn("RClaw error response", attrs...)
		return nil, "", "UNKNOWN", "HTTP " + strconv.Itoa(resp.StatusCode), resp.StatusCode
	}
	reply, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil || len(reply) > maxResponseBytes {
		return nil, "", "UNKNOWN", "READ_RESPONSE", resp.StatusCode
	}
	text, conversationID, reason, ok := replyText(resp.Header.Get("Content-Type"), reply)
	if !ok {
		return nil, conversationID, "UNKNOWN", reason, resp.StatusCode
	}
	objects := taskReceipts(text)
	for _, object := range objects {
		if conversationID == "" {
			conversationID = object.conversationID
		}
	}
	var ids []string
	seen := make(map[string]bool, len(objects))
	for _, object := range objects {
		if object.status == "created" && !seen[object.id] {
			seen[object.id] = true
			ids = append(ids, object.id)
		}
	}
	if len(ids) > 0 {
		return ids, conversationID, "SUCCEEDED", "", resp.StatusCode
	}
	if len(objects) > 0 {
		// Tasks were named but none was created.
		return nil, conversationID, "FAILED", "TASK_NOT_CREATED", resp.StatusCode
	}
	// The API may still have created the tasks; the answer does not say.
	return nil, conversationID, "UNKNOWN", "NO_TASK_RECEIPT", resp.StatusCode
}

// replyText returns the text the chat API answered with.
func replyText(contentType string, body []byte) (text, conversationID, reason string, ok bool) {
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") {
		return readAnswerStream(body)
	}
	var envelope struct {
		ConversationID string `json:"conversation_id"`
		Answer         string `json:"answer"`
		Data           struct {
			Answer string `json:"answer"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &envelope) == nil {
		switch {
		case envelope.Answer != "":
			return envelope.Answer, envelope.ConversationID, "", true
		case envelope.Data.Answer != "":
			return envelope.Data.Answer, envelope.ConversationID, "", true
		}
	}
	// Not a chat envelope: the body itself carries the task receipts.
	return string(body), "", "", true
}

// readAnswerStream joins the answer of every event of an SSE reply.  A stream
// that ends without message_end, or that reports an error, proves nothing.
func readAnswerStream(body []byte) (text, conversationID, reason string, ok bool) {
	var answer strings.Builder
	ended := false
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimRight(line, "\r")
		data, isData := strings.CutPrefix(line, "data:")
		if !isData {
			switch strings.TrimSpace(strings.TrimPrefix(line, "event:")) {
			case "error":
				return "", conversationID, "STREAM_ERROR", false
			case "message_end":
				ended = true
			}
			continue
		}
		var item struct {
			Event          string `json:"event"`
			Answer         string `json:"answer"`
			ConversationID string `json:"conversation_id"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(data)), &item) != nil {
			continue
		}
		if conversationID == "" {
			conversationID = item.ConversationID
		}
		switch item.Event {
		case "error":
			return "", conversationID, "STREAM_ERROR", false
		case "message_end":
			ended = true
		}
		answer.WriteString(item.Answer)
	}
	if !ended {
		return "", conversationID, "STREAM_INCOMPLETE", false
	}
	return answer.String(), conversationID, "", true
}

type taskObject struct {
	id             string
	status         string
	conversationID string
}

// taskReceipts finds every object of the reply that carries an id and a
// status: one object, an array of them, or several printed one after another,
// with or without prose around them.  An id is read as written, so a long
// number keeps every digit.
func taskReceipts(text string) []taskObject {
	var objects []taskObject
	for start := 0; start < len(text); {
		if text[start] != '{' && text[start] != '[' {
			start++
			continue
		}
		dec := json.NewDecoder(strings.NewReader(text[start:]))
		dec.UseNumber()
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			start++
			continue
		}
		objects = append(objects, receiptObjects(raw)...)
		start += int(dec.InputOffset())
	}
	return objects
}

// receiptObjects returns the task receipts of one decoded JSON value.
func receiptObjects(raw json.RawMessage) []taskObject {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) == nil {
		var objects []taskObject
		for _, item := range items {
			objects = append(objects, receiptObjects(item)...)
		}
		return objects
	}
	var object struct {
		ID             json.RawMessage `json:"id"`
		Status         string          `json:"status"`
		ConversationID string          `json:"conversation_id"`
	}
	if json.Unmarshal(raw, &object) != nil || len(object.ID) == 0 || object.Status == "" {
		return nil
	}
	var id string
	if json.Unmarshal(object.ID, &id) != nil {
		id = string(object.ID)
	}
	return []taskObject{{id: id, status: object.Status, conversationID: object.ConversationID}}
}
