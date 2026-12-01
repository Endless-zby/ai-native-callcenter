// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func accessLog(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(responseWriter http.ResponseWriter, request *http.Request) {
			if request.URL.Path != "/api/v1" && !strings.HasPrefix(request.URL.Path, "/api/v1/") {
				next.ServeHTTP(responseWriter, request)
				return
			}
			requestID := middleware.GetReqID(request.Context())
			if len(requestID) > 128 || strings.IndexFunc(requestID, func(character rune) bool {
				return character < '!' || character > '~'
			}) >= 0 {
				requestID = fmt.Sprintf("sha256-%x", sha256.Sum256([]byte(requestID)))
				request = request.WithContext(context.WithValue(request.Context(), middleware.RequestIDKey, requestID))
			}
			responseWriter.Header().Set("X-Request-ID", requestID)
			recorder := middleware.NewWrapResponseWriter(responseWriter, request.ProtoMajor)
			started := time.Now()
			didReturn := false
			defer func() {
				if strings.HasPrefix(recorder.Header().Get("Content-Type"), "text/event-stream") && recorder.Status() == http.StatusOK {
					return
				}
				route := "UNMATCHED"
				if routed := chi.RouteContext(request.Context()); routed != nil {
					if pattern := routed.RoutePattern(); pattern != "" && !strings.Contains(pattern, "*") {
						route = pattern
					}
				}
				status := recorder.Status()
				outcome := "RETURNED"
				if !didReturn {
					outcome = "ABORTED"
				}
				if status == 0 && didReturn {
					status = http.StatusOK
				}
				log.InfoContext(request.Context(), "http request completed", "event", "HTTP_REQUEST_COMPLETED",
					"requestId", requestID, "method", request.Method, "route", route,
					"status", status, "outcome", outcome, "durationMs", time.Since(started).Milliseconds(),
					"responseBytes", recorder.BytesWritten(), "isCanceled", request.Context().Err() != nil)
			}()
			next.ServeHTTP(recorder, request)
			didReturn = true
		})
	}
}
