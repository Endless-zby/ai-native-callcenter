// SPDX-License-Identifier: Apache-2.0

package callchain

import (
	"strings"
	"time"
)

// markPostCallEvents marks warning and error events that happened after the
// call ended as POST_CALL. The call's own teardown events keep their stage.
// It returns the normalized events and the ones whose stage changed, so the
// importer can persist the correction.
func markPostCallEvents(events []Event, cdr *CDR) ([]Event, []Event) {
	if len(events) == 0 {
		return events, nil
	}
	endedAt, ok := callEndedAt(cdr, events)
	if !ok {
		return events, nil
	}
	out := append([]Event(nil), events...)
	var changed []Event
	for i := range out {
		event := &out[i]
		if event.Stage == StagePostCall || !event.OccurredAt.After(endedAt) {
			continue
		}
		if !isWarningOrErrorEvent(*event) {
			continue
		}
		event.Stage = StagePostCall
		changed = append(changed, *event)
	}
	return out, changed
}

func callEndedAt(cdr *CDR, events []Event) (time.Time, bool) {
	if cdr != nil && !cdr.EndedAt.IsZero() {
		return cdr.EndedAt, true
	}
	var end time.Time
	for _, event := range events {
		switch event.Code {
		case EventCallerLegEnded, EventAIBYESSent, EventGoodbyeGraceHangup, EventGoodbyeWithoutTool:
			if event.OccurredAt.After(end) {
				end = event.OccurredAt
			}
		}
	}
	if end.IsZero() {
		return time.Time{}, false
	}
	return end, true
}

func isWarningOrErrorEvent(event Event) bool {
	switch event.Code {
	case EventAICWarning, EventAICError:
		return true
	}
	switch strings.ToUpper(event.Status) {
	case "WARN", "WARNING", "ERROR", "FAILED", "CRITICAL":
		return true
	}
	switch strings.ToUpper(attrString(event, "level")) {
	case "WARN", "WARNING", "ERROR", "CRITICAL":
		return true
	}
	return false
}
