// SPDX-License-Identifier: Apache-2.0

package callchain

import "strings"

// IsIgnoredEvent reports post-call callback-reconciliation failures that are
// model-answer validation errors. The reconciler retries them internally and
// the call itself is normal, so they are not counted as call-chain anomalies
// or shown in the event list.
func IsIgnoredEvent(event Event) bool {
	if event.Code != EventCallbackReconcile {
		return false
	}
	return isIgnoredCallbackReconcileError(attrString(event, "error"))
}

// IsIgnoredAnomaly filters stale callback-reconciliation validation anomalies
// persisted before this rule existed.
func IsIgnoredAnomaly(anomaly Anomaly) bool {
	if anomaly.Code != CodeCallbackReconcileFailed {
		return false
	}
	return isIgnoredCallbackReconcileError(valueString(anomaly.Evidence["error"]))
}

func isIgnoredCallbackReconcileError(message string) bool {
	text := strings.ToLower(strings.TrimSpace(message))
	for _, prefix := range []string{
		"callback message ",
		"callback evidence ",
		"callback policy evidence ",
		"a missing callback ",
		"evidence seq ",
		"model answer is not the required json object",
		"expectedcount ",
		"model returned ",
	} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}
