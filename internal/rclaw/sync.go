// SPDX-License-Identifier: Apache-2.0

package rclaw

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/events"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

type Ledger interface {
	GetCDR(context.Context, uuid.UUID) (store.CDR, error)
	CallPlatformID(context.Context, uuid.UUID) (*string, error)
	ListWorkOrderMessagesForCall(context.Context, uuid.UUID) ([]string, error)
}

// Syncer owns the in-memory queue of completed calls.
type Syncer struct {
	ledger Ledger
	client *Client
	queue  chan uuid.UUID
	log    *slog.Logger
}

func NewSyncer(ledger Ledger, client *Client, log *slog.Logger) *Syncer {
	return &Syncer{ledger: ledger, client: client, queue: make(chan uuid.UUID, 64), log: log}
}

func (s *Syncer) Enqueue(callID uuid.UUID) {
	select {
	case s.queue <- callID:
	default:
		s.record(callID, 0, "SKIPPED", "QUEUE_FULL", nil, "", 0, "")
	}
}

func (s *Syncer) Run(ctx context.Context) {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
			return
		case callID := <-s.queue:
			s.sync(ctx, callID)
		}
	}
}

func (s *Syncer) sync(parent context.Context, callID uuid.UUID) {
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	count, result, reason, taskIDs, conversationID, httpStatus, errorDetail := s.deliver(ctx, callID)
	s.record(callID, count, result, reason, taskIDs, conversationID, httpStatus, errorDetail)
}

func (s *Syncer) record(callID uuid.UUID, count int, result, reason string, taskIDs []string,
	conversationID string, httpStatus int, errorDetail string) {
	level := slog.LevelWarn
	if httpStatus == http.StatusOK {
		level = slog.LevelInfo
	}
	attrs := []slog.Attr{
		slog.Any("callId", callID),
		slog.Int("workOrderCount", count),
		slog.Int("taskIdCount", len(taskIDs)),
		slog.Int("httpStatus", httpStatus),
		slog.String("result", result),
	}
	if reason != "" {
		attrs = append(attrs, slog.String("reason", reason))
	}
	if errorDetail != "" {
		attrs = append(attrs, slog.String("error", errorDetail))
	}
	if len(taskIDs) > 0 {
		attrs = append(attrs, slog.String("taskId", strings.Join(taskIDs, ", ")))
	}
	if conversationID != "" {
		attrs = append(attrs, slog.String("conversationId", conversationID))
	}
	s.log.LogAttrs(context.Background(), level, "RClaw callback sync", attrs...)
}

var (
	extension  = regexp.MustCompile("(?i)^(?:[0-9]{1,8}|[a-z][a-z0-9]{0,6}[0-9])$")
	roomPrefix = regexp.MustCompile("(?i)^(?:([a-z0-9]*[0-9])[\\t ]*(?:号?房间|号?房|号?客房|room\\b)|(?:room[\\t ]+|房间[\\t ]*|客房[\\t ]*)([a-z0-9]*[0-9]))")
)

func (s *Syncer) deliver(ctx context.Context, callID uuid.UUID) (count int, result, reason string,
	taskIDs []string, conversationID string, httpStatus int, errorDetail string) {
	messages, err := s.ledger.ListWorkOrderMessagesForCall(ctx, callID)
	if err != nil {
		return 0, "FAILED", "READ_WORK_ORDERS", nil, "", 0, ""
	}
	if len(messages) == 0 {
		return 0, "SKIPPED", "NO_WORK_ORDERS", nil, "", 0, ""
	}
	platformID, err := s.ledger.CallPlatformID(ctx, callID)
	if err != nil {
		return 0, "FAILED", "READ_PLATFORM", nil, "", 0, ""
	}
	if platformID == nil || strings.TrimSpace(*platformID) == "" {
		return 0, "SKIPPED", "NO_PLATFORM", nil, "", 0, ""
	}
	cdr, err := s.ledger.GetCDR(ctx, callID)
	if err != nil {
		return 0, "FAILED", "READ_CDR", nil, "", 0, ""
	}
	room, body, count, reason := Prepare(cdr, messages)
	if reason != "" {
		return 0, "SKIPPED", reason, nil, "", 0, ""
	}
	taskIDs, conversationID, result, reason, httpStatus, errorDetail = s.client.submit(ctx, callID, *platformID, room, body)
	return count, result, reason, taskIDs, conversationID, httpStatus, errorDetail
}

// Prepare resolves the room of a finished call and builds the message sent
// to the chat API.  The room is the caller's number, which the hotel switch
// publishes for an inbound call from a room phone.  A call this platform
// placed records only the number it dialled, which is not the room number,
// so such a call is skipped.
func Prepare(cdr store.CDR, messages []string) (room, body string, count int, reason string) {
	if events.CallType(cdr.CallType) != events.CallTypeInbound {
		return "", "", 0, "NO_ROOM"
	}
	room = strings.TrimSpace(cdr.FromNumber)
	if !extension.MatchString(room) {
		return "", "", 0, "NO_ROOM"
	}
	body, count, matches := numberWorkOrders(room, messages)
	if !matches {
		return "", "", 0, "ROOM_MISMATCH"
	}
	if count == 0 {
		return "", "", 0, "NO_MESSAGE"
	}
	return room, body, count, ""
}

// numberWorkOrders turns the reconstructed work-order rows into the numbered
// message RClaw expects.  Every work-order row is kept, including its original
// wording, so the numbered entries and returned count match the work-order
// list.  A leading room number that names another room is still rejected.
func numberWorkOrders(room string, messages []string) (string, int, bool) {
	var body strings.Builder
	count := 0
	for _, message := range messages {
		message = strings.TrimSpace(message)
		if message == "" {
			continue
		}
		if match := roomPrefix.FindStringSubmatch(message); match != nil {
			if match[1] != room && match[2] != room {
				return "", 0, false
			}
		}
		count++
		if count > 1 {
			body.WriteByte('\n')
		}
		fmt.Fprintf(&body, "%d. %s", count, message)
	}
	return body.String(), count, true
}
