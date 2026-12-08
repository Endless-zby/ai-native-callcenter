// SPDX-License-Identifier: Apache-2.0

package store

import (
	"testing"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
)

func TestLeastTPMUsesUtilizationAndTieBreakers(t *testing.T) {
	a := uuid.Must(uuid.NewV7())
	b := uuid.Must(uuid.NewV7())
	c := uuid.Must(uuid.NewV7())
	s := &Store{modelActive: map[uuid.UUID]int{a: 1, b: 0, c: 0}}
	candidates := []modelAccountCandidate{
		{account: modelconfig.Account{ID: a, TPMLimit: 2000, Priority: 0}, tokens: 1000},
		{account: modelconfig.Account{ID: b, TPMLimit: 100000, Priority: 5}, tokens: 20000},
		{account: modelconfig.Account{ID: c, TPMLimit: 100000, Priority: 1}, tokens: 20000},
	}
	if got := s.leastTPMIndex(candidates); got != 2 {
		t.Fatalf("least TPM index = %d, want c (same utilization, fewer active, priority)", got)
	}
}
