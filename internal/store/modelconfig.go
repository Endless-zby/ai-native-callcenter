// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
)

const modelConfigCacheTTL = 5 * time.Second

// EnsureModelConfig seeds the single defaults row and imports the provider key
// an existing deployment already runs with. It is idempotent: once a row or an
// account exists, nothing is overwritten.
func (s *Store) EnsureModelConfig(ctx context.Context, defaults modelconfig.Settings, importKey, endpoint string, tpmLimit, sessionLimit int) error {
	if strings.TrimSpace(defaults.Provider) == "" {
		defaults.Provider = "qwen"
	}
	if strings.TrimSpace(defaults.TurnType) == "" {
		defaults.TurnType = "server_vad"
	}
	if defaults.SilenceMs == 0 {
		defaults.SilenceMs = 500
	}
	if defaults.Strategy == "" {
		defaults.Strategy = modelconfig.StrategyRoundRobin
	}
	if defaults.Model == "" {
		defaults.Model = "qwen-audio-3.1-realtime-flash"
	}
	if defaults.Voice == "" {
		defaults.Voice = "longanqian_v3.1"
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO model_settings (singleton, provider, model, voice, turn_mode, turn_threshold, turn_silence_ms, enable_search, temperature, strategy)
		VALUES (true, $1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT (singleton) DO NOTHING`,
		defaults.Provider, defaults.Model, defaults.Voice, defaults.TurnType, defaults.Threshold,
		defaults.SilenceMs, defaults.EnableSearch, defaults.Temperature, defaults.Strategy)
	if err != nil {
		return fmt.Errorf("seed model settings: %w", err)
	}
	if strings.TrimSpace(importKey) == "" {
		return nil
	}
	var count int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM model_accounts`).Scan(&count); err != nil {
		return fmt.Errorf("count model accounts: %w", err)
	}
	if count > 0 {
		return nil
	}
	if tpmLimit <= 0 {
		tpmLimit = 100000
	}
	if sessionLimit <= 0 {
		sessionLimit = 60
	}
	_, err = s.CreateAccount(ctx, modelconfig.AccountInput{
		Provider:     defaults.Provider,
		Name:         "默认账户（环境导入）",
		APIKey:       importKey,
		Endpoint:     endpoint,
		IsEnabled:    true,
		Weight:       1,
		TPMLimit:     tpmLimit,
		SessionLimit: sessionLimit,
	})
	return err
}

// accountUsage is the in-memory rolling minute used by the account selector.
// It is deliberately not persisted: a restart undercounts for at most one
// window, and the next calls are admitted normally.
type accountUsage struct {
	tokens []usageEvent
	starts []time.Time
}

type usageEvent struct {
	at     time.Time
	tokens int64
}

func pruneUsage(u *accountUsage, now time.Time) {
	cutoff := now.Add(-time.Minute)
	tokens := u.tokens[:0]
	for _, event := range u.tokens {
		if event.at.After(cutoff) {
			tokens = append(tokens, event)
		}
	}
	u.tokens = tokens
	starts := u.starts[:0]
	for _, at := range u.starts {
		if at.After(cutoff) {
			starts = append(starts, at)
		}
	}
	u.starts = starts
}

func (s *Store) usageLocked(id uuid.UUID, now time.Time) accountUsage {
	if s.modelUsage == nil {
		s.modelUsage = map[uuid.UUID]*accountUsage{}
	}
	usage := s.modelUsage[id]
	if usage == nil {
		usage = &accountUsage{}
		s.modelUsage[id] = usage
	}
	pruneUsage(usage, now)
	return *usage
}

func usageTotals(usage accountUsage) (int64, int) {
	var tokens int64
	for _, event := range usage.tokens {
		tokens += event.tokens
	}
	return tokens, len(usage.starts)
}

// RecordUsage attributes tokens from one response to an account. It is called
// from the provider response path; the normal path is memory-only. The one
// database write is the rare crossing of the account's TPM limit.
func (s *Store) RecordUsage(accountID, callID string, tokens int) {
	if accountID == "" || tokens <= 0 {
		return
	}
	id, err := uuid.Parse(accountID)
	if err != nil {
		return
	}
	accounts, _ := s.cachedAccounts(context.Background())
	var account *modelconfig.Account
	for i := range accounts {
		if accounts[i].ID == id {
			account = &accounts[i]
			break
		}
	}
	limit := 0
	name, hint := "", ""
	if account != nil {
		limit, name, hint = account.TPMLimit, account.Name, account.KeyHint
	}
	now := time.Now()
	s.modelMu.Lock()
	usage := s.usageLocked(id, now)
	before, _ := usageTotals(usage)
	usage.tokens = append(usage.tokens, usageEvent{at: now, tokens: int64(tokens)})
	after, _ := usageTotals(usage)
	s.modelUsage[id] = &usage
	s.modelMu.Unlock()
	if limit > 0 && before < int64(limit) && after >= int64(limit) {
		event := modelconfig.TpmEvent{
			OccurredAt: now, AccountID: &id, AccountName: name, KeyHint: hint,
			Reason: modelconfig.TpmReasonAccountLimit, TPMUsed: after, TPMLimit: limit, Tokens: tokens,
		}
		if parsed, err := uuid.Parse(callID); err == nil {
			event.CallID = &parsed
		}
		_ = s.RecordTpmEvent(context.Background(), event)
	}
}

// RecordTpmEvent inserts one trace row.
func (s *Store) RecordTpmEvent(ctx context.Context, event modelconfig.TpmEvent) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO model_tpm_events (id, occurred_at, account_id, account_name, key_hint, call_id, flow_slug, did, reason, tpm_used, tpm_limit, tokens)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		id, event.OccurredAt, event.AccountID, event.AccountName, event.KeyHint, event.CallID,
		event.FlowSlug, event.DID, event.Reason, event.TPMUsed, event.TPMLimit, event.Tokens)
	if err != nil {
		return fmt.Errorf("record model TPM event: %w", err)
	}
	return nil
}

// ListTpmEvents returns one ten-row page, newest first.
func (s *Store) ListTpmEvents(ctx context.Context, page, pageSize int) ([]modelconfig.TpmEvent, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 10
	}
	var total int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM model_tpm_events`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count model TPM events: %w", err)
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT id, occurred_at, account_id, account_name, key_hint, call_id, flow_slug, did, reason, tpm_used, tpm_limit, tokens
		FROM model_tpm_events ORDER BY occurred_at DESC, id DESC LIMIT $1 OFFSET $2`,
		pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, fmt.Errorf("list model TPM events: %w", err)
	}
	defer rows.Close()
	events := make([]modelconfig.TpmEvent, 0, pageSize)
	for rows.Next() {
		var event modelconfig.TpmEvent
		if err := rows.Scan(&event.ID, &event.OccurredAt, &event.AccountID, &event.AccountName,
			&event.KeyHint, &event.CallID, &event.FlowSlug, &event.DID, &event.Reason,
			&event.TPMUsed, &event.TPMLimit, &event.Tokens); err != nil {
			return nil, 0, fmt.Errorf("scan model TPM event: %w", err)
		}
		events = append(events, event)
	}
	return events, total, rows.Err()
}

func (s *Store) invalidateModelAccounts() {
	s.modelMu.Lock()
	s.modelAccounts = nil
	s.modelAccountsAt = time.Time{}
	s.modelMu.Unlock()
}

func (s *Store) invalidateModelSettings() {
	s.modelMu.Lock()
	s.modelSettingsAt = time.Time{}
	s.modelMu.Unlock()
}

func modelKeyHint(key string) string {
	key = strings.TrimSpace(key)
	if len(key) <= 4 {
		return "****"
	}
	return "****" + key[len(key)-4:]
}

func (s *Store) ListAccounts(ctx context.Context) ([]modelconfig.Account, error) {
	accounts, err := s.loadAccounts(ctx)
	if err != nil {
		return nil, err
	}
	s.fillUsage(accounts, time.Now())
	return accounts, nil
}

// FirstEnabledAccount returns the first enabled account for provider in the
// stable administration-page order. It deliberately does not use
// SelectAccount: text-only background work must not advance realtime
// round-robin state, reserve session quota or change active-session charts.
func (s *Store) FirstEnabledAccount(ctx context.Context, providerName string) (modelconfig.Account, error) {
	accounts, err := s.loadAccounts(ctx)
	if err != nil {
		return modelconfig.Account{}, err
	}
	for _, account := range accounts {
		if account.IsEnabled && strings.EqualFold(account.Provider, providerName) {
			return account, nil
		}
	}
	return modelconfig.Account{}, ErrNoEnabledAccount
}

func (s *Store) loadAccounts(ctx context.Context) ([]modelconfig.Account, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, provider, name, api_key, key_hint, endpoint, is_enabled, weight, priority,
		       tpm_limit, session_limit, detected_tpm_limit, detected_session_limit,
		       last_test_at, last_test_ok, last_test_latency_ms, last_test_error, created_at, updated_at
		FROM model_accounts ORDER BY priority, created_at, id`)
	if err != nil {
		return nil, fmt.Errorf("list model accounts: %w", err)
	}
	defer rows.Close()
	accounts := make([]modelconfig.Account, 0)
	for rows.Next() {
		account, err := scanModelAccount(rows)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, account)
	}
	return accounts, rows.Err()
}

func (s *Store) fillUsage(accounts []modelconfig.Account, now time.Time) {
	s.modelMu.Lock()
	defer s.modelMu.Unlock()
	for i := range accounts {
		usage := s.usageLocked(accounts[i].ID, now)
		tokens, starts := usageTotals(usage)
		accounts[i].TPMUsed = tokens
		accounts[i].SessionStarts = starts
		accounts[i].ActiveSessions = s.modelActive[accounts[i].ID]
	}
}

// UsageSnapshot is the sampler's read: accounts from the short-lived account
// cache, with the in-memory rolling usage attached. It does not query the
// database while the cache is warm.
func (s *Store) UsageSnapshot(ctx context.Context) ([]modelconfig.Account, error) {
	accounts, err := s.cachedAccounts(ctx)
	if err != nil {
		return nil, err
	}
	s.fillUsage(accounts, time.Now())
	return accounts, nil
}

// ReleaseAccount drops one live connection from the account's RPM count. It
// is called once when the call ends, never per turn.
func (s *Store) ReleaseAccount(accountID string) {
	id, err := uuid.Parse(accountID)
	if err != nil {
		return
	}
	s.modelMu.Lock()
	if s.modelActive != nil && s.modelActive[id] > 0 {
		s.modelActive[id]--
		if s.modelActive[id] == 0 {
			delete(s.modelActive, id)
		}
	}
	s.modelMu.Unlock()
}

func (s *Store) Account(ctx context.Context, id uuid.UUID) (modelconfig.Account, error) {
	row := s.Pool.QueryRow(ctx, `
		SELECT id, provider, name, api_key, key_hint, endpoint, is_enabled, weight, priority,
		       tpm_limit, session_limit, detected_tpm_limit, detected_session_limit,
		       last_test_at, last_test_ok, last_test_latency_ms, last_test_error, created_at, updated_at
		FROM model_accounts WHERE id = $1`, id)
	return scanModelAccount(row)
}

func scanModelAccount(row pgx.Row) (modelconfig.Account, error) {
	var account modelconfig.Account
	err := row.Scan(&account.ID, &account.Provider, &account.Name, &account.APIKey, &account.KeyHint,
		&account.Endpoint, &account.IsEnabled, &account.Weight, &account.Priority,
		&account.TPMLimit, &account.SessionLimit, &account.DetectedTPMLimit, &account.DetectedSessionLimit,
		&account.LastTestAt, &account.LastTestOK, &account.LastTestLatencyMs, &account.LastTestError,
		&account.CreatedAt, &account.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return modelconfig.Account{}, errModelAccountNotFound
		}
		return modelconfig.Account{}, fmt.Errorf("read model account: %w", err)
	}
	return account, nil
}

var errModelAccountNotFound = errors.New("model account not found")

// ErrNoEnabledAccount and ErrNoAccountQuota distinguish "nothing is configured"
// from "every account is at its rolling-minute limit" for the orchestrator's
// tracing.
var (
	ErrNoEnabledAccount = errors.New("model account: no enabled account")
	// ErrNoAccountQuota means no account has room in its session-start
	// window. TPM never produces this error: it is reported, not enforced.
	ErrNoAccountQuota = errors.New("model account: no enabled account with quota")
)

// IsModelAccountNotFound reports whether err is the store's missing-account
// sentinel, letting the HTTP layer answer 404 without guessing from a string.
func IsModelAccountNotFound(err error) bool { return errors.Is(err, errModelAccountNotFound) }

func (s *Store) CreateAccount(ctx context.Context, in modelconfig.AccountInput) (modelconfig.Account, error) {
	if strings.TrimSpace(in.APIKey) == "" {
		return modelconfig.Account{}, errors.New("model account: API key is required")
	}
	if in.Provider == "" {
		in.Provider = "qwen"
	}
	if in.Weight == 0 {
		in.Weight = 1
	}
	if in.TPMLimit == 0 {
		in.TPMLimit = 100000
	}
	if in.SessionLimit == 0 {
		in.SessionLimit = 60
	}
	id, err := uuid.NewV7()
	if err != nil {
		return modelconfig.Account{}, err
	}
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO model_accounts (id, provider, name, api_key, key_hint, endpoint, is_enabled, weight, priority, tpm_limit, session_limit, detected_tpm_limit, detected_session_limit)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,100000,60)`,
		id, in.Provider, in.Name, in.APIKey, modelKeyHint(in.APIKey), in.Endpoint, in.IsEnabled, in.Weight, in.Priority, in.TPMLimit, in.SessionLimit)
	if err != nil {
		return modelconfig.Account{}, fmt.Errorf("create model account: %w", err)
	}
	s.invalidateModelAccounts()
	return s.Account(ctx, id)
}

func (s *Store) UpdateAccount(ctx context.Context, id uuid.UUID, in modelconfig.AccountInput) (modelconfig.Account, error) {
	existing, err := s.Account(ctx, id)
	if err != nil {
		return modelconfig.Account{}, err
	}
	key := strings.TrimSpace(in.APIKey)
	if key == "" {
		key = existing.APIKey
	}
	if in.Provider == "" {
		in.Provider = existing.Provider
	}
	if in.Weight == 0 {
		in.Weight = 1
	}
	if in.TPMLimit == 0 {
		in.TPMLimit = 100000
	}
	if in.SessionLimit == 0 {
		in.SessionLimit = 60
	}
	_, err = s.Pool.Exec(ctx, `
		UPDATE model_accounts SET provider=$2, name=$3, api_key=$4, key_hint=$5, endpoint=$6,
		       is_enabled=$7, weight=$8, priority=$9, tpm_limit=$10, session_limit=$11, updated_at=now()
		WHERE id=$1`,
		id, in.Provider, in.Name, key, modelKeyHint(key), in.Endpoint, in.IsEnabled, in.Weight, in.Priority, in.TPMLimit, in.SessionLimit)
	if err != nil {
		return modelconfig.Account{}, fmt.Errorf("update model account: %w", err)
	}
	s.invalidateModelAccounts()
	return s.Account(ctx, id)
}

func (s *Store) DeleteAccount(ctx context.Context, id uuid.UUID) error {
	result, err := s.Pool.Exec(ctx, `DELETE FROM model_accounts WHERE id=$1`, id)
	if err != nil {
		return fmt.Errorf("delete model account: %w", err)
	}
	if result.RowsAffected() == 0 {
		return errModelAccountNotFound
	}
	s.invalidateModelAccounts()
	return nil
}

func (s *Store) RecordTest(ctx context.Context, id uuid.UUID, result modelconfig.TestResult) error {
	_, err := s.Pool.Exec(ctx, `
		UPDATE model_accounts SET last_test_at=now(), last_test_ok=$2, last_test_latency_ms=$3,
		       last_test_error=$4, updated_at=now() WHERE id=$1`,
		id, result.OK, result.LatencyMs, result.Message)
	if err != nil {
		return fmt.Errorf("record model account test: %w", err)
	}
	s.invalidateModelAccounts()
	return nil
}

func (s *Store) Settings(ctx context.Context) (modelconfig.Settings, error) {
	now := time.Now()
	s.modelMu.Lock()
	if !s.modelSettingsAt.IsZero() && now.Sub(s.modelSettingsAt) < modelConfigCacheTTL {
		settings := s.modelSettings
		s.modelMu.Unlock()
		return settings, nil
	}
	s.modelMu.Unlock()

	var settings modelconfig.Settings
	err := s.Pool.QueryRow(ctx, `
		SELECT provider, model, voice, turn_mode, turn_threshold, turn_silence_ms, enable_search, temperature, strategy
		FROM model_settings WHERE singleton`).Scan(
		&settings.Provider, &settings.Model, &settings.Voice, &settings.TurnType,
		&settings.Threshold, &settings.SilenceMs, &settings.EnableSearch, &settings.Temperature, &settings.Strategy)
	if err != nil {
		return modelconfig.Settings{}, fmt.Errorf("read model settings: %w", err)
	}
	s.modelMu.Lock()
	s.modelSettings = settings
	s.modelSettingsAt = now
	s.modelMu.Unlock()
	return settings, nil
}

func (s *Store) UpdateSettings(ctx context.Context, in modelconfig.SettingsInput) (modelconfig.Settings, error) {
	if in.Provider == "" {
		in.Provider = "qwen"
	}
	if in.TurnType == "" {
		in.TurnType = "server_vad"
	}
	if in.SilenceMs == 0 {
		in.SilenceMs = 500
	}
	if in.Strategy == "" {
		in.Strategy = modelconfig.StrategyRoundRobin
	}
	_, err := s.Pool.Exec(ctx, `
		INSERT INTO model_settings (singleton, provider, model, voice, turn_mode, turn_threshold, turn_silence_ms, enable_search, temperature, strategy, updated_at)
		VALUES (true, $1, $2, $3, $4, $5, $6, $7, $8, $9, now())
		ON CONFLICT (singleton) DO UPDATE SET provider=EXCLUDED.provider, model=EXCLUDED.model,
			voice=EXCLUDED.voice, turn_mode=EXCLUDED.turn_mode, turn_threshold=EXCLUDED.turn_threshold,
			turn_silence_ms=EXCLUDED.turn_silence_ms, enable_search=EXCLUDED.enable_search,
			temperature=EXCLUDED.temperature, strategy=EXCLUDED.strategy, updated_at=now()`,
		in.Provider, in.Model, in.Voice, in.TurnType, in.Threshold, in.SilenceMs, in.EnableSearch, in.Temperature, in.Strategy)
	if err != nil {
		return modelconfig.Settings{}, fmt.Errorf("update model settings: %w", err)
	}
	s.invalidateModelSettings()
	return s.Settings(ctx)
}

// SelectAccount returns an enabled account. TPM is deliberately not an
// admission gate: the rolling token count is reported through
// RecordUsage/ACCOUNT_TPM_LIMIT, but the provider decides whether a request is
// over its quota. The session-start count remains an admission gate because it
// is a concurrency control, not a TPM claim.
// round_robin rotates; least_tpm picks the lowest current utilization
// (TPMUsed/TPMLimit), with active sessions and priority breaking ties.
func (s *Store) SelectAccount(ctx context.Context) (modelconfig.Account, error) {
	accounts, err := s.cachedAccounts(ctx)
	if err != nil {
		return modelconfig.Account{}, err
	}
	strategy := modelconfig.StrategyRoundRobin
	if settings, err := s.Settings(ctx); err == nil && settings.Strategy != "" {
		strategy = settings.Strategy
	}
	now := time.Now()
	s.modelMu.Lock()
	defer s.modelMu.Unlock()
	eligible := make([]modelAccountCandidate, 0, len(accounts))
	hasEnabled := false
	for _, account := range accounts {
		if !account.IsEnabled {
			continue
		}
		hasEnabled = true
		usage := s.usageLocked(account.ID, now)
		tokens, starts := usageTotals(usage)
		// TPM is observed, never enforced here: a request over the local
		// limit still goes to the provider, whose response is authoritative.
		if account.SessionLimit > 0 && starts >= account.SessionLimit {
			continue
		}
		eligible = append(eligible, modelAccountCandidate{account: account, tokens: tokens})
	}
	if !hasEnabled {
		return modelconfig.Account{}, ErrNoEnabledAccount
	}
	if len(eligible) == 0 {
		return modelconfig.Account{}, ErrNoAccountQuota
	}

	index := 0
	if strategy == modelconfig.StrategyLeastTPM {
		index = s.leastTPMIndex(eligible)
	} else {
		index = s.modelNext % len(eligible)
	}
	s.modelNext++
	selected := eligible[index].account
	usage := s.modelUsage[selected.ID]
	usage.starts = append(usage.starts, now)
	if s.modelActive == nil {
		s.modelActive = map[uuid.UUID]int{}
	}
	s.modelActive[selected.ID]++
	selected.ActiveSessions = s.modelActive[selected.ID]
	selected.TPMUsed, _ = usageTotals(*usage)
	return selected, nil
}

type modelAccountCandidate struct {
	account modelconfig.Account
	tokens  int64
}

// leastTPMIndex compares utilization rather than raw tokens, so a 20k/100k
// account is preferred over a 1k/2k one. Active sessions and then priority
// break ties; the lock is held by the caller.
func (s *Store) leastTPMIndex(candidates []modelAccountCandidate) int {
	best := 0
	score := func(i int) float64 {
		limit := candidates[i].account.TPMLimit
		if limit <= 0 {
			return 0
		}
		return float64(candidates[i].tokens) / float64(limit)
	}
	for i := 1; i < len(candidates); i++ {
		left, right := score(i), score(best)
		if left < right ||
			(left == right && s.modelActive[candidates[i].account.ID] < s.modelActive[candidates[best].account.ID]) ||
			(left == right && s.modelActive[candidates[i].account.ID] == s.modelActive[candidates[best].account.ID] &&
				candidates[i].account.Priority < candidates[best].account.Priority) {
			best = i
		}
	}
	return best
}

func (s *Store) cachedAccounts(ctx context.Context) ([]modelconfig.Account, error) {
	now := time.Now()
	s.modelMu.Lock()
	if s.modelAccounts != nil && now.Sub(s.modelAccountsAt) < modelConfigCacheTTL {
		accounts := append([]modelconfig.Account(nil), s.modelAccounts...)
		s.modelMu.Unlock()
		return accounts, nil
	}
	s.modelMu.Unlock()
	accounts, err := s.loadAccounts(ctx)
	if err != nil {
		return nil, err
	}
	s.modelMu.Lock()
	s.modelAccounts = append([]modelconfig.Account(nil), accounts...)
	s.modelAccountsAt = now
	s.modelMu.Unlock()
	return accounts, nil
}
