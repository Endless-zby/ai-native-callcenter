// SPDX-License-Identifier: Apache-2.0

package agents

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/events"
)

type automaticLedger struct {
	mu    sync.Mutex
	calls int
	open  func(int) error
}

func (l *automaticLedger) OpenWrapUp(_ context.Context, _, _ uuid.UUID) error {
	l.mu.Lock()
	l.calls++
	n := l.calls
	l.mu.Unlock()
	if l.open != nil {
		return l.open(n)
	}
	return nil
}

func automaticAgent(t *testing.T, ledger WrapUpLedger) (*Service, uuid.UUID) {
	t.Helper()
	st := newFakeStore()
	id := uuid.Must(uuid.NewV7())
	st.profiles[id] = Profile{AgentID: id, CallcenterName: "agent-1001", ExtensionNumber: "1001"}
	svc := NewService(st, &fakeSwitch{up: true}, &fakePublisher{})
	svc.NoteDevice("1001", true, true)
	svc.AttachWrapUps(ledger)
	if _, err := svc.Login(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Ready(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	return svc, id
}

func TestAutomaticWrapUpReturnsToReadyWithoutConfirmationOrDraft(t *testing.T) {
	t.Parallel()
	ledger := &automaticLedger{}
	svc, id := automaticAgent(t, ledger)
	drafts := &recordedDrafts{}
	svc.AttachDrafter(drafts)
	callID := uuid.Must(uuid.NewV7())
	ledger.open = func(_ int) error {
		if p := svc.Presence(id); !p.IsInWrapUp() {
			t.Errorf("record saved outside after-call work: %+v", p)
		}
		return nil
	}
	svc.BeginAfterCallWork(context.Background(), id, callID, uuid.Nil)
	svc.BeginAfterCallWork(context.Background(), id, callID, uuid.Nil)
	if p := svc.Presence(id); p.State != StateReady || p.WrapUpCallID != nil {
		t.Fatalf("not ready after saving: %+v", p)
	}
	if ledger.calls != 1 || len(drafts.all()) != 0 {
		t.Fatalf("records=%d drafts=%v", ledger.calls, drafts.all())
	}
}

func TestAutomaticWrapUpPreservesPresenceDecisions(t *testing.T) {
	t.Parallel()
	for _, when := range []string{"before", "during"} {
		for _, state := range []string{"busy", "signed out", "new call", "phone lost", "new wrap-up"} {
			t.Run(when+" "+state, func(t *testing.T) {
				t.Parallel()
				ledger := &automaticLedger{}
				svc, id := automaticAgent(t, ledger)
				ctx := context.Background()
				nextCall := uuid.Must(uuid.NewV7())
				change := func() {
					switch state {
					case "busy":
						_, _ = svc.NotReady(ctx, id, ReasonLunch)
					case "signed out":
						_, _ = svc.Logout(ctx, id)
					case "new call":
						svc.SetOnCall(ctx, id, true, nextCall)
					case "phone lost":
						svc.ObserveDevice(ctx, "1001", SignalUnregistered)
					case "new wrap-up":
						_, _ = svc.StartWrapUp(ctx, id, nextCall)
					}
				}
				// A wrap-up already present when this call ends belongs to the
				// older call, so only a later wrap-up must be protected.
				if when == "before" && state == "new wrap-up" {
					return
				}
				if when == "before" {
					change()
				} else {
					ledger.open = func(attempt int) error {
						if attempt == 1 {
							change()
						}
						return nil
					}
				}
				svc.BeginAfterCallWork(ctx, id, uuid.Must(uuid.NewV7()), uuid.Nil)
				p := svc.Presence(id)
				switch state {
				case "busy":
					if p.Reason != ReasonLunch {
						t.Fatalf("lost break: %+v", p)
					}
				case "signed out":
					if !p.IsLoggedOut() {
						t.Fatalf("signed in: %+v", p)
					}
				case "new call":
					if !p.IsOnCall || p.CurrentCallID == nil || *p.CurrentCallID != nextCall {
						t.Fatalf("lost next call: %+v", p)
					}
				case "phone lost":
					if p.State != StateNotReady || p.Reason != ReasonDeviceLost {
						t.Fatalf("lost phone made ready: %+v", p)
					}
				case "new wrap-up":
					if p.WrapUpCallID == nil || *p.WrapUpCallID != nextCall {
						t.Fatalf("released next wrap-up: %+v", p)
					}
				}
				if ledger.calls < 1 {
					t.Fatalf("record not saved: %d", ledger.calls)
				}
			})
		}
	}
}

type automaticPublisher struct {
	fakePublisher
	ready chan struct{}
}

func (p *automaticPublisher) Publish(ctx context.Context, event events.Event, scope events.Scope) events.Event {
	p.fakePublisher.Publish(ctx, event, scope)
	if event.Type == events.TypeAgentReady {
		select {
		case p.ready <- struct{}{}:
		default:
		}
	}
	return event
}

func TestAutomaticWrapUpRetriesWithoutTheBrowser(t *testing.T) {
	t.Parallel()
	ledger := &automaticLedger{open: func(attempt int) error {
		if attempt == 1 {
			return errors.New("temporary database outage")
		}
		return nil
	}}
	svc, id := automaticAgent(t, ledger)
	pub := &automaticPublisher{ready: make(chan struct{}, 1)}
	svc.pub = pub
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	svc.BeginAfterCallWork(ctx, id, uuid.Must(uuid.NewV7()), uuid.Nil)
	if p := svc.Presence(id); !p.IsInWrapUp() {
		t.Fatalf("released before record was saved: %+v", p)
	}
	select {
	case <-pub.ready:
		if p := svc.Presence(id); p.State != StateReady {
			t.Fatalf("retry did not release: %+v", p)
		}
	case <-ctx.Done():
		t.Fatal("automatic retry did not finish")
	}
}

func TestAutomaticWrapUpResumesAfterRestart(t *testing.T) {
	t.Parallel()
	ledger := &automaticLedger{}
	svc, id := automaticAgent(t, ledger)
	ctx := context.Background()
	callID := uuid.Must(uuid.NewV7())
	if _, err := svc.StartWrapUp(ctx, id, callID); err != nil {
		t.Fatal(err)
	}
	restored := NewService(svc.store, &fakeSwitch{up: true}, &fakePublisher{})
	restored.NoteDevice("1001", true, true)
	restored.AttachWrapUps(ledger)
	if err := restored.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	restored.ResumeAutomaticWrapUps(ctx)
	if p := restored.Presence(id); p.State != StateReady {
		t.Fatalf("restored work still blocks: %+v", p)
	}
}

func TestAutomaticWrapUpRetryCannotReleaseTheNextCallsWork(t *testing.T) {
	t.Parallel()
	ledger := &automaticLedger{open: func(attempt int) error {
		if attempt == 1 {
			return errors.New("database unavailable")
		}
		return nil
	}}
	svc, id := automaticAgent(t, ledger)
	ctx := context.Background()
	key := automaticWrapUpKey{id, uuid.Must(uuid.NewV7())}
	job := &automaticWrapUpJob{}
	if err := svc.automaticWrapUp(ctx, key, job); err == nil {
		t.Fatal("expected the first save to fail")
	}
	nextCall := uuid.Must(uuid.NewV7())
	if _, err := svc.StartWrapUp(ctx, id, nextCall); err != nil {
		t.Fatal(err)
	}
	if err := svc.automaticWrapUp(ctx, key, job); err != nil {
		t.Fatal(err)
	}
	if p := svc.Presence(id); !p.IsInWrapUp() || p.WrapUpCallID == nil || *p.WrapUpCallID != nextCall {
		t.Fatalf("old retry changed the next call's work: %+v", p)
	}
}
