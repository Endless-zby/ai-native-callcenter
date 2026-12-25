// SPDX-License-Identifier: Apache-2.0

package tasknotify

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	tokenPath           = "/api/token"
	sendPath            = "/api/sms/send"
	smsVersion          = "1.0.3"
	MaxSMSContentLength = 300
)

// SMS sends a notice through the SMS platform's token and send endpoints.
type SMS struct {
	baseURL *url.URL
	apiKey  string
	secret  string
	sign    string
	client  *http.Client

	mu        sync.Mutex
	token     string
	expiresAt time.Time
}

func NewSMS(baseURL, apiKey, secret, sign string) (*SMS, error) {
	endpoint, err := notificationURL(baseURL)
	if err != nil {
		return nil, err
	}
	if (endpoint.Path != "" && endpoint.Path != "/") || endpoint.RawPath != "" ||
		endpoint.RawQuery != "" || endpoint.ForceQuery {
		return nil, errors.New("SMS base URL must be an HTTP(S) origin")
	}
	if strings.TrimSpace(apiKey) == "" || strings.TrimSpace(secret) == "" {
		return nil, errors.New("SMS API key and secret are required")
	}
	sign = strings.TrimSpace(sign)
	if sign != "" && !((strings.HasPrefix(sign, "[") && strings.HasSuffix(sign, "]")) ||
		(strings.HasPrefix(sign, "【") && strings.HasSuffix(sign, "】"))) {
		sign = "[" + sign + "]"
	}
	return &SMS{baseURL: endpoint, apiKey: apiKey, secret: secret, sign: sign, client: notificationClient()}, nil
}

func (sms *SMS) ContentFits(content string) bool {
	return utf8.RuneCountInString(sms.sign)+utf8.RuneCountInString(content) <= MaxSMSContentLength
}

// MaxContentRunes is the room left for a message after the configured sign.
func (sms *SMS) MaxContentRunes() int {
	return max(MaxSMSContentLength-utf8.RuneCountInString(sms.sign), 0)
}

type tokenRequest struct {
	APIKey    string `json:"apikey"`
	Time      int64  `json:"time"`
	RandomStr string `json:"random_str"`
	Signature string `json:"signature"`
}

type tokenResponse struct {
	RetCode   *int   `json:"retcode"`
	Token     string `json:"token"`
	ExpiresIn int64  `json:"expires_in"`
}

func (sms *SMS) accessToken(ctx context.Context) (string, error) {
	sms.mu.Lock()
	defer sms.mu.Unlock()
	now := time.Now()
	if sms.token != "" && now.Before(sms.expiresAt) {
		return sms.token, nil
	}
	request := tokenRequest{
		APIKey:    sms.apiKey,
		Time:      now.UnixMilli(),
		RandomStr: smsNonce(),
	}
	signed := fmt.Sprintf("apikey=%s&path=%s&random_str=%s&time=%d", request.APIKey, tokenPath, request.RandomStr, request.Time)
	mac := hmac.New(sha256.New, []byte(sms.secret))
	_, _ = mac.Write([]byte(signed))
	request.Signature = base64.StdEncoding.EncodeToString(mac.Sum(nil))

	var reply tokenResponse
	result := sms.post(ctx, tokenPath, url.Values{}, request, &reply)
	if result.status != http.StatusOK {
		return "", smsHTTPFailure("SMS_TOKEN", result, true)
	}
	if result.err != nil || reply.RetCode == nil {
		return "", &Failure{Code: "SMS_TOKEN_INVALID_RESPONSE", Retryable: true}
	}
	if *reply.RetCode != 0 {
		return "", &Failure{Code: fmt.Sprintf("SMS_TOKEN_RETCODE_%d", *reply.RetCode),
			Retryable: *reply.RetCode == 200 || *reply.RetCode == 204 || *reply.RetCode == 400}
	}
	if strings.TrimSpace(reply.Token) == "" {
		return "", &Failure{Code: "SMS_TOKEN_INVALID_RESPONSE", Retryable: true}
	}
	if reply.ExpiresIn <= 0 {
		return reply.Token, nil
	}
	lifetime := time.Duration(min(reply.ExpiresIn, 24*60*60)) * time.Second
	sms.token = reply.Token
	sms.expiresAt = now.Add(lifetime - min(30*time.Second, lifetime/10))
	return sms.token, nil
}

func smsNonce() string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	var nonce [10]byte
	var randomBytes [16]byte
	written := 0
	for {
		_, _ = rand.Read(randomBytes[:])
		for _, value := range randomBytes {
			if int(value) >= 256-256%len(alphabet) {
				continue
			}
			nonce[written] = alphabet[int(value)%len(alphabet)]
			written++
			if written == len(nonce) {
				return string(nonce[:])
			}
		}
	}
}

func (sms *SMS) post(ctx context.Context, path string, query url.Values, body, reply any) postResult {
	query.Set("version", smsVersion)
	endpoint := sms.baseURL.ResolveReference(&url.URL{Path: path, RawQuery: query.Encode()})
	headers := http.Header{"Content-Type": {"text/plain; charset=UTF-8"}}
	return postJSON(ctx, sms.client, endpoint, headers, body, reply)
}

func (sms *SMS) invalidateToken(token string) {
	sms.mu.Lock()
	defer sms.mu.Unlock()
	if sms.token == token {
		sms.token = ""
	}
}

type smsRequest struct {
	Recipients []string `json:"recipients"`
	Content    string   `json:"content"`
}

type smsRecord struct {
	Cellphone string `json:"cellphone"`
	ID        string `json:"id"`
}

type smsResponse struct {
	RetCode *int            `json:"retcode"`
	Records json.RawMessage `json:"smslist"`
}

func (sms *SMS) Send(ctx context.Context, notice Notice) (string, error) {
	content := notice.SMSContent
	if content == "" {
		content = message(notice)
	}
	if !sms.ContentFits(content) {
		return "", &Failure{Code: "SMS_CONTENT_TOO_LONG"}
	}
	request := smsRequest{Recipients: []string{notice.Recipient}, Content: sms.sign + content}
	for attempt := 0; ; attempt++ {
		token, err := sms.accessToken(ctx)
		if err != nil {
			return "", err
		}
		recordID, code, err := sms.send(ctx, token, request)
		if code != 203 {
			return recordID, err
		}
		sms.invalidateToken(token)
		if attempt == 1 {
			return "", err
		}
	}
}

func (sms *SMS) send(ctx context.Context, token string, request smsRequest) (string, int, error) {
	var reply smsResponse
	result := sms.post(ctx, sendPath, url.Values{"token": {token}}, request, &reply)
	if result.status != http.StatusOK {
		return "", 0, smsHTTPFailure("SMS_SEND", result, false)
	}
	if result.err != nil || reply.RetCode == nil {
		return "", 0, &Failure{Code: "SMS_SEND_INVALID_RESPONSE", IsUnknown: true}
	}
	code := *reply.RetCode
	if code != 0 {
		return "", code, &Failure{Code: fmt.Sprintf("SMS_SEND_RETCODE_%d", code),
			Retryable: code == 203 || code == 204,
			IsUnknown: code == 400}
	}
	var records []smsRecord
	if json.Unmarshal(reply.Records, &records) == nil && len(records) == 1 &&
		records[0].Cellphone == request.Recipients[0] {
		return strings.TrimSpace(records[0].ID), 0, nil
	}
	return "", 0, nil
}

func smsHTTPFailure(prefix string, result postResult, isToken bool) *Failure {
	if result.status == 0 {
		isUnknown := !isToken && result.hasConnection
		return &Failure{Code: prefix + "_TRANSPORT", Retryable: !isUnknown, IsUnknown: isUnknown}
	}
	isTransient := result.status >= http.StatusInternalServerError || result.status == http.StatusRequestTimeout
	return &Failure{
		Code:      fmt.Sprintf("%s_HTTP_%d", prefix, result.status),
		Retryable: result.status == http.StatusTooManyRequests || (isToken && isTransient),
		IsUnknown: !isToken && (isTransient || result.isSuccess()),
	}
}
