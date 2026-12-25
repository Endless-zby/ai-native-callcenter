// SPDX-License-Identifier: Apache-2.0

package flow

import (
	"log/slog"
	"testing"
)

const callerSpokeFlow = `{
	"id":"caller-spoke-test","specVersion":"v2","entry":"welcome","initialNode":"welcome",
	"global":{
		"persona":"You help callers.",
		"blockedHandling":{
			"target":"support_fallback","subjectSlot":"subject",
			"announce":"Would you like a colleague to help?",
			"correctionMarkers":["not that","I said"],"correctionLimit":2,
			"repeatMarkers":["again","still not"],"stalledReplyLimit":2,
			"frustrationMarkers":["this is ridiculous"]
		}
	},
	"nodes":{
		"welcome":{"instruction":"Help with requests.","transitions":[
			{"on":"CALLER_SPOKE","target":"parking","announce":"What is your plate?","condition":{"slot":"caller.transcript","op":"CONTAINS","value":"register my plate"}}
		]},
		"parking":{"instruction":"Collect the plate."},
		"support_fallback":{"instruction":"Ask whether a colleague should help."},
		"farewell":{"instruction":"Goodbye.","isTerminal":true}
	}
}`

func callerSpokeEngine(t *testing.T) *Engine {
	t.Helper()
	spec, err := Load([]byte(callerSpokeFlow))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return NewEngine(spec, LangEN, nil, slog.New(slog.DiscardHandler))
}

func TestCallerSpokeTransitionMovesBeforeModelReplyAndReturnsExactLine(t *testing.T) {
	e := callerSpokeEngine(t)
	moved, line := e.OnCallerSpoke("Please register my plate.")
	if moved != "parking" || line != "What is your plate?" {
		t.Fatalf("move=(%q,%q), want parking and its exact question", moved, line)
	}
}

func TestBlockedHandlingUsesExplicitFrustrationAndDoesNotTreatProfanityAloneAsAnger(t *testing.T) {
	e := callerSpokeEngine(t)
	if moved, _ := e.OnCallerSpoke("damn, can you help with this?"); moved != "" {
		t.Fatalf("ordinary profanity moved to %q", moved)
	}
	moved, line := e.OnCallerSpoke("This is ridiculous.")
	if moved != "support_fallback" || line != "Would you like a colleague to help?" {
		t.Fatalf("move=(%q,%q), want the fallback and its offer", moved, line)
	}
	if got, _ := e.Slot("supportFallbackOfferMade"); got != "true" {
		t.Fatalf("supportFallbackOfferMade=%v, want true", got)
	}
}

func TestBlockedHandlingRequiresRepeatedCorrectionsOrStalledRepetition(t *testing.T) {
	t.Run("two corrections", func(t *testing.T) {
		e := callerSpokeEngine(t)
		if moved, _ := e.OnCallerSpoke("not that"); moved != "" {
			t.Fatalf("first correction moved to %q", moved)
		}
		e.OnBotTurnDone(false, false)
		if moved, _ := e.OnCallerSpoke("I said the other thing"); moved != "support_fallback" {
			t.Fatalf("second correction moved to %q", moved)
		}
	})

	t.Run("repetition after stalled replies", func(t *testing.T) {
		e := callerSpokeEngine(t)
		for range 2 {
			e.OnCallerSpoke("Can you help with this request?")
			e.OnBotTurnDone(false, false)
		}
		if moved, _ := e.OnCallerSpoke("still not, I already said it"); moved != "support_fallback" {
			t.Fatalf("stalled repetition moved to %q", moved)
		}
	})
}
