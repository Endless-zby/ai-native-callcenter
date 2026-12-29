// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	stateCDR       = "cdr"
	stateRule      = "rule_version"
	stateLog       = "log:"
	cdrSyncOverlap = 2 * time.Minute
)

// Service is the side-channel importer. It reads the application's own JSON
// logs and the ledger, never the call path, and periodically materialises one
// summary row per call. It is safe for more than one cycle to see the same log
// line or CDR: event keys and summary upserts are idempotent.
type Service struct {
	store        Store
	ledger       CDRLedger
	logDir       string
	recordingDir string
	lookback     time.Duration
	interval     time.Duration
	log          *slog.Logger
	now          func() time.Time
}

func NewService(store Store, ledger CDRLedger, logDir, recordingDir string, lookback, interval time.Duration, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	if interval <= 0 {
		interval = 30 * time.Second
	}
	if lookback <= 0 {
		lookback = 7 * 24 * time.Hour
	}
	return &Service{
		store: store, ledger: ledger, logDir: logDir, recordingDir: recordingDir,
		lookback: lookback, interval: interval, log: log,
		now: func() time.Time { return time.Now().UTC() },
	}
}

// Run imports immediately and then on a fixed interval until ctx ends.
func (s *Service) Run(ctx context.Context) {
	s.log.Info("call chain importer starting", "logDir", s.logDir, "interval", s.interval)
	s.cycle(ctx)
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.cycle(ctx)
		}
	}
}

func (s *Service) cycle(ctx context.Context) {
	ruleChanged := s.ruleVersionChanged(ctx)
	if ruleChanged {
		cutoff := s.now().Add(-s.lookback).UTC()
		from := cutoff.Format(time.RFC3339Nano)
		if err := s.store.SetState(ctx, stateCDR, from); err != nil {
			s.log.Warn("cannot reset call chain CDR cursor for a rule upgrade", "error", err)
			ruleChanged = false
		} else {
			s.resetLogStates(ctx, cutoff)
			s.log.Info("call chain rules upgraded; rebuilding the lookback window",
				"ruleVersion", RuleVersion)
		}
	}
	dirty, err := s.ingestLogs(ctx)
	if err != nil {
		s.log.Warn("call chain log import failed", "error", err)
	}
	from, to, err := s.cdrWindow(ctx)
	if err != nil {
		s.log.Warn("cannot read call chain CDR cursor; using lookback", "error", err)
		from = s.now().Add(-s.lookback)
		to = s.now()
	}
	ids, cdrErr := s.ledger.CallChainCDRIDsSince(ctx, from, to)
	if cdrErr != nil {
		s.log.Warn("cannot enumerate finished calls for call chain", "error", cdrErr)
	}
	for _, id := range ids {
		dirty[id] = struct{}{}
	}
	var firstErr error
	for id := range dirty {
		if err := s.rebuild(ctx, id); err != nil {
			s.log.Warn("cannot rebuild call chain summary", "callId", id, "error", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if cdrErr == nil && firstErr == nil {
		if err := s.store.SetState(ctx, stateCDR, to.UTC().Format(time.RFC3339Nano)); err != nil {
			s.log.Warn("cannot save call chain CDR cursor", "error", err)
		}
		if ruleChanged {
			if err := s.store.SetState(ctx, stateRule, RuleVersion); err != nil {
				s.log.Warn("cannot save call chain rule version", "error", err)
			}
		}
	}
	s.maybeBackfillCallerAudio(ctx)
}

func (s *Service) ruleVersionChanged(ctx context.Context) bool {
	value, ok, err := s.store.GetState(ctx, stateRule)
	if err != nil {
		s.log.Warn("cannot read call chain rule version", "error", err)
		return false
	}
	return !ok || strings.TrimSpace(value) != RuleVersion
}

// resetLogStates makes the next pass re-read the application logs inside the
// lookback window so events parsed by an older rule set are re-derived;
// IngestEvents updates an existing event key in place. Older files keep their
// saved cursor.
func (s *Service) resetLogStates(ctx context.Context, cutoff time.Time) {
	if strings.TrimSpace(s.logDir) == "" {
		return
	}
	entries, err := os.ReadDir(s.logDir)
	if err != nil {
		s.log.Warn("cannot list application logs for a rule upgrade", "error", err)
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().Before(cutoff) {
			continue
		}
		path := filepath.Join(s.logDir, entry.Name())
		if err := s.store.SetState(ctx, stateLog+path, "0:1"); err != nil {
			s.log.Warn("cannot reset application log cursor for a rule upgrade", "file", path, "error", err)
		}
	}
}

func (s *Service) cdrWindow(ctx context.Context) (time.Time, time.Time, error) {
	now := s.now().UTC()
	value, ok, err := s.store.GetState(ctx, stateCDR)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !ok || strings.TrimSpace(value) == "" {
		return now.Add(-s.lookback), now, nil
	}
	previous, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return now.Add(-s.lookback), now, nil
	}
	from := previous.Add(-cdrSyncOverlap)
	if from.Before(now.Add(-s.lookback)) {
		from = now.Add(-s.lookback)
	}
	return from, now, nil
}

func (s *Service) ingestLogs(ctx context.Context) (map[uuid.UUID]struct{}, error) {
	dirty := make(map[uuid.UUID]struct{})
	if strings.TrimSpace(s.logDir) == "" {
		return dirty, nil
	}
	entries, err := os.ReadDir(s.logDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return dirty, nil
		}
		return dirty, err
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		files = append(files, filepath.Join(s.logDir, entry.Name()))
	}
	sort.Strings(files)
	cutoff := s.now().Add(-s.lookback)
	for _, path := range files {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		key := stateLog + path
		value, exists, err := s.store.GetState(ctx, key)
		if err != nil {
			return dirty, err
		}
		if !exists && info.ModTime().Before(cutoff) {
			continue
		}
		offset, lineNo := parseLogState(value)
		if offset > info.Size() || offset < 0 {
			offset, lineNo = 0, 1
		}
		if offset == info.Size() {
			continue
		}
		events, nextOffset, nextLine, err := readLogFile(path, offset, lineNo)
		if err != nil {
			s.log.Warn("cannot read application log for call chain", "file", path, "error", err)
			continue
		}
		if len(events) > 0 {
			if err := s.store.IngestEvents(ctx, events); err != nil {
				s.log.Warn("cannot persist call chain log events", "file", path, "error", err)
				continue
			}
			for _, event := range events {
				dirty[event.CallID] = struct{}{}
			}
		}
		if err := s.store.SetState(ctx, key, formatLogState(nextOffset, nextLine)); err != nil {
			s.log.Warn("cannot save call chain log cursor", "file", path, "error", err)
		}
	}
	return dirty, nil
}

func readLogFile(path string, offset int64, lineNo int) ([]Event, int64, int, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, offset, lineNo, err
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil, offset, lineNo, err
	}
	reader := bufio.NewReaderSize(file, 64*1024)
	base := filepath.Base(path)
	var events []Event
	current := offset
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) == 0 {
			if readErr == io.EOF {
				break
			}
			return events, current, lineNo, readErr
		}
		complete := bytes.HasSuffix(line, []byte("\n"))
		if !complete {
			// The writer may be in the middle of this line. Leave the cursor at
			// its start so the next cycle reads it in full.
			break
		}
		trimmed := bytes.TrimSpace(line)
		if event, ok := ParseLogLine(base, lineNo, trimmed); ok {
			events = append(events, event)
		}
		current += int64(len(line))
		lineNo++
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return events, current, lineNo, readErr
		}
	}
	return events, current, lineNo, nil
}

func (s *Service) rebuild(ctx context.Context, callID uuid.UUID) error {
	cdr, hasCDR, err := s.ledger.CallChainCDR(ctx, callID)
	if err != nil {
		return err
	}
	var cdrPtr *CDR
	if hasCDR {
		cdrPtr = &cdr
	}
	queueEvents, err := s.ledger.CallChainQueueEvents(ctx, callID)
	if err != nil {
		return err
	}
	if len(queueEvents) > 0 {
		if err := s.store.IngestEvents(ctx, queueEventEvents(callID, queueEvents)); err != nil {
			return err
		}
	}
	events, err := s.store.LoadEvents(ctx, callID)
	if err != nil {
		return err
	}
	if cdrPtr == nil && len(events) == 0 {
		return nil
	}
	events, changed := markPostCallEvents(events, cdrPtr)
	if len(changed) > 0 {
		if err := s.store.IngestEvents(ctx, changed); err != nil {
			return err
		}
	}
	summary, anomalies := BuildSummary(callID, events, cdrPtr, queueEvents)
	return s.store.SaveResult(ctx, summary, anomalies)
}

func queueEventEvents(callID uuid.UUID, queueEvents []QueueEvent) []Event {
	events := make([]Event, 0, len(queueEvents))
	for _, event := range queueEvents {
		name := strings.ToUpper(strings.TrimSpace(event.Event))
		code := "QUEUE_" + name
		source, target, protocol := "CALLER", "QUEUE", "JOIN"
		switch name {
		case "JOINED":
			code, source, target, protocol = EventQueueJoined, "CALLER", "QUEUE", "JOIN"
		case "OFFERED":
			code, source, target, protocol = EventQueueOffered, "QUEUE", "AGENT", "OFFER"
		case "BRIDGED":
			code, source, target, protocol = EventQueueBridged, "QUEUE", "AGENT", "BRIDGE"
		case "ABANDONED":
			code, source, target, protocol = EventQueueAbandoned, "CALLER", "QUEUE", "ABANDON"
		case "LEFT":
			code, source, target, protocol = EventQueueLeft, "QUEUE", "AICC", "LEFT"
		}
		agent := ""
		if event.AgentID != nil {
			agent = event.AgentID.String()
		}
		key := fmt.Sprintf("queue:%s:%s:%s:%d:%s:%s",
			callID, event.OccurredAt.UTC().Format(time.RFC3339Nano), name, event.WaitMs,
			event.QueueID, agent)
		events = append(events, Event{
			CallID: callID, Key: key, OccurredAt: event.OccurredAt, Stage: StageQueue,
			Code: code, Source: "FS", Actor: "QUEUE", SourceRole: source, TargetRole: target,
			Transport: "ESL", Protocol: protocol, Status: name, Leg: "QUEUE",
			QueueID: &event.QueueID, AgentID: event.AgentID,
			Attributes: map[string]any{"event": name, "waitMs": event.WaitMs},
			Raw:        map[string]any{"table": "queue_events", "queueId": event.QueueID, "agentId": event.AgentID},
		})
	}
	return events
}

func parseLogState(value string) (int64, int) {
	parts := strings.SplitN(strings.TrimSpace(value), ":", 2)
	if len(parts) != 2 {
		return 0, 1
	}
	offset, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || offset < 0 {
		offset = 0
	}
	line, err := strconv.Atoi(parts[1])
	if err != nil || line < 1 {
		line = 1
	}
	return offset, line
}

func formatLogState(offset int64, line int) string {
	return strconv.FormatInt(offset, 10) + ":" + strconv.Itoa(line)
}
