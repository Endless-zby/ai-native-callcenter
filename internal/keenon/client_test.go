// SPDX-License-Identifier: Apache-2.0

package keenon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type logTestTransport func(*http.Request) (*http.Response, error)

func (f logTestTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestKeenonLogsMetadataWithoutLoggingCredentialsOrRemark(t *testing.T) {
	var output bytes.Buffer
	client := New(slog.New(slog.NewJSONHandler(&output, nil)))
	cred := Credentials{ClientID: "private-client-id", ClientSecret: "private-secret"}
	const access = "private-access-token"
	const remark = "private-guest-message"
	hotelID, callID := uuid.New(), uuid.New()
	ctx := WithLogContext(context.Background(), hotelID, callID)
	client.http.Transport = logTestTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case tokenPath:
			if err := req.ParseForm(); err != nil || req.Form.Get("client_secret") != cred.ClientSecret {
				t.Fatal("token exchange did not send the configured secret")
			}
			body = `{"access_token":"private-access-token","expires_in":7200}`
		case "/api/open/scene/v1/target/list":
			body = `{"code":610000,"data":{"list":[{"pointId":"desk"}]}}`
		case orderPath:
			var received Order
			if req.Header.Get("Authorization") != "Bearer "+access ||
				json.NewDecoder(req.Body).Decode(&received) != nil || received.Remark != remark {
				t.Fatal("order request changed the token or remark")
			}
			body = `{"code":610000,"status":true,"data":{"orderId":"vendor-123","orderStatus":110,"orderQueue":[123]}}`
		default:
			t.Fatalf("unexpected path %s", req.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if rows, err := client.Points(ctx, cred, "scene-42", "hotel"); err != nil || len(rows) != 1 {
		t.Fatalf("points = %v, %v", rows, err)
	}
	token, err := client.Prepare(ctx, cred)
	if err != nil {
		t.Fatal(err)
	}
	id, err := client.CreateOrder(ctx, token, Order{
		StoreID: "store-1", StartPoint: "desk", EndPoint: "room", EndPointName: "0801", Remark: remark,
	})
	if id != "vendor-123" || err != nil {
		t.Fatalf("order = %q, %v", id, err)
	}

	logs := output.String()
	for _, secret := range []string{cred.ClientID, cred.ClientSecret, access, remark} {
		if strings.Contains(logs, secret) {
			t.Fatal("a private field leaked into the log")
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if msg, ok := record["msg"].(string); !ok || !strings.HasPrefix(msg, LogPrefix) {
			t.Fatalf("missing delivery log prefix: %v", record["msg"])
		}
		if record["hotelId"] != hotelID.String() || record["callId"] != callID.String() {
			t.Fatal("missing hotel or call log context")
		}
	}
	for _, field := range []string{`"sceneCode":"scene-42"`, `"itemCount":1`, `"httpStatus":200`,
		`"vendorCode":610000`, `"startPoint":"desk"`, `"vendorOrderId":"vendor-123"`, `"expiresInSec":7200`,
		`"vendorOrderStatus":110`, `"queueCount":1`} {
		if !strings.Contains(logs, field) {
			t.Errorf("missing API log field %s", field)
		}
	}
}

func TestKeenonLogsRefusalWithoutVendorMessage(t *testing.T) {
	var output bytes.Buffer
	client := New(slog.New(slog.NewJSONHandler(&output, nil)))
	client.http.Transport = logTestTransport(func(req *http.Request) (*http.Response, error) {
		body := `{"code":610601,"status":false,"msg":"private-vendor-echo"}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	if _, err := client.CreateOrder(context.Background(), "private-token", Order{}); err == nil {
		t.Fatal("order refusal was accepted")
	}
	logs := output.String()
	if !strings.Contains(logs, LogPrefix+"Keenon returned a non-success code") ||
		!strings.Contains(logs, `"vendorCode":610601`) || strings.Contains(logs, "private-") {
		t.Fatal("missing refusal metadata or unexpected private content in the log")
	}
}
