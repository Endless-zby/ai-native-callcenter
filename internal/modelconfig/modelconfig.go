// SPDX-License-Identifier: Apache-2.0

// Package modelconfig holds the deployment's selectable model accounts and
// the defaults a flow inherits when it names none. It deliberately carries no
// provider client: the HTTP and call layers turn an account into a profile.
package modelconfig

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Strategy is how a new call chooses among enabled accounts.
const (
	StrategyRoundRobin = "round_robin"
	StrategyLeastTPM   = "least_tpm"
)

// Account is one provider credential. APIKey is server-side only and is never
// written to a response or a log.
type Account struct {
	ID                   uuid.UUID
	Provider             string
	Name                 string
	APIKey               string
	KeyHint              string
	Endpoint             string
	IsEnabled            bool
	Weight               int
	Priority             int
	TPMLimit             int
	SessionLimit         int
	TPMUsed              int64
	SessionStarts        int
	ActiveSessions       int
	DetectedTPMLimit     int
	DetectedSessionLimit int
	LastTestAt           *time.Time
	LastTestOK           bool
	LastTestLatencyMs    int
	LastTestError        string
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// Reasons a TPM event was recorded.
const (
	TpmReasonAccountLimit = "ACCOUNT_TPM_LIMIT"
	TpmReasonNoQuota      = "NO_ACCOUNT_QUOTA"
	// TpmReasonProviderQuota is the provider's own quota refusal, recorded
	// with the call that was refused. It is authoritative for the UI.
	TpmReasonProviderQuota = "PROVIDER_QUOTA_EXCEEDED"
)

// TpmEvent is a persisted trace of the account pool crossing a TPM limit. It
// never contains an API key.
type TpmEvent struct {
	ID          uuid.UUID
	OccurredAt  time.Time
	AccountID   *uuid.UUID
	AccountName string
	KeyHint     string
	CallID      *uuid.UUID
	FlowSlug    string
	DID         string
	Reason      string
	TPMUsed     int64
	TPMLimit    int
	Tokens      int
}

// TpmEventSink records limit crossings and exhausted selections.
type TpmEventSink interface {
	RecordTpmEvent(ctx context.Context, event TpmEvent) error
}

// AccountInput is a create or update request. APIKey empty on update keeps the
// stored key.
type AccountInput struct {
	Provider     string
	Name         string
	APIKey       string
	Endpoint     string
	IsEnabled    bool
	Weight       int
	Priority     int
	TPMLimit     int
	SessionLimit int
}

// Settings are the system-wide defaults the flow editor inherits.
type Settings struct {
	Provider     string
	Model        string
	Voice        string
	TurnType     string
	Threshold    *float64
	SilenceMs    int
	EnableSearch bool
	Temperature  *float64
	Strategy     string
}

// SettingsInput is a settings update.
type SettingsInput = Settings

// TestResult is a connectivity check outcome. It never contains the key.
type TestResult struct {
	OK        bool
	LatencyMs int
	Model     string
	Message   string
}

// Source is the runtime view of the configuration: choose an account for a
// new call and read the defaults a flow inherits.
type Source interface {
	SelectAccount(ctx context.Context) (Account, error)
	Settings(ctx context.Context) (Settings, error)
}

// ReleaseSource is implemented by a Source that tracks calls in flight. The
// orchestrator releases the account when a call ends; a Source without it
// simply has no live connection chart to maintain.
type ReleaseSource interface {
	ReleaseAccount(accountID string)
}

// Service is the administrator-facing surface.
type Service interface {
	Source
	ListAccounts(ctx context.Context) ([]Account, error)
	Account(ctx context.Context, id uuid.UUID) (Account, error)
	CreateAccount(ctx context.Context, in AccountInput) (Account, error)
	UpdateAccount(ctx context.Context, id uuid.UUID, in AccountInput) (Account, error)
	DeleteAccount(ctx context.Context, id uuid.UUID) error
	RecordTest(ctx context.Context, id uuid.UUID, result TestResult) error
	UpdateSettings(ctx context.Context, in SettingsInput) (Settings, error)
}
