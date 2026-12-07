// SPDX-License-Identifier: Apache-2.0

package tasknotify

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// Webhook sends notices to a configured notification gateway.
type Webhook struct {
	endpoint *url.URL
	token    string
	client   *http.Client
}

func NewWebhook(endpoint, token string) (*Webhook, error) {
	target, err := notificationURL(endpoint)
	if err != nil {
		return nil, err
	}
	return &Webhook{endpoint: target, token: token, client: notificationClient()}, nil
}

type webhookRequest struct {
	Notice
	Message string `json:"message"`
}

func (webhook *Webhook) Send(ctx context.Context, notice Notice) (string, error) {
	headers := make(http.Header)
	headers.Set("Idempotency-Key", notice.DeliveryID.String())
	if webhook.token != "" {
		headers.Set("Authorization", "Bearer "+webhook.token)
	}
	result := postJSON(ctx, webhook.client, webhook.endpoint, headers, webhookRequest{notice, message(notice)}, nil)
	switch {
	case result.status == 0:
		return "", &Failure{Code: "WEBHOOK_TRANSPORT", Retryable: true}
	case !result.isSuccess():
		return "", &Failure{Code: fmt.Sprintf("WEBHOOK_HTTP_%d", result.status),
			Retryable: result.status == http.StatusRequestTimeout ||
				result.status == http.StatusTooManyRequests || result.status >= http.StatusInternalServerError}
	default:
		return "", nil
	}
}
