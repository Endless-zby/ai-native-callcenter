// SPDX-License-Identifier: Apache-2.0

package aicall

import (
	"github.com/rasonyang/ai-native-callcenter/internal/flow"
	"testing"
	"time"
)

func TestServiceCallerSnapshotExcludesFutureAIAndDeclinedWords(t *testing.T) {
	s := &Session{}
	s.noteCallerFinal("first", "我要洗衣", false)
	s.noteCallerFinal("second", "下午五点", false)
	s.noteCallerFinal("declined", "可以", true)
	s.noteCallerFinal("future", "帮我加急", false)
	answered := s.ct.list[1]
	turns := s.serviceCallerTurns(answered)
	if len(turns) != 2 || turns[0].Text != "我要洗衣" || turns[1].Text != "下午五点" {
		t.Fatalf("wrong evidence snapshot: %#v", turns)
	}
	if got := s.serviceCallerTurns(nil); len(got) != 0 {
		t.Fatalf("a tool with no caller got evidence: %#v", got)
	}
	all := s.serviceCallerTurns(s.ct.list[3])
	if len(all) != 3 {
		t.Fatalf("declined words became consent evidence: %#v", all)
	}
}

func TestServiceCallerSnapshotWaitsForTheFinalTranscript(t *testing.T) {
	s := &Session{done: make(chan struct{})}
	answered := &callerTurn{seq: 1, itemID: "pickup", isStopped: true, done: make(chan struct{})}
	s.ct.seq = 1
	s.ct.list = []*callerTurn{answered}
	waiting := make(chan struct{})
	s.finalWait = func(time.Duration) <-chan time.Time {
		close(waiting)
		return make(chan time.Time)
	}
	result := make(chan []flow.ServiceCallerTurn, 1)
	go func() {
		s.awaitCallerFinal(answered)
		result <- s.serviceCallerTurns(answered)
	}()
	t.Cleanup(func() { close(s.done) })
	select {
	case <-waiting:
	case <-time.After(3 * time.Second):
		t.Fatal("did not wait for ASR final")
	}
	s.noteCallerFinal("pickup", "下午五点", false)
	select {
	case turns := <-result:
		if len(turns) != 1 || turns[0].Text != "下午五点" {
			t.Fatalf("missing final evidence: %#v", turns)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("final transcript did not release service intake")
	}
}
