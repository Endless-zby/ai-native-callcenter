// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/media"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

const silenceRecoveryFlow = `{
	"id":"silence-recovery", "specVersion":"v2", "initialNode":"talk",
	"global":{"persona":"Help the caller.","closingTarget":"bye","alwaysAllowedTools":["hangup","transfer_to_agent"]},
	"nodes":{
		"talk":{"instruction":"Answer hotel questions.","tools":[]},
		"bye":{"instruction":"Say goodbye.","tools":[],"isTerminal":true}
	}
}`

func silenceHarness(t *testing.T, profile provider.Profile) *claimsHarness {
	t.Helper()
	h := newClaimsHarnessSetup(t, profile, silenceRecoveryFlow, "zh", "", Config{BargeGuard: -1, NoInput: -1}, func(h *claimsHarness) { h.runtime.Engine().RecordSlot("roomNumber", "9898") })
	for i := 1; i <= 3; i++ {
		h.session.emit(Event{Type: EventTypeNoInput})
		h.awaitUserTexts(t, i)
	}
	return h
}

func assertSilenceRecovered(t *testing.T, h *claimsHarness) {
	t.Helper()
	texts := h.awaitUserTexts(t, 4)
	if !strings.Contains(texts[3], "静默结束已取消") {
		t.Fatalf("recovery cue = %q", texts[3])
	}
	if h.actions.isArmed() || h.runtime.Engine().IsTerminal() {
		t.Fatal("call is still ending")
	}
	if h.runtime.Engine().NodeID() != "talk" || noInputCount(t, h.runtime.Engine()) != 0 {
		t.Fatal("original phase and silence count were not restored")
	}
	if room, _ := h.runtime.Engine().Slot("roomNumber"); room != "9898" {
		t.Fatal("recovery lost the collected room number")
	}
	if visits, _ := h.runtime.Engine().Slot("talk.visits"); visits != 1 {
		t.Fatalf("recovery re-entered the business phase: visits=%v", visits)
	}
	select {
	case <-h.done:
		t.Fatal("call ended after the new request")
	default:
	}
}

func TestSilenceEndingRecoversFromLateWordsBeforeAnyGoodbyeAudio(t *testing.T) {
	eachProfile(t, func(t *testing.T, profile provider.Profile) {
		h := silenceHarness(t, profile)
		request := "还有个同学明天要来，他才十七。"
		h.callerSays(request)
		assertSilenceRecovered(t, h)
		if cue := h.awaitUserTexts(t, 4)[3]; !strings.Contains(cue, request) {
			t.Fatalf("the recovery lost the caller's unanswered request: %q", cue)
		}
		// Old cap/playback callbacks cannot close the restored call.
		h.actions.finishSilenceEnding(1)
		h.session.emit(Event{Type: EventTypeNoInput})
		h.awaitUserTexts(t, 5)
		if noInputCount(t, h.runtime.Engine()) != 1 {
			t.Fatal("new silence did not start at one")
		}
	})
}

func TestSilenceEndingPausesAtTheGoodbyeTailBeforeTheWordsArrive(t *testing.T) {
	eachProfile(t, func(t *testing.T, profile provider.Profile) {
		h := silenceHarness(t, profile)
		h.leg.holdFrames(60)
		h.model.events <- provider.Event{Type: provider.EventTypeResponseStarted}
		h.model.events <- provider.Event{Type: provider.EventTypeOutputTranscript, Text: "好的，那不打扰您了，再见。", IsFinal: true}
		h.model.events <- provider.Event{Type: provider.EventTypeAudioDelta, Audio: make([]byte, media.FrameSamples*2)}
		h.model.events <- provider.Event{Type: provider.EventTypeResponseDone}
		waitFor(t, "the goodbye was generated", func() bool { n, _ := h.session.audioProgress(); return n > 0 })
		h.model.events <- provider.Event{Type: provider.EventTypeSpeechStarted}
		waitFor(t, "speech paused the ending", func() bool {
			h.session.silence.mu.Lock()
			defer h.session.silence.mu.Unlock()
			return !h.session.silence.pauseUntil.IsZero()
		})
		// This is the tail-ack path which ordinarily hangs up immediately.
		h.actions.onPlaybackDone(h.session.currentTurn(), true)
		select {
		case <-h.done:
			t.Fatal("playback hung up during pending speech")
		default:
		}
		h.callerSays("等等，早餐在哪里吃？")
		assertSilenceRecovered(t, h)
	})
}

func TestSilenceEndingStillClosesWhenTheCallerRemainsSilent(t *testing.T) {
	eachProfile(t, func(t *testing.T, profile provider.Profile) {
		h := silenceHarness(t, profile)
		h.turn("好的，再见。", "", "")
		h.awaitEnd(t)
	})
}

func TestSilenceEndingCancelsAGoodbyeWhichStartsAfterRecovery(t *testing.T) {
	eachProfile(t, func(t *testing.T, profile provider.Profile) {
		h := silenceHarness(t, profile)
		h.callerSays("等等，早餐在哪里吃？")
		assertSilenceRecovered(t, h)
		before := len(h.leg.sentFrames())
		// The response to the already-sent closing cue reaches us late.
		h.turn("好的，那不打扰您了，再见。", "", "")
		waitFor(t, "the obsolete response was cancelled", func() bool {
			return len(h.model.recordedInterrupts()) > 0
		})
		if got := len(h.leg.sentFrames()); got != before {
			t.Fatalf("late goodbye reached the caller: frames %d -> %d", before, got)
		}
		// The response to the recovery cue is audible and cannot inherit the ending.
		h.turn("早餐在二楼餐厅。", "", "")
		waitFor(t, "the new answer was played", func() bool { return len(h.leg.sentFrames()) > before })
		h.session.emit(Event{Type: EventTypeNoInput})
		h.awaitUserTexts(t, 5)
		if h.runtime.Engine().IsTerminal() || h.actions.isArmed() {
			t.Fatal("the restored answer inherited an old ending")
		}
	})
}

func TestSilenceEndingDoesNotChangeAnExplicitHangup(t *testing.T) {
	h := newClaimsHarnessOn(t, provider.QwenProfile(), silenceRecoveryFlow, "zh", "", Config{BargeGuard: -1, NoInput: -1})
	h.actions.arm(context.Background(), func() { h.session.Close(context.Background()) })
	h.callerSays("等等，我还有个问题。")
	// A following cue is a driver barrier, not another ending.
	h.session.emit(Event{Type: EventTypeNoInput})
	h.awaitUserTexts(t, 1)
	if !h.actions.isArmed() {
		t.Fatal("an explicit ending was withdrawn")
	}
}

func TestSilenceEndingGateOrdersSpeechFinalsAndOldCallbacks(t *testing.T) {
	var w silenceEnding
	ticket := w.begin("talk")
	if !w.onSpeech() {
		t.Fatal("speech did not pause the silence ending")
	}
	if done, delay := w.finish(ticket); done || delay <= 0 {
		t.Fatal("ended before the transcript")
	}
	w.onWords("zh", "等等，我还要两瓶水。")
	if done, delay := w.finish(ticket); done || delay != 0 {
		t.Fatal("ended after new words reserved recovery")
	}
	if from, ok := w.recover(); !ok || from != "talk" {
		t.Fatal("recovery was lost")
	}
	w.begin("another")
	if done, _ := w.finish(ticket); done {
		t.Fatal("an obsolete callback ended a new silence")
	}
}

func TestSilenceEndingNoiseIsBoundedAndDoesNotRecover(t *testing.T) {
	for _, text := range []string{"", "嗯。", "好的，再见。", "不用了，谢谢。"} {
		t.Run(text, func(t *testing.T) {
			var w silenceEnding
			ticket := w.begin("talk")
			w.onSpeech()
			w.mu.Lock()
			first := w.pauseUntil
			w.mu.Unlock()
			w.onSpeech()
			w.mu.Lock()
			same := w.pauseUntil.Equal(first)
			w.mu.Unlock()
			if !same {
				t.Fatal("repeated noise extended the speech deadline")
			}
			w.onWords("zh", text)
			w.onSpeech()
			w.mu.Lock()
			same = w.pauseUntil.Equal(first)
			w.mu.Unlock()
			if !same {
				t.Fatal("a noise transcript reset the speech cap")
			}
			if _, ok := w.recover(); ok {
				t.Fatal("noise or a closing reopened the call")
			}
			w.mu.Lock()
			w.pauseUntil = time.Now().Add(-time.Second)
			w.mu.Unlock()
			if done, _ := w.finish(ticket); !done {
				t.Fatal("noise kept the call open forever")
			}
		})
	}
}

func TestSilenceEndingNewRequestMayContainClosingWords(t *testing.T) {
	for _, text := range []string{"好的，再见之前再问一下早餐。", "谢谢，我还需要一瓶水。", "No thanks, but where is breakfast?", "等等"} {
		if !silenceNeedsReply("zh", text) {
			t.Fatalf("lost new request %q", text)
		}
	}
}

func TestSilenceEndingIgnoresAQueuedTimeoutAfterCallerWords(t *testing.T) {
	h := newClaimsHarnessOn(t, provider.QwenProfile(), silenceRecoveryFlow, "zh", "", Config{BargeGuard: -1, NoInput: -1})
	h.session.mu.Lock()
	generation := h.session.idleGeneration
	h.session.mu.Unlock()
	h.session.cancelDeadAirWatch()
	h.session.emit(Event{Type: EventTypeNoInput, isSilenceWatch: true, idleGeneration: generation})
	h.session.emit(Event{Type: EventTypeNoInput})
	h.awaitUserTexts(t, 1)
	if noInputCount(t, h.runtime.Engine()) != 1 {
		t.Fatal("a stale timeout was counted")
	}
}

func TestSilenceEndingRecoveryCannotOverrideTheTimeLimit(t *testing.T) {
	var w silenceEnding
	ticket := w.begin("talk")
	w.onSpeech()
	w.onWords("zh", "等等，早餐在哪？")
	w.lock()
	w.onSpeech()
	w.onWords("zh", "还有一个问题。")
	if _, ok := w.recover(); ok {
		t.Fatal("new words withdrew a time-limited ending")
	}
	if done, _ := w.finish(ticket); !done {
		t.Fatal("speech held the ending past the time limit")
	}
}
