// SPDX-License-Identifier: Apache-2.0

package rclaw

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/events"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

type Ledger interface {
	GetCDR(context.Context, uuid.UUID) (store.CDR, error)
	CallPlatformID(context.Context, uuid.UUID) (*string, error)
	ListCallbackMessagesForCall(context.Context, uuid.UUID) ([]string, error)
}

// Syncer owns the in-memory queue of completed calls.
type Syncer struct {
	ledger     Ledger
	client     *Client
	workOrders *WorkOrders
	queue      chan uuid.UUID
	log        *slog.Logger
}

func NewSyncer(ledger Ledger, client *Client, workOrders *WorkOrders, log *slog.Logger) *Syncer {
	return &Syncer{ledger: ledger, client: client, workOrders: workOrders, queue: make(chan uuid.UUID, 64), log: log}
}

// WorkOrders resolves the trusted room and builds the exact text sent to RClaw.
type WorkOrders struct {
	rooms map[string]map[string]string
}

func NewWorkOrders(outboundRooms string) (*WorkOrders, error) {
	rooms := make(map[string]map[string]string)
	if outboundRooms != "" {
		if err := json.Unmarshal([]byte(outboundRooms), &rooms); err != nil || rooms == nil {
			return nil, errors.New("AICC_RCLAW_OUTBOUND_ROOMS must be a JSON object keyed by platform ID and dialed number")
		}
		for platform, numbers := range rooms {
			if strings.TrimSpace(platform) == "" || numbers == nil {
				return nil, errors.New("invalid platform entry in AICC_RCLAW_OUTBOUND_ROOMS")
			}
			for number, room := range numbers {
				if strings.TrimSpace(number) == "" || !extension.MatchString(room) {
					return nil, errors.New("invalid number or room in AICC_RCLAW_OUTBOUND_ROOMS")
				}
			}
		}
	}
	return &WorkOrders{rooms: rooms}, nil
}

func (s *Syncer) Enqueue(callID uuid.UUID) {
	select {
	case s.queue <- callID:
	default:
		s.record(callID, 0, "SKIPPED", "QUEUE_FULL", "")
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
	count, result, reason, taskID := s.deliver(ctx, callID)
	s.record(callID, count, result, reason, taskID)
}

func (s *Syncer) record(callID uuid.UUID, count int, result, reason, taskID string) {
	level := slog.LevelInfo
	if result == "FAILED" || result == "UNKNOWN" || reason == "QUEUE_FULL" || reason == "ROOM_MISMATCH" {
		level = slog.LevelWarn
	}
	attrs := []slog.Attr{
		slog.Any("callId", callID),
		slog.String("sessionId", SessionID(callID)),
		slog.Int("callbackCount", count),
		slog.String("result", result),
	}
	if reason != "" {
		attrs = append(attrs, slog.String("reason", reason))
	}
	if taskID != "" {
		attrs = append(attrs, slog.String("taskId", taskID))
	}
	s.log.LogAttrs(context.Background(), level, "RClaw callback sync", attrs...)
}

// SessionID is the RClaw conversation id for a call: the call UUID as 32
// lowercase hex digits. It is derived from the call id, so every attempt for
// the same call addresses the same conversation.
func SessionID(callID uuid.UUID) string {
	return hex.EncodeToString(callID[:])
}

var (
	extension  = regexp.MustCompile("(?i)^(?:[0-9]{1,8}|[a-z][a-z0-9]{0,6}[0-9])$")
	roomPrefix = regexp.MustCompile("(?i)^(?:([a-z0-9]*[0-9])[\\t ]*(?:号?房间|号?房|号?客房|room\\b)|(?:room[\\t ]+|房间[\\t ]*|客房[\\t ]*)([a-z0-9]*[0-9]))")
)

func (s *Syncer) deliver(ctx context.Context, callID uuid.UUID) (count int, result, reason, taskID string) {
	messages, err := s.ledger.ListCallbackMessagesForCall(ctx, callID)
	if err != nil {
		return 0, "FAILED", "READ_CALLBACKS", ""
	}
	if len(messages) == 0 {
		return 0, "SKIPPED", "NO_CALLBACKS", ""
	}
	platformID, err := s.ledger.CallPlatformID(ctx, callID)
	if err != nil {
		return 0, "FAILED", "READ_PLATFORM", ""
	}
	if platformID == nil || strings.TrimSpace(*platformID) == "" {
		return 0, "SKIPPED", "NO_PLATFORM", ""
	}
	cdr, err := s.ledger.GetCDR(ctx, callID)
	if err != nil {
		return 0, "FAILED", "READ_CDR", ""
	}
	room, body, count, reason := s.workOrders.Prepare(*platformID, cdr, messages)
	if reason != "" {
		return 0, "SKIPPED", reason, ""
	}
	taskID, result, reason = s.client.submit(ctx, callID, *platformID, room, body)
	return count, result, reason, taskID
}

func (w *WorkOrders) Prepare(platformID string, cdr store.CDR, messages []string) (room, body string, count int, reason string) {
	switch events.CallType(cdr.CallType) {
	case events.CallTypeInbound:
		room = strings.TrimSpace(cdr.FromNumber)
	case events.CallTypeOutbound:
		if w != nil {
			room = w.rooms[platformID][strings.TrimSpace(cdr.ToNumber)]
		}
	}
	if !extension.MatchString(room) {
		return "", "", 0, "NO_ROOM"
	}
	body, count, matches := mergeMessages(room, messages)
	if !matches {
		return room, "", 0, "ROOM_MISMATCH"
	}
	if count == 0 {
		return room, "", 0, "NO_MESSAGE"
	}
	return room, body, count, ""
}

func mergeMessages(room string, messages []string) (string, int, bool) {
	var body strings.Builder
	count := 0
	for _, message := range messages {
		if strings.TrimSpace(message) == "" {
			continue
		}
		trimmed := strings.TrimLeftFunc(message, unicode.IsSpace)
		if match := roomPrefix.FindStringSubmatch(trimmed); match != nil {
			if match[1] != room && match[2] != room {
				return "", 0, false
			}
			message = strings.TrimLeftFunc(trimmed[len(match[0]):], func(r rune) bool {
				return unicode.IsSpace(r) || strings.ContainsRune("，,、：:；;。.-–—", r)
			})
			if message == "" {
				continue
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
