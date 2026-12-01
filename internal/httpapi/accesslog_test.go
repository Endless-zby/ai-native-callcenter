// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/esl"
)

func TestAccessLogPreservesResponseAndOmitsContent(t *testing.T) {
	for _, status := range []int{200, 204, 400, 401, 403, 404, 405, 500} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var output bytes.Buffer
			router := chi.NewRouter()
			router.Use(middleware.RequestID, accessLog(slog.New(slog.NewJSONHandler(&output, nil))))
			router.Get("/api/v1/calls/{callId}", func(responseWriter http.ResponseWriter, request *http.Request) {
				if status == 200 {
					io.WriteString(responseWriter, "unchanged download")
					return
				}
				responseWriter.WriteHeader(status)
			})
			request := httptest.NewRequest("GET", "/api/v1/calls/private-id?secret=query-sentinel", strings.NewReader("body-sentinel"))
			request.Header.Set("Authorization", "Bearer credential-sentinel")
			request.Header.Set("X-Request-ID", "request-test")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != status || response.Header().Get("X-Request-ID") != "request-test" {
				t.Fatalf("response = %d, headers = %v", response.Code, response.Header())
			}
			if status == 200 && response.Body.String() != "unchanged download" {
				t.Fatal("response content changed")
			}
			var record map[string]any
			if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
				t.Fatal(err)
			}
			if record["status"] != float64(status) || record["requestId"] != "request-test" || record["route"] != "/api/v1/calls/{callId}" {
				t.Fatalf("record = %v", record)
			}
			for _, secret := range []string{"private-id", "query-sentinel", "body-sentinel", "credential-sentinel", "unchanged download"} {
				if strings.Contains(output.String(), secret) {
					t.Errorf("logged private content %q", secret)
				}
			}
		})
	}
}

func TestAccessLogRecoveryMissesAndBoundedIdentity(t *testing.T) {
	for _, target := range []string{"/api/v1/panic", "/api/v1/private-sentinel", "/api/v1/panic?private=query"} {
		var output bytes.Buffer
		router := chi.NewRouter()
		router.Use(middleware.RequestID, accessLog(slog.New(slog.NewJSONHandler(&output, nil))), middleware.Recoverer)
		router.Get("/api/v1/panic", func(http.ResponseWriter, *http.Request) { panic("test panic") })
		request := httptest.NewRequest("GET", target, nil)
		request.Header.Set("X-Request-ID", strings.Repeat("x", 512))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		var record map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
			t.Fatal(err)
		}
		if record["status"] != float64(response.Code) || len(response.Header().Get("X-Request-ID")) > 128 {
			t.Fatalf("response/log mismatch: %v", record)
		}
		if strings.Contains(output.String(), "private-sentinel") || strings.Contains(output.String(), "private=query") {
			t.Fatal("logged a raw unmatched path or query")
		}
	}
}

func TestAccessLogPreservesStreamingAndUnwrapping(t *testing.T) {
	var output bytes.Buffer
	response := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/api/v1/events", nil)
	handler := middleware.RequestID(accessLog(slog.New(slog.NewJSONHandler(&output, nil)))(http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
		unwrapper, ok := responseWriter.(interface{ Unwrap() http.ResponseWriter })
		if !ok || unwrapper.Unwrap() != response {
			t.Fatal("response writer cannot be unwrapped")
		}
		responseWriter.Header().Set("Content-Type", "text/event-stream")
		responseWriter.WriteHeader(200)
		responseWriter.(http.Flusher).Flush()
		if !response.Flushed || response.Header().Get("X-Request-ID") == "" {
			t.Fatal("stream headers were not flushed")
		}
		io.WriteString(responseWriter, "data: unchanged\n\n")
	})))
	handler.ServeHTTP(response, request)
	if response.Body.String() != "data: unchanged\n\n" || output.Len() != 0 {
		t.Fatal("stream changed or received a duplicate access completion")
	}
}

func TestAccessLogRecordsMissesMethodsAndCancellation(t *testing.T) {
	for _, scenario := range []struct {
		method string
		path   string
		status int
	}{{"GET", "/api/v1/private-id?token=private-query", 404}, {"POST", "/api/v1/known", 405}, {"GET", "/api/v1/known", 204}} {
		var output bytes.Buffer
		router := chi.NewRouter()
		router.Use(middleware.RequestID, accessLog(slog.New(slog.NewJSONHandler(&output, nil))))
		router.Get("/api/v1/known", func(responseWriter http.ResponseWriter, request *http.Request) { responseWriter.WriteHeader(204) })
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		request := httptest.NewRequest(scenario.method, scenario.path, nil).WithContext(ctx)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		var record map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
			t.Fatal(err)
		}
		if response.Code != scenario.status || record["status"] != float64(scenario.status) || record["isCanceled"] != true {
			t.Fatalf("response/log = %d / %v", response.Code, record)
		}
		if strings.Contains(output.String(), "private-id") || strings.Contains(output.String(), "private-query") {
			t.Fatal("unmatched request leaked content")
		}
	}
}

func TestAccessLogDoesNotReportAnAbortedResponseAsSuccess(t *testing.T) {
	var output bytes.Buffer
	handler := middleware.RequestID(accessLog(slog.New(slog.NewJSONHandler(&output, nil)))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})))
	func() {
		defer func() {
			if recovered := recover(); recovered != http.ErrAbortHandler {
				t.Fatalf("abort changed: %v", recovered)
			}
		}()
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/known", nil))
	}()
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &record); err != nil {
		t.Fatal(err)
	}
	if record["status"] != float64(0) || record["outcome"] != "ABORTED" {
		t.Fatalf("abort reported as success: %v", record)
	}
}

func TestCallOperationLogPreservesUnconfirmedResult(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	callID := uuid.Must(uuid.NewV7())
	for _, scenario := range []struct {
		err     error
		outcome string
		status  int
	}{{nil, "ACCEPTED", 202}, {esl.ErrTimeout, "UNCONFIRMED", 202}, {errors.New("test switch rejection"), "FAILED", 500}} {
		output.Reset()
		request := httptest.NewRequest("POST", "/api/v1/calls/"+callID.String()+"/hangup", nil)
		request = request.WithContext(context.WithValue(request.Context(), middleware.RequestIDKey, "request-call"))
		started := logCallRequested(request, callID)
		logCallResult(request, callID, started, scenario.err)
		response := httptest.NewRecorder()
		(&Server{}).callResult(response, request, callID, scenario.err)
		if response.Code != scenario.status {
			t.Fatalf("status = %d", response.Code)
		}
		decoder := json.NewDecoder(&output)
		var requested, result map[string]any
		if err := decoder.Decode(&requested); err != nil {
			t.Fatal(err)
		}
		if err := decoder.Decode(&result); err != nil {
			t.Fatal(err)
		}
		if result["outcome"] != scenario.outcome || result["callId"] != callID.String() || result["requestId"] != "request-call" {
			t.Fatalf("result = %v", result)
		}
	}
}
