// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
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

func TestFirstEnabledAccountIsStableAndDoesNotAdvanceRealtimeSelection(t *testing.T) {
	_, _, pool := workspaceStore(t)
	st := &Store{Pool: pool, Queries: queries.New(pool)}
	ctx := context.Background()
	for _, in := range []modelconfig.AccountInput{
		{Provider: "qwen", Name: "disabled first", APIKey: "sk-disabled", IsEnabled: false, Priority: -1, Weight: 1, TPMLimit: 100000, SessionLimit: 60},
		{Provider: "qwen", Name: "first enabled", APIKey: "sk-first", IsEnabled: true, Priority: 0, Weight: 1, TPMLimit: 100000, SessionLimit: 60},
		{Provider: "qwen", Name: "second enabled", APIKey: "sk-second", IsEnabled: true, Priority: 1, Weight: 1, TPMLimit: 100000, SessionLimit: 60},
	} {
		if _, err := st.CreateAccount(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	before := st.modelNext
	got, err := st.FirstEnabledAccount(ctx, "QWEN")
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "first enabled" || got.APIKey != "sk-first" {
		t.Fatalf("account = %+v", got)
	}
	if st.modelNext != before || len(st.modelUsage) != 0 || len(st.modelActive) != 0 {
		t.Fatalf("text lookup changed realtime state: next=%d usage=%v active=%v", st.modelNext, st.modelUsage, st.modelActive)
	}
}

func TestAnAccountOverItsTPMLimitIsStillSelected(t *testing.T) {
	id := uuid.Must(uuid.NewV7())
	now := time.Now()
	s := &Store{
		modelAccounts: []modelconfig.Account{{
			ID: id, Provider: "qwen", Name: "over its local TPM", APIKey: "sk-test",
			IsEnabled: true, TPMLimit: 1000, SessionLimit: 60,
		}},
		modelAccountsAt: now,
		modelSettings:   modelconfig.Settings{Strategy: modelconfig.StrategyRoundRobin},
		modelSettingsAt: now,
		modelUsage: map[uuid.UUID]*accountUsage{
			id: {tokens: []usageEvent{{at: now, tokens: 5000}}},
		},
		modelActive: map[uuid.UUID]int{},
	}
	got, err := s.SelectAccount(context.Background())
	if err != nil {
		t.Fatalf("SelectAccount returned %v; an over-TPM account must still reach the provider", err)
	}
	if got.ID != id {
		t.Fatalf("selected account = %s, want %s", got.ID, id)
	}
}

func TestAnAccountOverItsSessionStartLimitIsStillSelected(t *testing.T) {
	id := uuid.Must(uuid.NewV7())
	now := time.Now()
	s := &Store{
		modelAccounts: []modelconfig.Account{{
			ID: id, Provider: "qwen", Name: "over its local sessions", APIKey: "sk-test",
			IsEnabled: true, TPMLimit: 1000, SessionLimit: 1,
		}},
		modelAccountsAt: now,
		modelSettings:   modelconfig.Settings{Strategy: modelconfig.StrategyRoundRobin},
		modelSettingsAt: now,
		modelUsage: map[uuid.UUID]*accountUsage{
			id: {starts: []time.Time{now}},
		},
		modelActive: map[uuid.UUID]int{},
	}
	got, err := s.SelectAccount(context.Background())
	if err != nil {
		t.Fatalf("SelectAccount returned %v; an over-session account must still reach the provider", err)
	}
	if got.ID != id {
		t.Fatalf("selected account = %s, want %s", got.ID, id)
	}
}
