// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/config"
)

func TestSystemLogViewerProxy(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "" || request.Header.Get("Cookie") != "" {
			t.Error("application credentials reached the log viewer")
		}
		w.Header().Set("Set-Cookie", "upstream=private")
		switch request.URL.Path {
		case "/history":
			query := request.URL.Query()
			if !reflect.DeepEqual(query["events"], []string{"CALL_STARTED", "CALL_ENDED"}) ||
				query.Get("sipCallId") != "call+id@edge" || query.Has("unexpected") {
				t.Errorf("unexpected history query: %v", query)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"records":[]}`))
		case "/events":
			if request.Header.Get("Last-Event-ID") != "run:42" || request.URL.Query().Get("tail") != "0" {
				t.Error("stream did not receive the resume point and tail size")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("id: run:43\ndata: {}\n\n"))
		default:
			t.Errorf("unexpected viewer path: %s", request.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()
	_, portText, err := net.SplitHostPort(upstream.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{SystemLogsPort: port, SessionCookie: "aicc_session"}
	allowed := New(cfg, Deps{Keys: aKey("allowed", api.ScopeLogsRead)}).router()
	unscoped := New(cfg, Deps{Keys: aKey("unscoped", api.ScopeAuditRead)}).router()
	const prefix = "/api/v1/system-logs/"
	for _, tt := range []struct {
		name, resource, key string
		router              http.Handler
		status              int
		body                string
	}{
		{"anonymous page", "viewer", "", allowed, http.StatusUnauthorized, ""},
		{"unscoped script", "callbacks.js", "unscoped", unscoped, http.StatusForbidden, ""},
		{"unscoped stream", "events", "unscoped", unscoped, http.StatusForbidden, ""},
		{"unknown asset", "unknown.js", "allowed", allowed, http.StatusNotFound, ""},
		{"history", "history?events=CALL_STARTED&events=CALL_ENDED&sipCallId=call%2Bid%40edge&unexpected=1",
			"allowed", allowed, http.StatusOK, `{"records":[]}`},
		{"resume", "events?tail=0", "allowed", allowed, http.StatusOK, "id: run:43\ndata: {}\n\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, prefix+tt.resource, nil)
			if tt.key != "" {
				request.Header.Set("Authorization", "Bearer "+tt.key)
			}
			if tt.key == "allowed" {
				request.AddCookie(&http.Cookie{Name: "aicc_session", Value: "private"})
			}
			request.Header.Set("Last-Event-ID", "run:42")
			response := httptest.NewRecorder()
			tt.router.ServeHTTP(response, request)
			if response.Code != tt.status {
				t.Fatalf("HTTP %d, want %d: %s", response.Code, tt.status, response.Body)
			}
			if tt.body != "" && (response.Body.String() != tt.body || response.Header().Get("Cache-Control") != "no-store" ||
				response.Header().Get("Set-Cookie") != "") {
				t.Errorf("unexpected viewer response: %v %q", response.Header(), response.Body)
			}
		})
	}
}
