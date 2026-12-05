// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
)

const systemLogStreamLifetime = time.Minute

type systemLogViewer struct {
	proxy   *httputil.ReverseProxy
	streams chan struct{}
}

type systemLogViewerStatus int

func (status systemLogViewerStatus) Error() string { return http.StatusText(int(status)) }

type systemLogStreamBody struct {
	io.ReadCloser
	ctx context.Context
}

func (body systemLogStreamBody) Read(buffer []byte) (int, error) {
	count, err := body.ReadCloser.Read(buffer)
	if err != nil && errors.Is(body.ctx.Err(), context.DeadlineExceeded) {
		return count, io.EOF
	}
	return count, err
}

func newSystemLogViewer(port int) *systemLogViewer {
	if port == 0 {
		return nil
	}
	target := &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = (&net.Dialer{Timeout: 2 * time.Second}).DialContext
	transport.ResponseHeaderTimeout = 25 * time.Second
	return &systemLogViewer{
		streams: make(chan struct{}, 8),
		proxy: &httputil.ReverseProxy{
			Rewrite:   func(request *httputil.ProxyRequest) { request.SetURL(target) },
			Transport: transport,
			ModifyResponse: func(response *http.Response) error {
				if response.StatusCode != http.StatusOK {
					return systemLogViewerStatus(response.StatusCode)
				}
				response.Header.Del("Set-Cookie")
				response.Header.Del("Server")
				response.Header.Set("Cache-Control", "no-store")
				response.Header.Set("X-Content-Type-Options", "nosniff")
				response.Header.Set("Referrer-Policy", "no-referrer")
				if response.Request.URL.Path == "/events" {
					response.Body = systemLogStreamBody{ReadCloser: response.Body, ctx: response.Request.Context()}
				}
				return nil
			},
			ErrorHandler: systemLogProxyError,
		},
	}
}

func systemLogProxyError(w http.ResponseWriter, _ *http.Request, err error) {
	var status systemLogViewerStatus
	if errors.As(err, &status) {
		switch int(status) {
		case http.StatusBadRequest:
			writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid log query or expired cursor", nil)
			return
		case http.StatusTooManyRequests:
			writeError(w, http.StatusTooManyRequests, CodeRateLimited, "the log viewer is busy; retry shortly", nil)
			return
		}
	}
	writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "the log viewer is unavailable", nil)
}

func (s *Server) GetSystemLogViewer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'")
	s.serveSystemLogs(w, r, "/", nil, nil)
}

func (s *Server) GetSystemLogViewerAsset(w http.ResponseWriter, r *http.Request, asset api.GetSystemLogViewerAssetParamsAsset) {
	if !asset.Valid() {
		writeError(w, http.StatusNotFound, CodeNotFound, "unknown log viewer script", nil)
		return
	}
	s.serveSystemLogs(w, r, "/"+string(asset), nil, nil)
}

func (s *Server) GetSystemLogHistory(w http.ResponseWriter, r *http.Request, params api.GetSystemLogHistoryParams) {
	query := make(url.Values)
	for name, value := range map[string]*string{
		"text": params.Text, "event": params.Event, "callId": params.CallID, "sipCallId": params.SIPCallID,
		"requestId": params.RequestID, "channelId": params.ChannelID, "level": params.Level, "group": params.Group,
		"from": params.From, "to": params.To, "cursor": params.Cursor,
	} {
		if value != nil {
			query.Set(name, *value)
		}
	}
	if params.Events != nil {
		query["events"] = *params.Events
	}
	if params.Limit != nil {
		query.Set("limit", strconv.Itoa(*params.Limit))
	}
	s.serveSystemLogs(w, r, "/history", query, nil)
}

func (s *Server) GetSystemLogCallTrace(w http.ResponseWriter, r *http.Request, params api.GetSystemLogCallTraceParams) {
	s.serveSystemLogs(w, r, "/call-trace", url.Values{"callId": {params.CallID}}, nil)
}

func (s *Server) GetSystemLogCallbackTasks(w http.ResponseWriter, r *http.Request, params api.GetSystemLogCallbackTasksParams) {
	s.serveSystemLogs(w, r, "/callback-tasks", url.Values{"callId": {params.CallID}}, nil)
}

func (s *Server) StreamSystemLogs(w http.ResponseWriter, r *http.Request, params api.StreamSystemLogsParams) {
	if s.systemLogs == nil {
		systemLogProxyError(w, r, nil)
		return
	}
	select {
	case s.systemLogs.streams <- struct{}{}:
		defer func() { <-s.systemLogs.streams }()
	default:
		systemLogProxyError(w, r, systemLogViewerStatus(http.StatusTooManyRequests))
		return
	}
	deadline := time.Now().Add(systemLogStreamLifetime)
	if ac, ok := authFrom(r.Context()); ok && !ac.SessionExpiresAt.IsZero() && ac.SessionExpiresAt.Before(deadline) {
		deadline = ac.SessionExpiresAt
	}
	ctx, cancel := context.WithDeadline(r.Context(), deadline)
	defer cancel()
	query := make(url.Values)
	if params.Tail != nil {
		query.Set("tail", strconv.Itoa(*params.Tail))
	}
	s.serveSystemLogs(w, r.WithContext(ctx), "/events", query, params.LastEventID)
}

func (s *Server) serveSystemLogs(w http.ResponseWriter, r *http.Request, path string, query url.Values, resume *string) {
	w.Header().Set("Cache-Control", "no-store")
	if s.systemLogs == nil {
		systemLogProxyError(w, r, nil)
		return
	}
	request := r.Clone(r.Context())
	request.URL = &url.URL{Path: path, RawQuery: query.Encode()}
	request.Header = make(http.Header)
	if resume != nil {
		request.Header.Set("Last-Event-ID", *resume)
	}
	s.systemLogs.proxy.ServeHTTP(w, request)
}
