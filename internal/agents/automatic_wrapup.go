// SPDX-License-Identifier: Apache-2.0

package agents

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/rasonyang/ai-native-callcenter/internal/events"
)

type automaticWrapUpKey struct{ agentID, callID uuid.UUID }

type automaticWrapUpJob struct {
	hasStarted bool
}

// A skipped transition must not persist, mirror or announce a state change.
var errAutomaticWrapUpUnchanged = errors.New("automatic wrap-up leaves presence unchanged")

func (s *Service) beginAutomaticWrapUp(ctx context.Context, agentID, callID uuid.UUID) {
	if callID == uuid.Nil || s.wrapUps == nil || ctx.Err() != nil {
		return
	}
	key := automaticWrapUpKey{agentID, callID}
	s.mu.Lock()
	if _, pending := s.automaticWrapUps[key]; pending || s.lastWrapUpCall[agentID] == callID {
		s.mu.Unlock()
		return
	}
	job := &automaticWrapUpJob{}
	s.automaticWrapUps[key] = job
	if p := s.presenceLocked(agentID); !p.IsLoggedOut() {
		s.lastWrapUpCall[agentID] = callID
	}
	s.mu.Unlock()

	// The common case finishes inline. Only a failure needs a retry worker;
	// retries retain the call ID rather than consulting the agent's next call.
	if err := s.automaticWrapUp(ctx, key, job); err == nil {
		s.finishAutomaticWrapUp(key)
		return
	} else {
		slog.WarnContext(ctx, "automatic after-call work will retry", "agentId", agentID, "callId", callID, "error", err)
	}
	go func() {
		defer s.finishAutomaticWrapUp(key)
		for delay := time.Second; ; delay = min(delay*2, 30*time.Second) {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if err := s.automaticWrapUp(ctx, key, job); err == nil {
				return
			} else {
				slog.WarnContext(ctx, "automatic after-call work will retry", "agentId", agentID, "callId", callID, "error", err)
			}
		}
	}()
}

func (s *Service) finishAutomaticWrapUp(key automaticWrapUpKey) {
	s.mu.Lock()
	delete(s.automaticWrapUps, key)
	s.mu.Unlock()
}

func (s *Service) automaticWrapUp(ctx context.Context, key automaticWrapUpKey, job *automaticWrapUpJob) error {
	if !job.hasStarted {
		job.hasStarted = true
		_, err := s.change(ctx, key.agentID, events.TypeAgentNotReady, func(p *Presence) error {
			if p.IsOnCall || (p.CurrentState() != StateReady && !p.IsInWrapUp()) ||
				(p.IsInWrapUp() && p.WrapUpCallID != nil && *p.WrapUpCallID == key.callID) {
				return errAutomaticWrapUpUnchanged
			}
			return p.StartWrapUp(key.callID, s.now())
		})
		if err != nil && !errors.Is(err, errAutomaticWrapUpUnchanged) {
			return err
		}
	}

	// OpenWrapUp is an idempotent insert: an empty note, the default outcome
	// and isConfirmed=false. Automation must never count as human confirmation
	// or overwrite an existing note. No AI draft is requested on this path.
	if err := s.wrapUps.OpenWrapUp(ctx, key.callID, key.agentID); err != nil {
		return err
	}
	// Judge the call and the state together under the transition lock. A late
	// save cannot release a newer wrap-up, a new call, a break or a sign-out.
	_, err := s.change(ctx, key.agentID, events.TypeAgentReady, func(p *Presence) error {
		if !p.IsInWrapUp() || p.WrapUpCallID == nil || *p.WrapUpCallID != key.callID || p.IsOnCall {
			return errAutomaticWrapUpUnchanged
		}
		if !p.IsRegistered {
			return errAutomaticWrapUpUnchanged
		}
		return p.Ready(s.now())
	})
	if errors.Is(err, errAutomaticWrapUpUnchanged) {
		_, err = s.change(ctx, key.agentID, events.TypeAgentNotReady, func(p *Presence) error {
			if !p.IsInWrapUp() || p.WrapUpCallID == nil || *p.WrapUpCallID != key.callID || p.IsOnCall || p.IsRegistered {
				return errAutomaticWrapUpUnchanged
			}
			return p.NotReady(ReasonDeviceLost, s.now())
		})
	}
	if errors.Is(err, errAutomaticWrapUpUnchanged) {
		return nil
	}
	return err
}

// ResumeAutomaticWrapUps finishes durable after-call work left by a restart,
// including records opened before automatic completion was introduced. Call
// this after Restore and AttachWrapUps, with the application's lifetime context.
func (s *Service) ResumeAutomaticWrapUps(ctx context.Context) {
	s.mu.Lock()
	var pending []automaticWrapUpKey
	for id, p := range s.live {
		if p.IsInWrapUp() && p.WrapUpCallID != nil {
			pending = append(pending, automaticWrapUpKey{id, *p.WrapUpCallID})
		}
	}
	s.mu.Unlock()
	for _, key := range pending {
		s.beginAutomaticWrapUp(ctx, key.agentID, key.callID)
	}
}
