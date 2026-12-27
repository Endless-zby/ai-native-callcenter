// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"slices"
	"strings"
	"testing"

	"github.com/rasonyang/ai-native-callcenter/internal/media"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

const blockedReplyFlow = `{
	"id":"blocked-reply","specVersion":"v2","initialNode":"welcome",
	"global":{"persona":"Help callers.","blockedHandling":{
		"target":"support_fallback","subjectSlot":"subject",
		"frustrationMarkers":["烦死了"],"announce":"需要我帮您转人工吗？"
	}},
	"nodes":{
		"welcome":{"instruction":"Help with requests."},
		"support_fallback":{"instruction":"Offer a transfer."},
		"farewell":{"instruction":"Goodbye.","isTerminal":true}
	}
}`

// When the transcript wins the race, the first response can be either the
// offer itself or the model's own answer crossing the request for the offer.
func TestBlockedHandlingBeforeTheReplyStarts(t *testing.T) {
	for _, tc := range []struct {
		name       string
		autoAnswer bool
	}{
		{"offer arrives first", false},
		{"automatic answer crosses the offer", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := startMutedPath(t, provider.QwenProfile(), "zh", blockedReplyFlow)
			events := h.model.events
			events <- provider.Event{Type: provider.EventTypeSpeechStarted, ItemID: "a"}
			events <- provider.Event{Type: provider.EventTypeSpeechStopped, ItemID: "a"}
			events <- provider.Event{Type: provider.EventTypeInputTranscript, ItemID: "a", Text: "烦死了", IsFinal: true}
			offer := h.awaitLinesSpoken(t, 1)[0]
			say := func(line string, isSpokenLine bool) {
				events <- provider.Event{Type: provider.EventTypeResponseStarted, IsSpokenLine: isSpokenLine}
				events <- provider.Event{Type: provider.EventTypeAudioDelta, Audio: make([]byte, 2*media.RateProviderOut/50)}
				events <- provider.Event{Type: provider.EventTypeOutputTranscript, Text: line, IsFinal: true}
				events <- provider.Event{Type: provider.EventTypeResponseDone}
			}
			turns := 2
			if tc.autoAnswer {
				say("旧回复", false)
				turns++
			}
			say(offer, true)
			events <- provider.Event{Type: provider.EventTypeSpeechStarted, ItemID: "b"}
			events <- provider.Event{Type: provider.EventTypeSpeechStopped, ItemID: "b"}
			say("下一轮回复", false)
			waitFor(t, "the next reply", func() bool {
				return h.session.currentTurn() == turns && !h.session.isTurnGenerating()
			})
			lines := h.botLines()
			if len(h.leg.sentFrames()) != 2 || strings.Contains(lines, "旧回复") ||
				strings.Count(lines, offer) != 1 || !strings.Contains(lines, "下一轮回复") {
				t.Fatalf("sent %d frames; transcript: %s", len(h.leg.sentFrames()), lines)
			}
		})
	}
}

// Qwen can start answering before the caller's final transcript arrives and
// complete that response normally even after the application asks for a line.
func TestBlockedHandlingReplacesOnlyTheReplyToThatUtterance(t *testing.T) {
	const (
		offer      = "需要我帮您转人工吗？"
		reply      = "抱歉，我没听清。"
		angry      = "烦死了，你这都不知道。"
		frameBytes = 2 * media.RateProviderOut / 50 // Qwen PCM16, 20 ms
	)
	for _, tc := range []struct {
		name, caller            string
		otherUtterance, noOffer bool
		wantLines               []string
		wantMute                bool
	}{
		{name: "fallback replaces the answer", caller: angry, wantLines: []string{offer}, wantMute: true},
		{name: "ordinary reply", caller: "请问早餐几点开始？"},
		{name: "fallback without a line", caller: angry, noOffer: true},
		{name: "late final for an earlier utterance", caller: angry, otherUtterance: true, wantLines: []string{offer}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := blockedReplyFlow
			if tc.noOffer {
				spec = strings.Replace(spec, offer, "", 1)
			}
			h := startMutedPath(t, provider.QwenProfile(), "zh", spec)
			events := h.model.events
			utterance := func(id string) {
				events <- provider.Event{Type: provider.EventTypeSpeechStarted, ItemID: id}
				events <- provider.Event{Type: provider.EventTypeSpeechStopped, ItemID: id}
			}
			utterance("first")
			if tc.otherUtterance {
				utterance("second")
			}
			events <- provider.Event{Type: provider.EventTypeResponseStarted}
			events <- provider.Event{Type: provider.EventTypeAudioDelta, Audio: make([]byte, 5*frameBytes)}
			h.awaitFrames(t, 5)
			h.leg.holdFrames(4)
			before := h.leg.clears()
			events <- provider.Event{Type: provider.EventTypeInputTranscript, ItemID: "first", Text: tc.caller, IsFinal: true}
			if len(tc.wantLines) != 0 {
				h.awaitLinesSpoken(t, 1)
			}

			// No INTERRUPTED event: the provider still sends the old words and
			// audio, followed by a successful completion.
			events <- provider.Event{Type: provider.EventTypeAudioDelta, Audio: make([]byte, 7*frameBytes)}
			events <- provider.Event{Type: provider.EventTypeOutputTranscript, Text: reply, IsFinal: true}
			events <- provider.Event{Type: provider.EventTypeResponseDone}
			waitFor(t, "the original reply to end", func() bool { return !h.session.isTurnGenerating() })
			h.leg.holdFrames(0)
			wantFrames, wantClears, wantReplies := 12, 0, 1
			if tc.wantMute {
				wantFrames, wantClears, wantReplies = 5, 1, 0
			}
			if len(tc.wantLines) != 0 {
				if got := len(h.leg.sentFrames()); got != wantFrames {
					t.Errorf("sent %d frames before the line, want %d", got, wantFrames)
				}
				events <- provider.Event{Type: provider.EventTypeResponseStarted, IsSpokenLine: true}
				events <- provider.Event{Type: provider.EventTypeAudioDelta, Audio: make([]byte, 3*frameBytes)}
				events <- provider.Event{Type: provider.EventTypeOutputTranscript, Text: offer, IsFinal: true}
				events <- provider.Event{Type: provider.EventTypeResponseDone}
				waitFor(t, "the line to end", func() bool {
					return h.session.currentTurn() == 2 && !h.session.isTurnGenerating()
				})
				wantFrames += 3
			}
			lines := h.botLines()
			if got := h.leg.clears() - before; got != wantClears {
				t.Errorf("queue cleared %d times, want %d", got, wantClears)
			}
			if got := len(h.leg.sentFrames()); got != wantFrames {
				t.Errorf("sent %d frames in all, want %d", got, wantFrames)
			}
			if got := h.model.spokenLines(); !slices.Equal(got, tc.wantLines) {
				t.Errorf("requested lines = %v, want %v", got, tc.wantLines)
			}
			if strings.Count(lines, reply) != wantReplies || strings.Count(lines, offer) != len(tc.wantLines) {
				t.Errorf("unexpected bot transcript: %s", lines)
			}
		})
	}
}
