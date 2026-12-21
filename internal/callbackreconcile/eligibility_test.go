// SPDX-License-Identifier: Apache-2.0

package callbackreconcile

import (
	"testing"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

func TestNeedsReconcileKeepsAnUnansweredCallTheBotTalkedOn(t *testing.T) {
	flowID := uuid.Must(uuid.NewV7())
	customer := []store.TranscriptLine{{
		Seq: 1, Speaker: store.SpeakerCustomer, Kind: store.TranscriptKindText,
		Content: map[string]any{"text": "6点钟打扫房间"},
	}}
	botOnly := []store.TranscriptLine{{
		Seq: 1, Speaker: store.SpeakerBot, Kind: store.TranscriptKindText,
		Content: map[string]any{"text": "好的，已为您登记"},
	}}
	blankCustomer := []store.TranscriptLine{{
		Seq: 1, Speaker: store.SpeakerCustomer, Kind: store.TranscriptKindText,
		Content: map[string]any{"text": "   "},
	}}

	for _, tc := range []struct {
		name  string
		cdr   store.CDR
		lines []store.TranscriptLine
		want  bool
	}{
		{
			name:  "answered bot call with customer text",
			cdr:   store.CDR{FlowID: &flowID, Status: store.CDRStatusAnswered},
			lines: customer,
			want:  true,
		},
		{
			// A caller who spoke to the bot and then abandoned a queue, or an
			// unanswered agent leg, is NO_ANSWER on the CDR although the bot
			// may have promised a callback. The reconciler must still look.
			name:  "abandoned queue after bot conversation",
			cdr:   store.CDR{FlowID: &flowID, Status: store.CDRStatusNoAnswer, BotSec: 36},
			lines: customer,
			want:  true,
		},
		{
			name:  "unanswered call the bot never spoke on",
			cdr:   store.CDR{FlowID: &flowID, Status: store.CDRStatusNoAnswer},
			lines: customer,
			want:  false,
		},
		{
			name:  "no flow",
			cdr:   store.CDR{Status: store.CDRStatusAnswered},
			lines: customer,
			want:  false,
		},
		{
			name:  "only the bot spoke",
			cdr:   store.CDR{FlowID: &flowID, Status: store.CDRStatusAnswered},
			lines: botOnly,
			want:  false,
		},
		{
			name:  "blank customer text",
			cdr:   store.CDR{FlowID: &flowID, Status: store.CDRStatusAnswered},
			lines: blankCustomer,
			want:  false,
		},
		{
			name:  "busy with no bot conversation",
			cdr:   store.CDR{FlowID: &flowID, Status: store.CDRStatusBusy},
			lines: customer,
			want:  false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := needsReconcile(tc.cdr, tc.lines); got != tc.want {
				t.Fatalf("needsReconcile = %t, want %t", got, tc.want)
			}
		})
	}
}
