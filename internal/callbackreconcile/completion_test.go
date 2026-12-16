// SPDX-License-Identifier: Apache-2.0

package callbackreconcile

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

type completionLedger struct {
	Ledger
	skipErr error
	done    bool
}

func (l *completionLedger) GetCDR(context.Context, uuid.UUID) (store.CDR, error) {
	return store.CDR{}, nil
}

func (l *completionLedger) ListTranscript(context.Context, uuid.UUID) ([]store.TranscriptLine, error) {
	return nil, nil
}

func (l *completionLedger) SkipCallbackReconcile(context.Context, store.CallbackReconcileClaim, string, string) error {
	l.done = l.skipErr == nil
	return l.skipErr
}

func TestNotifyOnlyAfterReconciliationCommitsDone(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"skipped with zero new callbacks", nil},
		{"claim superseded", store.ErrCallbackReconcileClaimLost},
		{"write failed", errors.New("write failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &completionLedger{skipErr: tc.err}
			id := uuid.New()
			notified := 0
			s := &Service{ledger: l, onDone: func(got uuid.UUID) {
				if !l.done || got != id {
					t.Fatalf("notified with call %s, committed = %t", got, l.done)
				}
				notified++
			}}
			err := s.reconcileAndNotify(t.Context(), store.CallbackReconcileClaim{CallID: id})
			if !errors.Is(err, tc.err) {
				t.Fatalf("reconcile = %v, want %v", err, tc.err)
			}
			want := 0
			if tc.err == nil {
				want = 1
			}
			if notified != want {
				t.Fatalf("notified %d times, want %d", notified, want)
			}
		})
	}
}
