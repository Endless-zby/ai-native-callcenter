// SPDX-License-Identifier: Apache-2.0

package tasknotify

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

type DSHTarget string

const (
	DSHTargetUser       DSHTarget = "USER"
	DSHTargetDepartment DSHTarget = "DEPARTMENT"
	DSHTargetAll        DSHTarget = "ALL"
)

type DSHNotification struct {
	TargetType  DSHTarget `json:"targetType,omitempty"`
	ChannelCode string    `json:"channelCode,omitempty"`
	Title       string    `json:"title,omitempty"`
	Text        string    `json:"text,omitempty"`
}

var dshChannelCode = regexp.MustCompile(`^[0-9]{1,40}$`)
var dshUID = regexp.MustCompile(`^[0-9]{1,60}$`)

func (options DSHNotification) IsChannelCodeValid() bool {
	return dshChannelCode.MatchString(options.ChannelCode)
}

func (options DSHNotification) UserID(uid string) (string, error) {
	if !options.IsChannelCodeValid() {
		return "", &Failure{Code: "DSH_CHANNEL_NOT_CONFIGURED"}
	}
	if !dshUID.MatchString(uid) {
		return "", &Failure{Code: "DSH_INVALID_RECIPIENT"}
	}
	return uid + "_hotel_" + options.ChannelCode, nil
}

type DSH struct {
	endpoint *url.URL
	token    string
	client   *http.Client
}

func NewDSH(endpoint, token string) (*DSH, error) {
	target, err := notificationURL(endpoint)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(token) == "" || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("DSH MCP bearer token is required and must not contain newlines")
	}
	return &DSH{endpoint: target, token: token, client: notificationClient()}, nil
}

type mcpReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code int `json:"code"`
	} `json:"error"`
}

func (sender *DSH) Send(ctx context.Context, notice Notice) (string, error) {
	options := notice.DSHNotification
	if !options.IsChannelCodeValid() {
		return "", &Failure{Code: "DSH_CHANNEL_NOT_CONFIGURED"}
	}
	if options.TargetType == "" {
		options.TargetType = DSHTargetUser
	}
	var userID string
	if options.TargetType == DSHTargetUser {
		var err error
		userID, err = options.UserID(notice.Recipient)
		if err != nil {
			return "", err
		}
	}
	if options.Title == "" {
		options.Title = "转人工告警：" + shortLabel(notice.TaskName)
		if notice.IsTest {
			options.Title = "定时任务测试通知：" + shortLabel(notice.TaskName)
		}
	}
	if options.Text == "" {
		options.Text = message(notice)
	}
	arguments := map[string]any{
		"senderType": "SYSTEM", "targetType": options.TargetType,
		"channelCode": options.ChannelCode, "channelType": "hotel",
		"title": options.Title, "text": options.Text,
	}
	switch options.TargetType {
	case DSHTargetUser:
		arguments["recipients"] = []map[string]string{{"userId": userID}}
	case DSHTargetDepartment:
		arguments["departmentNames"] = []string{notice.Recipient}
	case DSHTargetAll:
		if notice.Recipient != "ALL" {
			return "", &Failure{Code: "DSH_INVALID_RECIPIENT"}
		}
	default:
		return "", &Failure{Code: "DSH_INVALID_TARGET"}
	}
	return "", sender.callVoiceNotify(ctx, arguments)
}

var exactUserID = regexp.MustCompile(`^[0-9]{1,60}_hotel_[0-9]{1,40}$`)

// SendExact notifies an audience whose userIds are already complete. Scheduled
// tasks keep Send, which builds userId from a raw UID. Call audit passes the
// full userId configured by the administrator.
func (sender *DSH) SendExact(ctx context.Context, options DSHNotification, recipients []string) error {
	if !options.IsChannelCodeValid() {
		return &Failure{Code: "DSH_CHANNEL_NOT_CONFIGURED"}
	}
	if options.TargetType == "" {
		options.TargetType = DSHTargetUser
	}
	if strings.TrimSpace(options.Title) == "" || strings.TrimSpace(options.Text) == "" {
		return &Failure{Code: "DSH_INVALID_RECIPIENT"}
	}
	arguments := map[string]any{
		"senderType": "SYSTEM", "targetType": options.TargetType,
		"channelCode": options.ChannelCode, "channelType": "hotel",
		"title": options.Title, "text": options.Text,
	}
	switch options.TargetType {
	case DSHTargetUser:
		ids := make([]map[string]string, 0, len(recipients))
		suffix := "_hotel_" + options.ChannelCode
		for _, id := range recipients {
			if !exactUserID.MatchString(id) || !strings.HasSuffix(id, suffix) {
				return &Failure{Code: "DSH_INVALID_RECIPIENT"}
			}
			ids = append(ids, map[string]string{"userId": id})
		}
		if len(ids) == 0 {
			return &Failure{Code: "DSH_INVALID_RECIPIENT"}
		}
		arguments["recipients"] = ids
	case DSHTargetDepartment:
		names := make([]string, 0, len(recipients))
		for _, name := range recipients {
			name = strings.TrimSpace(name)
			if name == "" || strings.ContainsAny(name, "\r\n") {
				return &Failure{Code: "DSH_INVALID_RECIPIENT"}
			}
			names = append(names, name)
		}
		if len(names) == 0 {
			return &Failure{Code: "DSH_INVALID_RECIPIENT"}
		}
		arguments["departmentNames"] = names
	case DSHTargetAll:
		if len(recipients) != 0 {
			return &Failure{Code: "DSH_INVALID_RECIPIENT"}
		}
	default:
		return &Failure{Code: "DSH_INVALID_TARGET"}
	}
	return sender.callVoiceNotify(ctx, arguments)
}

func (sender *DSH) callVoiceNotify(ctx context.Context, arguments map[string]any) error {
	headers := http.Header{"Authorization": {"Bearer " + sender.token}}
	initialized, err := sender.request(ctx, headers, "initialize", 1, map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "aicc-scheduled-tasks", "version": "1.0"},
	}, false)
	if headers.Get("Mcp-Session-Id") != "" {
		defer sender.closeSession(ctx, headers)
	}
	if err != nil {
		return err
	}
	var handshake struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(initialized, &handshake) != nil ||
		(handshake.ProtocolVersion != "2025-06-18" && handshake.ProtocolVersion != "2025-03-26" && handshake.ProtocolVersion != "2024-11-05") {
		return &Failure{Code: "DSH_MCP_PROTOCOL_VERSION"}
	}
	headers.Set("MCP-Protocol-Version", handshake.ProtocolVersion)
	if _, err := sender.request(ctx, headers, "notifications/initialized", 0, nil, false); err != nil {
		return err
	}
	result, err := sender.request(ctx, headers, "tools/call", 2, map[string]any{
		"name": "voice_notify", "arguments": arguments,
	}, true)
	if err != nil {
		return err
	}
	return dshToolOutcome(result)
}

func (sender *DSH) closeSession(ctx context.Context, headers http.Header) {
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(closeCtx, http.MethodDelete, sender.endpoint.String(), nil)
	if err != nil {
		return
	}
	request.Header = headers.Clone()
	if response, err := sender.client.Do(request); err == nil {
		response.Body.Close()
	}
}

func (sender *DSH) request(ctx context.Context, headers http.Header, method string, id int, params any, isDispatch bool) (json.RawMessage, error) {
	payload := map[string]any{"jsonrpc": "2.0", "method": method}
	if id != 0 {
		payload["id"] = id
	}
	if params != nil {
		payload["params"] = params
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, &Failure{Code: "DSH_MCP_REQUEST"}
	}
	var hasConnection atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { hasConnection.Store(true) },
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, sender.endpoint.String(), bytes.NewReader(body))
	if err != nil {
		return nil, &Failure{Code: "DSH_MCP_REQUEST"}
	}
	request.Header = headers.Clone()
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	response, err := sender.client.Do(request)
	if err != nil {
		unknown := isDispatch && hasConnection.Load()
		return nil, &Failure{Code: "DSH_MCP_TRANSPORT", Retryable: !unknown, IsUnknown: unknown}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		unknown := isDispatch && (response.StatusCode >= 500 || response.StatusCode == http.StatusRequestTimeout)
		return nil, &Failure{Code: fmt.Sprintf("DSH_MCP_HTTP_%d", response.StatusCode),
			Retryable: !unknown && (response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 || response.StatusCode == http.StatusRequestTimeout), IsUnknown: unknown}
	}
	if method == "initialize" {
		if sessionID := response.Header.Get("Mcp-Session-Id"); sessionID != "" {
			headers.Set("Mcp-Session-Id", sessionID)
		}
	}
	if id == 0 {
		return nil, nil
	}
	reply, err := readMCPReply(response, id)
	if err != nil {
		return nil, &Failure{Code: "DSH_MCP_INVALID_RESPONSE", Retryable: !isDispatch, IsUnknown: isDispatch}
	}
	if reply.Error != nil {
		code := reply.Error.Code
		unknown := isDispatch && code != -32700 && code != -32600 && code != -32601 && code != -32602
		return nil, &Failure{Code: fmt.Sprintf("DSH_MCP_RPC_%d", code), IsUnknown: unknown}
	}
	if len(reply.Result) == 0 || string(reply.Result) == "null" {
		return nil, &Failure{Code: "DSH_MCP_INVALID_RESPONSE", Retryable: !isDispatch, IsUnknown: isDispatch}
	}
	return reply.Result, nil
}

func readMCPReply(response *http.Response, id int) (mcpReply, error) {
	const maxSize = 64 << 10
	decode := func(body []byte) (mcpReply, error) {
		var reply mcpReply
		err := json.Unmarshal(body, &reply)
		if err == nil && (reply.JSONRPC != "2.0" || string(reply.ID) != fmt.Sprint(id)) {
			err = errors.New("unexpected MCP response identity")
		}
		return reply, err
	}
	mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if mediaType == "text/event-stream" {
		scanner := bufio.NewScanner(io.LimitReader(response.Body, maxSize+1))
		scanner.Buffer(make([]byte, 4096), maxSize)
		var event strings.Builder
		for scanner.Scan() {
			line := scanner.Text()
			if line == "" && event.Len() != 0 {
				reply, err := decode([]byte(event.String()))
				if err == nil {
					return reply, nil
				}
				event.Reset()
			} else if strings.HasPrefix(line, "data:") {
				event.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
				event.WriteByte('\n')
			}
		}
		return mcpReply{}, errors.New("MCP stream ended without a matching response")
	}
	if mediaType != "application/json" {
		return mcpReply{}, errors.New("unexpected MCP response content type")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxSize+1))
	if err != nil || len(body) > maxSize {
		return mcpReply{}, errors.New("could not read bounded MCP response")
	}
	return decode(body)
}

func dshToolOutcome(body json.RawMessage) error {
	var result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent json.RawMessage `json:"structuredContent"`
	}
	if json.Unmarshal(body, &result) != nil || len(result.Content) == 0 && len(result.StructuredContent) == 0 {
		return &Failure{Code: "DSH_MCP_INVALID_TOOL_RESULT", IsUnknown: true}
	}
	payloads := []json.RawMessage{result.StructuredContent}
	for _, content := range result.Content {
		if content.Type == "text" && json.Valid([]byte(content.Text)) {
			payloads = append(payloads, json.RawMessage(content.Text))
		}
	}
	for _, payload := range payloads {
		var outcome struct {
			Status             string          `json:"status"`
			Success            *bool           `json:"success"`
			Error              json.RawMessage `json:"error"`
			Code               json.RawMessage `json:"code"`
			Dispatched         *bool           `json:"dispatched"`
			SideEffectPossible *bool           `json:"side_effect_possible"`
		}
		if json.Unmarshal(payload, &outcome) != nil {
			continue
		}
		hasError := len(outcome.Error) != 0 && string(outcome.Error) != "false" && string(outcome.Error) != "null" && string(outcome.Error) != `""`
		code := strings.Trim(string(outcome.Code), `"`)
		badCode := code != "" && code != "null" && code != "0" && code != "200"
		if result.IsError || hasError || badCode || outcome.Success != nil && !*outcome.Success || strings.EqualFold(outcome.Status, "failed") || strings.EqualFold(outcome.Status, "error") {
			isSafe := outcome.Dispatched != nil && !*outcome.Dispatched && outcome.SideEffectPossible != nil && !*outcome.SideEffectPossible
			return &Failure{Code: "DSH_VOICE_NOTIFY_REJECTED", IsUnknown: !isSafe}
		}
	}
	if result.IsError {
		return &Failure{Code: "DSH_VOICE_NOTIFY_REJECTED", IsUnknown: true}
	}
	return nil
}
