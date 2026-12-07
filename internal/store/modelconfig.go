// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
)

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

func modelKeyHint(key string) string {
	key = strings.TrimSpace(key)
	if len(key) <= 4 {
		return "****"
	}
	return "****" + key[len(key)-4:]
}

func (s *Store) ListAccounts(ctx context.Context) ([]modelconfig.Account, error) {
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
	return nil
}

func (s *Store) Settings(ctx context.Context) (modelconfig.Settings, error) {
	var settings modelconfig.Settings
	err := s.Pool.QueryRow(ctx, `
		SELECT provider, model, voice, turn_mode, turn_threshold, turn_silence_ms, enable_search, temperature, strategy
		FROM model_settings WHERE singleton`).Scan(
		&settings.Provider, &settings.Model, &settings.Voice, &settings.TurnType,
		&settings.Threshold, &settings.SilenceMs, &settings.EnableSearch, &settings.Temperature, &settings.Strategy)
	if err != nil {
		return modelconfig.Settings{}, fmt.Errorf("read model settings: %w", err)
	}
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
	return s.Settings(ctx)
}

// SelectAccount returns the next enabled account in priority order, rotating
// across the result. Round robin is the only strategy in this release.
func (s *Store) SelectAccount(ctx context.Context) (modelconfig.Account, error) {
	accounts, err := s.ListAccounts(ctx)
	if err != nil {
		return modelconfig.Account{}, err
	}
	enabled := accounts[:0]
	for _, account := range accounts {
		if account.IsEnabled {
			enabled = append(enabled, account)
		}
	}
	if len(enabled) == 0 {
		return modelconfig.Account{}, errors.New("model account: no enabled account")
	}
	s.modelMu.Lock()
	index := s.modelNext % len(enabled)
	s.modelNext++
	s.modelMu.Unlock()
	return enabled[index], nil
}
