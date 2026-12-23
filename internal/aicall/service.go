// SPDX-License-Identifier: Apache-2.0

package aicall

import "github.com/rasonyang/ai-native-callcenter/internal/flow"

// serviceCallerTurns snapshots only final caller words that preceded the tool's
// response. AI speech, future barge-ins and declined acknowledgements cannot
// authorize a service option or confirm its fee.
func (s *Session) serviceCallerTurns(answered *callerTurn) []flow.ServiceCallerTurn {
	if answered == nil {
		return nil
	}
	s.ct.mu.Lock()
	defer s.ct.mu.Unlock()
	var turns []flow.ServiceCallerTurn
	for _, t := range s.ct.list {
		if t.seq <= answered.seq && t.isFinal && !t.isDeclined {
			turns = append(turns, flow.ServiceCallerTurn{Seq: t.seq, Text: t.text, At: t.finalAt})
		}
	}
	return turns
}
