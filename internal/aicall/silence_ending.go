// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/rasonyang/ai-native-callcenter/internal/flow"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
)

// silenceSpeechWait bounds a detector event whose final transcript never
// arrives. Repeated noise cannot move this deadline out.
const silenceSpeechWait = 8 * time.Second

// A missing speech-stop event is bounded too, without cutting normal sentences.
const silenceSpeechCap = 30 * time.Second

// silenceEnding is shared by the model-event pump and the call driver. Only a
// NO_INPUT move into a terminal phase starts it. Speech pauses that ending
// before an event is queued; words reserve its recovery before their event is
// queued. Playback and cap callbacks must pass the same gate before closing.
// No model tool, transfer or time-limit ending uses this gate.
type silenceEnding struct {
	mu           sync.Mutex
	generation   uint64
	from         string
	isActive     bool
	isRecovering bool
	isLocked     bool
	pauseUntil   time.Time
	speechCapAt  time.Time
}

func (w *silenceEnding) begin(from string) uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.generation++
	w.from, w.isActive, w.isRecovering = from, true, false
	w.isLocked = false
	w.pauseUntil = time.Time{}
	w.speechCapAt = time.Time{}
	return w.generation
}

func (w *silenceEnding) active() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.isActive
}

func (w *silenceEnding) ticket() uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.generation
}

func (w *silenceEnding) onSpeech() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.isActive || w.isLocked {
		return false
	}
	if w.pauseUntil.IsZero() {
		if w.speechCapAt.IsZero() {
			w.speechCapAt = time.Now().Add(silenceSpeechCap)
		}
		w.pauseUntil = w.speechCapAt
	}
	return true
}

func (w *silenceEnding) onStopped() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.isActive && !w.pauseUntil.IsZero() {
		w.pauseUntil = minTime(w.pauseUntil, time.Now().Add(silenceSpeechWait))
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (w *silenceEnding) onWords(language, text string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.isActive && !w.isLocked {
		if silenceNeedsReply(language, text) {
			w.isRecovering = true
		} else {
			w.pauseUntil = time.Time{}
		}
	}
}

// recover takes the reservation made on the event pump. An old closing timer
// keeps its generation and cannot end a later run of silence.
func (w *silenceEnding) recover() (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.isActive || !w.isRecovering || w.isLocked {
		return "", false
	}
	w.isActive = false
	w.generation++
	return w.from, true
}

// lock makes an already-ending call final when its overall time budget ends.
// It also releases a speech reservation which the driver has not consumed yet.
func (w *silenceEnding) lock() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.isActive {
		w.isLocked = true
		w.isRecovering = false
		w.pauseUntil = time.Time{}
	}
}

// finish commits an ending, waits for pending speech, or ignores an obsolete
// callback. The lock orders the commit against speech and final transcripts.
func (w *silenceEnding) finish(ticket uint64) (bool, time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.isActive || w.generation != ticket || w.isRecovering {
		return false, 0
	}
	if delay := time.Until(w.pauseUntil); delay > 0 {
		return false, delay
	}
	w.isActive = false
	return true, 0
}

// Whole-utterance closings and acknowledgements are not new requests. A
// closing followed by any other words is content and resumes the call.
func silenceNeedsReply(language, text string) bool {
	if strings.TrimSpace(text) == "" || classifyBackchannel(language, text) != verdictContent {
		return false
	}
	switch compactAck(text) {
	case "再见", "拜拜", "谢谢", "谢谢再见", "好的再见", "好再见", "没有了", "没事了", "不用了", "不需要了", "就这样", "不用谢谢", "不用了谢谢", "没有了谢谢", "没有了再见",
		"bye", "goodbye", "byebye", "thanks", "thankyou", "nothanks", "nothankyou", "nothingelse", "thatsall", "okaybye", "thankyougoodbye":
		return false
	}
	return true
}

func (a *callActions) finishSilenceEnding(ticket uint64) {
	select {
	case <-a.session.done:
		return
	default:
	}
	isFinished, delay := a.session.silence.finish(ticket)
	if delay > 0 {
		time.AfterFunc(min(delay, 250*time.Millisecond), func() { a.finishSilenceEnding(ticket) })
		return
	}
	if !isFinished {
		return
	}
	if a.recorder != nil {
		a.recorder.markHangup()
	}
	a.log.Info("silence ending committed after checking caller activity")
	a.markFinished("FLOW_END")
	a.session.Close(context.Background())
}

func (o *Orchestrator) recoverSilenceEnding(session *Session, runtime *flow.Runtime,
	actions *callActions, log *slog.Logger) bool {
	if actions.isEndingDecided() {
		return false
	}
	from, ok := session.silence.recover()
	if !ok {
		return false
	}
	actions.disarm()
	// A late transcript can arrive without any speech-start event. Stop the
	// old response even in that case, before updating the model's phase.
	session.stopSilenceReply()
	if !runtime.ReturnTo(from) {
		return false
	}
	if err := session.Reinstruct(runtime.Instructions()); err != nil {
		log.Warn("could not restore instructions after silence", "error", err)
	}
	log.Info("silence ending cancelled by a new caller request", "node", from)
	return true
}

func silenceRecoveryCue(language, callerText string) string {
	if flow.Lang(language) == flow.LangZH {
		return fmt.Sprintf("（刚才因静默准备结束，但来电者已继续说话，本次静默结束已取消。对方最新原话为%q。刚才被打断的回复没有完整播给对方，不能视为已回答。请针对这句原话重新完整答复；尚未说完就让对方继续。不要只问还有什么需要，不再道别，不重复执行已完成的查询或登记。）", callerText)
	}
	return fmt.Sprintf("(The silence ending was cancelled because the caller continued. Their latest words were %q. The interrupted response was not fully heard and does not count as an answer. Answer those words in full, or let them finish. Do not merely ask whether they need anything else. Do not say goodbye or repeat completed lookups or registrations.)", callerText)
}

// stopSilenceReply also fences a goodbye requested but not started yet. Its
// eventual turn is cancelled and ignored; the recovery cue waits behind that
// cancellation through the provider's existing response lifecycle.
func (s *Session) stopSilenceReply() {
	s.mu.Lock()
	if !s.isResponding && time.Now().Before(s.turnOwedUntil) {
		s.isSilenceReplyPending = true
	}
	if s.isResponding {
		s.cancelledSilenceTurn = s.turnSeq
	}
	s.mu.Unlock()
	s.cutIn(provider.InterruptReasonSystem, false)
}

func (s *Session) isCancelledSilenceTurn(turn int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return turn > 0 && turn <= s.cancelledSilenceTurn
}
