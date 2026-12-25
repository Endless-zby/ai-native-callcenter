// SPDX-License-Identifier: Apache-2.0

package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/api"
	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
)

// ModelConfigService is the model account/default surface the HTTP layer needs.
type ModelConfigService interface {
	modelconfig.Source
	ListAccounts(ctx context.Context) ([]modelconfig.Account, error)
	Account(ctx context.Context, id uuid.UUID) (modelconfig.Account, error)
	CreateAccount(ctx context.Context, in modelconfig.AccountInput) (modelconfig.Account, error)
	UpdateAccount(ctx context.Context, id uuid.UUID, in modelconfig.AccountInput) (modelconfig.Account, error)
	DeleteAccount(ctx context.Context, id uuid.UUID) error
	RecordTest(ctx context.Context, id uuid.UUID, result modelconfig.TestResult) error
	UpdateSettings(ctx context.Context, in modelconfig.SettingsInput) (modelconfig.Settings, error)
	ListTpmEvents(ctx context.Context, page, pageSize int) ([]modelconfig.TpmEvent, int, error)
}

func (s *Server) ListModelAccounts(w http.ResponseWriter, r *http.Request) {
	if s.modelConfig == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "model accounts are unavailable", nil)
		return
	}
	accounts, err := s.modelConfig.ListAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternal, "cannot read model accounts", nil)
		return
	}
	items := make([]api.ModelAccount, 0, len(accounts))
	for _, account := range accounts {
		items = append(items, modelAccountOut(account))
	}
	writeJSON(w, http.StatusOK, api.ModelAccountList{Items: items})
}

func (s *Server) CreateModelAccount(w http.ResponseWriter, r *http.Request) {
	if s.modelConfig == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "model accounts are unavailable", nil)
		return
	}
	var in api.ModelAccountCreate
	if err := decodeModelJSON(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid model account", nil)
		return
	}
	input, ok := s.modelAccountInput(w, in.Provider, in.Name, &in.APIKey, in.Endpoint, in.IsEnabled, in.Weight, in.Priority, in.TpmLimit, in.SessionLimit, true)
	if !ok {
		return
	}
	account, err := s.modelConfig.CreateAccount(r.Context(), input)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, err.Error(), nil)
		return
	}
	writeJSON(w, http.StatusCreated, modelAccountOut(account))
}

func (s *Server) UpdateModelAccount(w http.ResponseWriter, r *http.Request, accountID uuid.UUID) {
	if s.modelConfig == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "model accounts are unavailable", nil)
		return
	}
	existing, err := s.modelConfig.Account(r.Context(), accountID)
	if err != nil {
		s.writeModelConfigError(w, err)
		return
	}
	var in api.ModelAccountUpdate
	if err := decodeModelJSON(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid model account", nil)
		return
	}
	providerName := existing.Provider
	if in.Provider != nil {
		providerName = *in.Provider
	}
	name := existing.Name
	if in.Name != nil {
		name = *in.Name
	}
	key := existing.APIKey
	if in.APIKey != nil {
		key = *in.APIKey
	}
	endpoint := existing.Endpoint
	if in.Endpoint != nil {
		endpoint = *in.Endpoint
	}
	enabled := existing.IsEnabled
	if in.IsEnabled != nil {
		enabled = *in.IsEnabled
	}
	weight := existing.Weight
	if in.Weight != nil {
		weight = *in.Weight
	}
	priority := existing.Priority
	if in.Priority != nil {
		priority = *in.Priority
	}
	tpm := existing.TPMLimit
	if in.TpmLimit != nil {
		tpm = *in.TpmLimit
	}
	session := existing.SessionLimit
	if in.SessionLimit != nil {
		session = *in.SessionLimit
	}
	input, ok := s.modelAccountInput(w, &providerName, name, &key, &endpoint, &enabled, &weight, &priority, &tpm, &session, false)
	if !ok {
		return
	}
	account, err := s.modelConfig.UpdateAccount(r.Context(), accountID, input)
	if err != nil {
		s.writeModelConfigError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, modelAccountOut(account))
}

func (s *Server) DeleteModelAccount(w http.ResponseWriter, r *http.Request, accountID uuid.UUID) {
	if s.modelConfig == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "model accounts are unavailable", nil)
		return
	}
	if err := s.modelConfig.DeleteAccount(r.Context(), accountID); err != nil {
		s.writeModelConfigError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) TestModelAccount(w http.ResponseWriter, r *http.Request, accountID uuid.UUID) {
	if s.modelConfig == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "model accounts are unavailable", nil)
		return
	}
	account, err := s.modelConfig.Account(r.Context(), accountID)
	if err != nil {
		s.writeModelConfigError(w, err)
		return
	}
	settings, err := s.modelConfig.Settings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternal, "cannot read model settings", nil)
		return
	}
	profile := provider.QwenProfile()
	profile.APIKey = account.APIKey
	profile.Model = settings.Model
	if profile.Model == "" {
		profile.Model = "qwen-audio-3.1-realtime-flash"
	}
	if account.Endpoint != "" {
		profile.Endpoint = account.Endpoint
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	started := time.Now()
	result := modelconfig.TestResult{Model: profile.Model}
	session, err := provider.New(profile, slog.Default())
	if err == nil {
		gate := make(chan struct{})
		close(gate)
		startErr := session.Start(ctx, provider.SessionConfig{
			Instructions: "Connectivity check. Do not produce a spoken reply.",
			InputFormat:  profile.LinearInput,
			OutputFormat: profile.LinearOutput,
			Turn:         provider.DefaultTurnDetection(),
			OpeningGate:  gate,
		})
		_ = session.Close(context.Background())
		err = startErr
	}
	result.LatencyMs = int(time.Since(started).Milliseconds())
	if err != nil {
		result.Message = redactKey(err.Error(), account.APIKey)
	} else {
		result.OK = true
	}
	_ = s.modelConfig.RecordTest(r.Context(), accountID, result)
	writeJSON(w, http.StatusOK, api.ModelAccountTestResult{
		Ok: result.OK, LatencyMs: result.LatencyMs, Model: &result.Model, Message: &result.Message,
	})
}

func (s *Server) ListModelTpmEvents(w http.ResponseWriter, r *http.Request, params api.ListModelTpmEventsParams) {
	if s.modelConfig == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "model accounts are unavailable", nil)
		return
	}
	page := 1
	if params.Page != nil && *params.Page > 0 {
		page = *params.Page
	}
	events, total, err := s.modelConfig.ListTpmEvents(r.Context(), page, 10)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternal, "cannot read TPM events", nil)
		return
	}
	items := make([]api.ModelTpmEvent, 0, len(events))
	for _, event := range events {
		flowSlug, did := event.FlowSlug, event.DID
		items = append(items, api.ModelTpmEvent{
			ID: event.ID, OccurredAt: event.OccurredAt, AccountID: event.AccountID,
			AccountName: event.AccountName, KeyHint: event.KeyHint, CallID: event.CallID,
			FlowSlug: &flowSlug, DID: &did, Reason: event.Reason,
			TpmUsed: event.TPMUsed, TpmLimit: event.TPMLimit, Tokens: event.Tokens,
		})
	}
	writeJSON(w, http.StatusOK, api.ModelTpmEventList{Items: items, Total: total, Page: page, PageSize: 10})
}

// GetModelAccountUsage returns the process-local usage ring, oldest first.
// An empty list is a valid answer (for example just after a restart).
func (s *Server) GetModelAccountUsage(w http.ResponseWriter, r *http.Request) {
	out := api.ModelAccountUsageHistory{
		WindowSeconds: 2 * 60 * 60,
		Samples:       []api.ModelAccountUsageSample{},
	}
	if s.modelUsage != nil {
		if window := int(s.modelUsage.Window().Seconds()); window > 0 {
			out.WindowSeconds = window
		}
		for _, sample := range s.modelUsage.Samples() {
			accounts := make([]api.ModelAccountUsageAccount, 0, len(sample.Accounts))
			for _, account := range sample.Accounts {
				accounts = append(accounts, api.ModelAccountUsageAccount{
					AccountID: account.AccountID, Name: account.Name, KeyHint: account.KeyHint,
					TpmUsed: account.TPMUsed, TpmLimit: account.TPMLimit,
					ActiveSessions: account.ActiveSessions, SessionStarts: account.SessionStarts,
				})
			}
			out.Samples = append(out.Samples, api.ModelAccountUsageSample{
				SampledAt: sample.SampledAt, Accounts: accounts,
			})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) GetModelSettings(w http.ResponseWriter, r *http.Request) {
	if s.modelConfig == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "model settings are unavailable", nil)
		return
	}
	settings, err := s.modelConfig.Settings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternal, "cannot read model settings", nil)
		return
	}
	writeJSON(w, http.StatusOK, modelSettingsOut(settings))
}

func (s *Server) UpdateModelSettings(w http.ResponseWriter, r *http.Request) {
	if s.modelConfig == nil {
		writeError(w, http.StatusServiceUnavailable, CodeStorageDown, "model settings are unavailable", nil)
		return
	}
	var in api.ModelSettingsUpdate
	if err := decodeModelJSON(w, r, &in); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationFailed, "invalid model settings", nil)
		return
	}
	settings := modelconfig.Settings{
		Provider: in.Provider, Model: in.Model, Voice: in.Voice,
		TurnType: string(in.TurnDetection.Type), SilenceMs: derefInt(in.TurnDetection.SilenceMs),
		EnableSearch: in.EnableSearch, Strategy: string(in.Strategy),
	}
	if in.TurnDetection.Threshold != nil {
		v := float64(*in.TurnDetection.Threshold)
		settings.Threshold = &v
	}
	if in.Temperature != nil {
		v := float64(*in.Temperature)
		settings.Temperature = &v
	}
	if !modelSettingsValid(w, settings) {
		return
	}
	updated, err := s.modelConfig.UpdateSettings(r.Context(), settings)
	if err != nil {
		writeError(w, http.StatusInternalServerError, CodeInternal, "cannot update model settings", nil)
		return
	}
	writeJSON(w, http.StatusOK, modelSettingsOut(updated))
}

func (s *Server) writeModelConfigError(w http.ResponseWriter, err error) {
	if store.IsModelAccountNotFound(err) {
		writeError(w, http.StatusNotFound, CodeNotFound, "model account not found", nil)
		return
	}
	writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, err.Error(), nil)
}

func (s *Server) modelAccountInput(w http.ResponseWriter, providerName *string, name string, key *string, endpoint *string, enabled *bool, weight, priority, tpm, session *int, requireKey bool) (modelconfig.AccountInput, bool) {
	providerValue := "qwen"
	if providerName != nil && strings.TrimSpace(*providerName) != "" {
		providerValue = strings.TrimSpace(*providerName)
	}
	if providerValue != provider.NameQwen {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "only the qwen provider is supported", nil)
		return modelconfig.AccountInput{}, false
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 120 {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "account name must be 1-120 characters", nil)
		return modelconfig.AccountInput{}, false
	}
	keyValue := ""
	if key != nil {
		keyValue = strings.TrimSpace(*key)
	}
	if requireKey && keyValue == "" {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "API key is required", nil)
		return modelconfig.AccountInput{}, false
	}
	input := modelconfig.AccountInput{Provider: providerValue, Name: name, APIKey: keyValue}
	if endpoint != nil {
		input.Endpoint = strings.TrimSpace(*endpoint)
	}
	if enabled != nil {
		input.IsEnabled = *enabled
	} else if requireKey {
		input.IsEnabled = true
	}
	if weight != nil {
		input.Weight = *weight
	} else if requireKey {
		input.Weight = 1
	}
	if priority != nil {
		input.Priority = *priority
	}
	if tpm != nil {
		input.TPMLimit = *tpm
	}
	if session != nil {
		input.SessionLimit = *session
	}
	return input, true
}

func modelSettingsValid(w http.ResponseWriter, settings modelconfig.Settings) bool {
	profile := provider.QwenProfile()
	if settings.Provider == "" {
		settings.Provider = "qwen"
	}
	if settings.Provider != provider.NameQwen {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "only the qwen provider is supported", nil)
		return false
	}
	if !provider.ModelSupported(profile, settings.Model) {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, fmt.Sprintf("model %q is not offered", settings.Model), nil)
		return false
	}
	model := settings.Model
	if model == "" {
		model = profile.Model
	}
	if !provider.VoiceSupported(profile, model, settings.Voice) {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "voice is not offered for this model", nil)
		return false
	}
	switch settings.TurnType {
	case "server_vad", "smart_turn", "smart_turn_v2":
	default:
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "invalid turn detection type", nil)
		return false
	}
	if settings.TurnType != "server_vad" && settings.SilenceMs != 0 {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "silenceMs is only meaningful for server_vad", nil)
		return false
	}
	if settings.SilenceMs != 0 && (settings.SilenceMs < 200 || settings.SilenceMs > 6000) {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "silenceMs must be 200-6000", nil)
		return false
	}
	if settings.Threshold != nil && (*settings.Threshold < -1 || *settings.Threshold > 1) {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "threshold must be -1 to 1", nil)
		return false
	}
	if settings.Temperature != nil && (*settings.Temperature < 0 || *settings.Temperature >= 2) {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "temperature must be 0 up to but not including 2", nil)
		return false
	}
	if settings.Strategy != "" && settings.Strategy != modelconfig.StrategyRoundRobin && settings.Strategy != modelconfig.StrategyLeastTPM {
		writeError(w, http.StatusUnprocessableEntity, CodeValidationFailed, "unsupported routing strategy", nil)
		return false
	}
	return true
}

func modelAccountOut(account modelconfig.Account) api.ModelAccount {
	last := account.LastTestAt
	latency := account.LastTestLatencyMs
	endpoint := account.Endpoint
	errText := account.LastTestError
	created, updated := account.CreatedAt, account.UpdatedAt
	detectedTpm, detectedSession := account.DetectedTPMLimit, account.DetectedSessionLimit
	return api.ModelAccount{
		ID: account.ID, Provider: account.Provider, Name: account.Name, KeyHint: account.KeyHint,
		Endpoint: &endpoint, IsEnabled: account.IsEnabled, Weight: account.Weight, Priority: account.Priority,
		TpmLimit: account.TPMLimit, SessionLimit: account.SessionLimit,
		TpmUsed: &account.TPMUsed, SessionStarts: &account.SessionStarts, ActiveSessions: &account.ActiveSessions,
		DetectedTpmLimit: &detectedTpm, DetectedSessionLimit: &detectedSession,
		LastTestAt: last, LastTestOk: account.LastTestOK, LastTestLatencyMs: &latency, LastTestError: &errText,
		CreatedAt: &created, UpdatedAt: &updated,
	}
}

func modelSettingsOut(settings modelconfig.Settings) api.ModelSettings {
	apiSettings := api.ModelSettings{
		Provider: settings.Provider, Model: settings.Model, Voice: settings.Voice,
		EnableSearch: settings.EnableSearch, Strategy: api.ModelSettingsStrategy(settings.Strategy),
		TurnDetection: api.ModelTurnDetection{
			Type: api.ModelTurnDetectionType(settings.TurnType), SilenceMs: intPtr(settings.SilenceMs),
		},
	}
	if settings.Threshold != nil {
		v := float32(*settings.Threshold)
		apiSettings.TurnDetection.Threshold = &v
	}
	if settings.Temperature != nil {
		v := float32(*settings.Temperature)
		apiSettings.Temperature = &v
	}
	return apiSettings
}

func intPtr(value int) *int { return &value }
func derefInt(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}
func redactKey(text, key string) string {
	if key == "" {
		return text
	}
	return strings.ReplaceAll(text, key, "****")
}

func decodeModelJSON(w http.ResponseWriter, r *http.Request, v any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(v); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != nil && err != io.EOF {
		return err
	}
	return nil
}
