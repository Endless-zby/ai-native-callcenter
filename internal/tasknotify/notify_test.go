// SPDX-License-Identifier: Apache-2.0

package tasknotify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
)

func noticeFixture() Notice {
	return Notice{
		DeliveryID: uuid.New(), TaskID: uuid.New(), Recipient: "13912345678",
		TaskName: "酒店机器人", DIDNumber: "+861012345678", QueueName: "酒店前台",
		ThresholdSec: 1800,
	}
}

func TestSMSUsesSignedTokenAndReusesIt(t *testing.T) {
	const apiKey = "test-api-key"
	const secret = "test-api-secret"
	const token = "test&token+/="
	notice := noticeFixture()
	noncePattern := regexp.MustCompile(`^[a-zA-Z0-9]{10}$`)
	var tokenRequests, sendRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "text/plain; charset=UTF-8" ||
			r.URL.Query().Get("version") != "1.0.3" {
			t.Errorf("expected a version 1.0.3 text/plain POST, got %s %s", r.Method, r.Header.Get("Content-Type"))
		}
		switch r.URL.Path {
		case "/api/token":
			tokenRequests.Add(1)
			var request struct {
				APIKey    string `json:"apikey"`
				Time      int64  `json:"time"`
				RandomStr string `json:"random_str"`
				Signature string `json:"signature"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				return
			}
			if request.APIKey != apiKey || !noncePattern.MatchString(request.RandomStr) ||
				time.Since(time.UnixMilli(request.Time)).Abs() > 15*time.Second {
				t.Errorf("unexpected token metadata: %+v", request)
			}
			mac := hmac.New(sha256.New, []byte(secret))
			_, _ = fmt.Fprintf(mac, "apikey=%s&path=/api/token&random_str=%s&time=%d", apiKey, request.RandomStr, request.Time)
			if expected := base64.StdEncoding.EncodeToString(mac.Sum(nil)); request.Signature != expected {
				t.Errorf("invalid signature: %q", request.Signature)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"retcode": 0, "token": token, "expires_in": 7200})
		case "/api/sms/send":
			sendRequests.Add(1)
			if r.URL.Query().Get("token") != token {
				t.Error("send did not encode the token in its query")
			}
			var request struct {
				Recipients []string `json:"recipients"`
				Content    string   `json:"content"`
			}
			decoder := json.NewDecoder(r.Body)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&request); err != nil {
				t.Error(err)
				return
			}
			if len(request.Recipients) != 1 || request.Recipients[0] != notice.Recipient {
				t.Errorf("unexpected SMS metadata: %+v", request)
			}
			if !strings.HasPrefix(request.Content, "[前台]") || !strings.Contains(request.Content, "30 分钟") ||
				!strings.Contains(request.Content, "酒店前台") {
				t.Errorf("unexpected SMS text: %q", request.Content)
			}
			_, _ = fmt.Fprintf(w, `{"retcode":0,"smslist":[{"cellphone":%q,"id":"sms-record-1"}]}`, notice.Recipient)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	sender, err := NewSMS(server.URL, apiKey, secret, "前台")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		id, err := sender.Send(t.Context(), notice)
		if id != "sms-record-1" || err != nil {
			t.Fatalf("send = (%q, %v)", id, err)
		}
	}
	if tokenRequests.Load() != 1 || sendRequests.Load() != 2 {
		t.Errorf("requests = (%d tokens, %d sends)", tokenRequests.Load(), sendRequests.Load())
	}
}

func TestSMSRenewsRejectedTokenOnce(t *testing.T) {
	notice := noticeFixture()
	var tokenRequests, sendRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/token":
			_, _ = fmt.Fprintf(w, `{"retcode":0,"token":"token-%d","expires_in":7200}`, tokenRequests.Add(1))
		case "/api/sms/send":
			sendIndex := sendRequests.Add(1)
			if got, want := r.URL.Query().Get("token"), fmt.Sprintf("token-%d", sendIndex); got != want {
				t.Errorf("send token = %q, want %q", got, want)
			}
			_, _ = io.WriteString(w, `{"retcode":203}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	sender, err := NewSMS(server.URL, "key", "secret", "[前台]")
	if err != nil {
		t.Fatal(err)
	}
	_, err = sender.Send(t.Context(), notice)
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != "SMS_SEND_RETCODE_203" || !failure.Retryable || failure.IsUnknown {
		t.Fatalf("send error = %+v", err)
	}
	if tokenRequests.Load() != 2 || sendRequests.Load() != 2 {
		t.Errorf("requests = (%d tokens, %d sends)", tokenRequests.Load(), sendRequests.Load())
	}
}

func TestSMSClassifiesDeliveryFailures(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
		want   Failure
	}{
		{"provider throttle", 200, `{"retcode":204}`, Failure{Code: "SMS_SEND_RETCODE_204", Retryable: true}},
		{"invalid recipient", 200, `{"retcode":301}`, Failure{Code: "SMS_SEND_RETCODE_301"}},
		{"non-success HTTP status", 202, `{"retcode":0}`, Failure{Code: "SMS_SEND_HTTP_202", IsUnknown: true}},
		{"malformed receipt", 200, "private provider response", Failure{Code: "SMS_SEND_INVALID_RESPONSE", IsUnknown: true}},
		{"gateway error", 502, "", Failure{Code: "SMS_SEND_HTTP_502", IsUnknown: true}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var sendRequests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/token" {
					_, _ = io.WriteString(w, `{"retcode":0,"token":"mock-token","expires_in":7200}`)
					return
				}
				sendRequests.Add(1)
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.body)
			}))
			defer server.Close()
			sender, err := NewSMS(server.URL, "key", "secret", "前台")
			if err != nil {
				t.Fatal(err)
			}
			id, err := sender.Send(t.Context(), noticeFixture())
			var failure *Failure
			if id != "" || !errors.As(err, &failure) || *failure != test.want {
				t.Fatalf("send = (%q, %+v), want %+v", id, err, test.want)
			}
			if sendRequests.Load() != 1 {
				t.Errorf("send requests = %d", sendRequests.Load())
			}
		})
	}
}

func TestSMSAcceptsSuccessfulResponseWithoutRecord(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/token" {
			_, _ = io.WriteString(w, `{"retcode":0,"token":"mock-token"}`)
			return
		}
		_, _ = io.WriteString(w, `{"retcode":0}`)
	}))
	defer server.Close()
	sender, err := NewSMS(server.URL, "key", "secret", "前台")
	if err != nil {
		t.Fatal(err)
	}
	if id, err := sender.Send(t.Context(), noticeFixture()); id != "" || err != nil {
		t.Fatalf("send = (%q, %v)", id, err)
	}
}

func TestSMSSendsTheSavedBodyWithoutASignature(t *testing.T) {
	const content = "前台队列暂无坐席，请安排接听。"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.URL.Path == tokenPath {
			_, _ = io.WriteString(w, `{"retcode":0,"token":"mock-token","expires_in":300}`)
			return
		}
		if request.URL.Path != sendPath {
			t.Errorf("unexpected request path %q", request.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var payload smsRequest
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil || payload.Content != content {
			t.Errorf("message = %q, %v; want exactly %q", payload.Content, err, content)
		}
		_, _ = io.WriteString(w, `{"retcode":0}`)
	}))
	defer server.Close()
	sender, err := NewSMS(server.URL, "key", "secret", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, isTest := range []bool{true, false} {
		notice := noticeFixture()
		notice.IsTest, notice.SMSContent = isTest, content
		if _, err := sender.Send(t.Context(), notice); err != nil {
			t.Fatal(err)
		}
	}
	tooLong := noticeFixture()
	tooLong.SMSContent = strings.Repeat("字", MaxSMSContentLength+1)
	if _, err := sender.Send(t.Context(), tooLong); err == nil || err.Error() != "SMS_CONTENT_TOO_LONG" {
		t.Fatalf("oversize body returned %v", err)
	}
}

func TestWebhookUsesStableDeliveryKeyAndDoesNotFollowRedirect(t *testing.T) {
	notice := noticeFixture()
	notice.IsTest = true
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/notification" {
			t.Errorf("unexpected webhook destination: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Idempotency-Key") != notice.DeliveryID.String() || r.Header.Get("Authorization") != "Bearer mock-token" {
			t.Error("webhook headers lack delivery key or gateway authorization")
		}
		var body struct {
			DeliveryID uuid.UUID `json:"deliveryId"`
			TaskID     uuid.UUID `json:"taskId"`
			Recipient  string    `json:"recipient"`
			IsTest     bool      `json:"isTest"`
			Message    string    `json:"message"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		if body.DeliveryID != notice.DeliveryID || body.TaskID != notice.TaskID || body.Recipient != notice.Recipient ||
			!body.IsTest || !strings.Contains(body.Message, "测试通知") {
			t.Errorf("unexpected webhook payload: %+v", body)
		}
		switch requests.Add(1) {
		case 1:
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Redirect(w, r, "/unexpected", http.StatusTemporaryRedirect)
		}
	}))
	defer server.Close()
	sender, err := NewWebhook(server.URL+"/notification", "mock-token")
	if err != nil {
		t.Fatal(err)
	}
	_, err = sender.Send(t.Context(), notice)
	var failure *Failure
	if !errors.As(err, &failure) || !failure.Retryable || failure.Code != "WEBHOOK_HTTP_429" {
		t.Fatalf("throttled send = %v", err)
	}
	if _, err := sender.Send(t.Context(), notice); err != nil {
		t.Fatalf("accepted send = %v", err)
	}
	_, err = sender.Send(t.Context(), notice)
	if !errors.As(err, &failure) || failure.Retryable || failure.Code != "WEBHOOK_HTTP_307" {
		t.Fatalf("redirected send = %v", err)
	}
}

var _ Sender = (*SMS)(nil)
var _ Sender = (*Webhook)(nil)

func TestSMSCancelledBeforeConnectingIsRetryable(t *testing.T) {
	sender, err := NewSMS("http://127.0.0.1", "key", "secret", "前台")
	if err != nil {
		t.Fatal(err)
	}
	sender.token = "test-token"
	sender.expiresAt = time.Now().Add(time.Hour)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = sender.Send(ctx, noticeFixture())
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != "SMS_SEND_TRANSPORT" || !failure.Retryable || failure.IsUnknown {
		t.Fatalf("unsent notification = %v", err)
	}
}
