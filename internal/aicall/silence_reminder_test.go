// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"fmt"
	"strings"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/flow"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

func TestSilenceReminderChoosesContextWithoutRepeatingBusiness(t *testing.T) {
	for _, tc := range []struct {
		text, scene string
		count       int
	}{
		{"足疗项目是泡足和足底按摩。", "AFTER_ANSWER", 1},
		{"请问您需要预约足疗服务吗？", "AWAITING_REPLY", 1},
		{"请问您需要几份？", "AWAITING_REPLY", 1},
		{"请问还有什么可以帮您？", "CONTINUE", 1},
		{"您还有想了解的吗？", "CONTINUE", 1},
		{"请问您需要预约足疗服务吗？", "CONTINUE", 2},
		{"", "GENERAL", 1},
	} {
		t.Run(fmt.Sprintf("%s/%d/%s", tc.scene, tc.count, tc.text), func(t *testing.T) {
			var state silenceReminderState
			state.observeBot(2, tc.text)
			r := state.next(flow.LangZH, tc.count, false)
			if r.scene != tc.scene {
				t.Fatalf("scene = %s, want %s", r.scene, tc.scene)
			}
			if strings.Contains(r.line, "足疗") || strings.Contains(r.line, "几份") {
				t.Fatalf("reminder repeated the business question: %s", r.line)
			}
			if len(detectClaims(r.line)) != 0 {
				t.Fatalf("a reminder makes an action or farewell claim: %s", r.line)
			}
		})
	}
}

func TestSilenceReminderAvoidsUsedAndSpokenLinesWithinTheCall(t *testing.T) {
	for _, lang := range []string{flow.LangZH, flow.LangEN} {
		t.Run(lang, func(t *testing.T) {
			var state silenceReminderState
			seen := map[string]bool{}
			for range 4 {
				r := state.next(lang, 2, false)
				if seen[r.line] {
					t.Fatalf("reused %q before all variants were used", r.line)
				}
				seen[r.line] = true
			}
			for range 20 {
				last := state.lastLine
				if r := state.next(lang, 2, false); r.line == last {
					t.Fatalf("adjacent reminders repeat: %q", r.line)
				}
			}
			state = silenceReminderState{}
			spoken := silenceReminderLines(lang, "AFTER_ANSWER")[0]
			state.observeBot(3, spoken)
			state.observeBot(2, "stale question?")
			if state.lastText != spoken {
				t.Fatal("a late transcript replaced the latest bot words")
			}
			if r := state.next(lang, 1, true); normalizedReminder(r.line) == normalizedReminder(spoken) {
				t.Fatalf("repeated an already spoken line: %q", r.line)
			}
		})
	}
}

func TestSilenceReminderCueSpecifiesOneLineWithoutBusinessActions(t *testing.T) {
	for _, lang := range []string{flow.LangZH, flow.LangEN} {
		var state silenceReminderState
		r := state.next(lang, 1, false)
		cue := silenceReminderCue(lang, r.line)
		if !strings.HasSuffix(cue, provider.SayExactly(r.line, lang)) {
			t.Fatalf("cue does not specify the selected line: %s", cue)
		}
		if strings.Contains(cue, "briefly repeat the current question") ||
			strings.Contains(cue, "请温和地确认对方是否还在线") {
			t.Fatalf("cue still requests the old repeat: %s", cue)
		}
	}
}

func TestSilenceReminderPreservesAuthoredAndDefaultClosingCounts(t *testing.T) {
	for _, limit := range []int{3, 5} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			transition := ""
			if limit == 5 {
				transition = `,"transitions":[{"on":"NO_INPUT","condition":{"op":"GTE","slot":"noInput.count","value":5},"target":"farewell"}]`
			}
			o, session, model, engine, runtime, actions, log := deadAirHarness(t, `{
				"id":"reminder-test","specVersion":"v2","initialNode":"welcome",
				"global":{"persona":"Help.","closingTarget":"farewell"},
				"nodes":{
					"welcome":{"instruction":"Help.","tools":[]`+transition+`},
					"farewell":{"instruction":"End.","announce":"Goodbye.","tools":[],"isTerminal":true}
				}
			}`)
			model.answerLinesWithATurn(session)
			// Caller speech still resets the flow count. It does not reset
			// the call's wording history and cause the same line to replay.
			o.handleDeadAir(session, runtime, actions, false, nil, nil, "", log)
			first := session.silenceReminders.lastLine
			engine.OnCallerSpoke("Two, please.")
			if noInputCount(t, engine) != 0 {
				t.Fatal("caller speech did not reset the existing count")
			}
			for i := 1; i < limit; i++ {
				o.handleDeadAir(session, runtime, actions, false, nil, nil, "", log)
				if noInputCount(t, engine) != i || engine.IsTerminal() || actions.isArmed() {
					t.Fatalf("reminder changed the existing ending at silence %d", i)
				}
				if i == 1 && session.silenceReminders.lastLine == first {
					t.Fatal("a count reset also reset wording history")
				}
			}
			o.handleDeadAir(session, runtime, actions, false, nil, nil, "", log)
			if noInputCount(t, engine) != limit || engine.NodeID() != "farewell" || !actions.isArmed() {
				t.Fatalf("original closing threshold %d was not honored", limit)
			}
			if got := model.recordedUserText(); len(got) != limit {
				t.Fatalf("cues = %d, want %d; the closing must not send a reminder", len(got), limit)
			}
			if got := model.spokenLines(); len(got) != 1 || got[0] != "Goodbye." {
				t.Fatalf("closing lines = %q, want the original closing once", got)
			}
		})
	}
}

func TestSilenceReminderThroughDriveUsesLatestBotWords(t *testing.T) {
	for _, tc := range []struct{ text, scene string }{
		{"Foot massage is available.", "AFTER_ANSWER"},
		{"Would you like to book a foot massage?", "AWAITING_REPLY"},
		{"Is there anything else I can help you with?", "CONTINUE"},
	} {
		t.Run(tc.scene, func(t *testing.T) {
			h := newCueHarness(t, bareCueFlow, flow.LangEN)
			// Both events use the drive queue, so no scheduling assumption
			// is made about when the provider pump publishes a transcript.
			h.session.emit(Event{Type: EventTypeBotSaid, Turn: 1, IsFinal: true, Text: tc.text})
			h.session.emit(Event{Type: EventTypeNoInput})
			texts := h.awaitUserTexts(t, 1)
			if strings.Contains(texts[0], tc.text) || !strings.Contains(texts[0], "Say exactly this") {
				t.Fatalf("the old question was repeated instead of selecting a line: %q", texts[0])
			}
			h.awaitLog(t, "scene="+tc.scene)
			if len(h.model.recordedToolResults()) != 0 || len(h.sw.recorded()) != 0 {
				t.Fatal("a silence reminder performed a business action")
			}
		})
	}
}
