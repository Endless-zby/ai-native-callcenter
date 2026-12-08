// SPDX-License-Identifier: Apache-2.0

// Package tasknotify sends scheduled task notifications through configured gateways.
package tasknotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

// Notice is one delivery to one recipient.
type Notice struct {
	DeliveryID         uuid.UUID       `json:"deliveryId"`
	TaskID             uuid.UUID       `json:"taskId"`
	Recipient          string          `json:"recipient"`
	TaskName           string          `json:"taskName"`
	DIDNumber          string          `json:"didNumber"`
	QueueName          string          `json:"queueName"`
	ThresholdSec       int             `json:"thresholdSec"`
	UnavailableSinceAt *time.Time      `json:"unavailableSinceAt,omitempty"`
	IsTest             bool            `json:"isTest"`
	SMSContent         string          `json:"-"`
	DSHNotification    DSHNotification `json:"-"`
}

type Sender interface {
	Send(ctx context.Context, notice Notice) (providerMessageID string, err error)
}

// Failure has a safe diagnostic code for the delivery history. An unknown
// outcome means the gateway may have accepted the notification.
type Failure struct {
	Code      string
	Retryable bool
	IsUnknown bool
}

func (failure *Failure) Error() string { return failure.Code }

func message(notice Notice) string {
	target := fmt.Sprintf("任务「%s」，队列「%s」", shortLabel(notice.TaskName), shortLabel(notice.QueueName))
	if notice.DIDNumber != "" {
		target += "，号码 " + notice.DIDNumber
	}
	if notice.IsTest {
		return "定时任务测试通知：" + target + "。"
	}
	duration := fmt.Sprintf("%d 秒", notice.ThresholdSec)
	if notice.ThresholdSec%60 == 0 {
		duration = fmt.Sprintf("%d 分钟", notice.ThresholdSec/60)
	}
	return fmt.Sprintf("转人工告警：%s，已连续至少 %s 无坐席可接听。请安排坐席示闲并确认话机在线。", target, duration)
}

func shortLabel(label string) string {
	label = strings.Join(strings.Fields(label), " ")
	runes := []rune(label)
	if len(runes) <= 60 {
		return label
	}
	return string(runes[:59]) + "…"
}

func notificationURL(raw string) (*url.URL, error) {
	endpoint, err := url.Parse(raw)
	if err != nil || (endpoint.Scheme != "https" && endpoint.Scheme != "http") ||
		endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" ||
		strings.Contains(raw, "#") || strings.HasSuffix(endpoint.Host, ":") {
		return nil, errors.New("notification endpoint must be an absolute HTTP(S) URL without user info or a fragment")
	}
	return endpoint, nil
}

func notificationClient() *http.Client {
	return &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

type postResult struct {
	status        int
	hasConnection bool
	err           error
}

func postJSON(ctx context.Context, client *http.Client, endpoint *url.URL, headers http.Header, body, response any) postResult {
	payload, err := json.Marshal(body)
	if err != nil {
		return postResult{err: err}
	}
	var hasConnection atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { hasConnection.Store(true) },
	})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return postResult{err: err}
	}
	request.Header = headers.Clone()
	if request.Header == nil {
		request.Header = make(http.Header)
	}
	if request.Header.Get("Content-Type") == "" {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Accept", "application/json")
	reply, err := client.Do(request)
	if err != nil {
		return postResult{hasConnection: hasConnection.Load(), err: err}
	}
	defer reply.Body.Close()
	result := postResult{status: reply.StatusCode, hasConnection: true}
	if result.isSuccess() && response != nil {
		const maxResponseSize = 64 << 10
		data, err := io.ReadAll(io.LimitReader(reply.Body, maxResponseSize+1))
		switch {
		case err != nil:
			result.err = err
		case len(data) > maxResponseSize:
			result.err = errors.New("notification response exceeds size limit")
		default:
			result.err = json.Unmarshal(data, response)
		}
	}
	return result
}

func (result postResult) isSuccess() bool {
	return result.status >= http.StatusOK && result.status < http.StatusMultipleChoices
}
