// SPDX-License-Identifier: Apache-2.0

// Package callchain stores and presents the complete, ordered story of a call.
// It is deliberately read-side: the call path keeps its existing controllers,
// while a separate importer turns the application logs and the ledger into
// per-call events, summaries and anomalies.
package callchain

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

var ErrNotFound = errors.New("call chain call not found")

const (
	StageCall     = "CALL"
	StageMedia    = "MEDIA"
	StageAI       = "AI"
	StageTool     = "TOOL"
	StageQueue    = "QUEUE"
	StageHangup   = "HANGUP"
	StagePostCall = "POST_CALL"
)

// Event codes are stable identifiers. The UI and the anomaly rules use these
// names rather than matching raw log messages.
const (
	EventCallInvited          = "CALL_INVITED"
	EventRTPStarted           = "RTP_STARTED"
	EventFirstMedia           = "FIRST_MEDIA"
	EventMediaNeverStarted    = "MEDIA_NEVER_STARTED"
	EventFirstBotAudio        = "FIRST_BOT_AUDIO"
	EventOpeningBeforeMedia   = "OPENING_BEFORE_MEDIA"
	EventAIConversation       = "AI_CONVERSATION_STARTED"
	EventAIBridged            = "AI_BRIDGED"
	EventProviderSession      = "PROVIDER_SESSION_CREATED"
	EventModelResponseStarted = "MODEL_RESPONSE_STARTED"
	EventModelRoundFinished   = "MODEL_ROUND_FINISHED"
	EventModelPlaybackDrained = "MODEL_PLAYBACK_DRAINED"
	EventTurnLatency          = "TURN_LATENCY"
	EventCallerTranscript     = "CALLER_TRANSCRIPT"
	EventBotTranscript        = "BOT_TRANSCRIPT"
	EventProviderNoResponse   = "PROVIDER_NO_RESPONSE"
	EventProviderError        = "PROVIDER_RECOVERABLE_ERROR"
	EventResponseInterrupted  = "MODEL_RESPONSE_INTERRUPTED"
	EventToolRequested        = "TOOL_REQUESTED"
	EventToolRan              = "TOOL_RAN"
	EventToolHandled          = "TOOL_HANDLED"
	EventTransferToQueue      = "TRANSFER_TO_QUEUE"
	EventTransferFailed       = "TRANSFER_FAILED"
	EventCallerLegEnded       = "CALLER_LEG_ENDED"
	EventAIBYESSent           = "AI_BYE_SENT"
	EventPartyStateChanged    = "PARTY_STATE_CHANGED"
	EventQueueJoined          = "QUEUE_JOINED"
	EventQueueOffered         = "QUEUE_OFFERED"
	EventQueueBridged         = "QUEUE_BRIDGED"
	EventQueueAbandoned       = "QUEUE_ABANDONED"
	EventQueueLeft            = "QUEUE_LEFT"
	EventRTP_Summary          = "AI_RTP_SUMMARY"
	EventRClawSync            = "RCLAW_SYNC"
	EventCallbackReconcile    = "CALLBACK_RECONCILE_FAILED"
	EventCallbackCompleted    = "CALLBACK_RECONCILE_COMPLETED"
	EventWorkOrderGenerated   = "WORK_ORDER_GENERATED"
	EventWorkOrderFailed      = "WORK_ORDER_GENERATION_FAILED"
	EventRecordingNotIngested = "RECORDING_NOT_INGESTED"
	EventCallTimeLimit        = "CALL_TIME_LIMIT"
	EventModelAudioDropped    = "MODEL_AUDIO_DROPPED"
	EventAIModelTPMLimit      = "AI_MODEL_TPM_LIMIT"
	EventServiceRestartCall   = "SERVICE_RESTART_CALL_INTERRUPTED"
	EventUnbackedClaim        = "UNBACKED_CLAIM"
	EventGoodbyeWithoutTool   = "BOT_GOODBYE_WITHOUT_TOOL"
	EventGoodbyeGraceHangup   = "BOT_GOODBYE_GRACE_HANGUP"
	EventDeadAir              = "DEAD_AIR"
	EventSilenceClosing       = "SILENCE_CLOSING"
	EventAICWarning           = "AICC_WARNING"
	EventAICError             = "AICC_ERROR"
	EventCallerAudioLevel     = "CALLER_AUDIO_LEVEL"
	EventWorkflowDecision     = "WORKFLOW_DECISION"
)

// Event is one fact in a call chain. SourceRole and TargetRole are logical
// roles (CALLER, FS, AI_UAS, QWEN, TOOL, QUEUE, AGENT); they are not addresses.
// Transport and Protocol say how the fact travelled.
type Event struct {
	CallID     uuid.UUID
	Key        string
	OccurredAt time.Time
	Stage      string
	Code       string
	Source     string
	Actor      string
	SourceRole string
	TargetRole string
	Transport  string
	Protocol   string
	Status     string
	Leg        string
	PartyID    string
	ChannelID  string
	QueueID    *uuid.UUID
	AgentID    *uuid.UUID
	DurationMs *int
	Attributes map[string]any
	Raw        map[string]any
}

// CDR is the read-side view of one ledger row. The store adapter fills it
// from the existing CDR without changing the ledger schema.
type CDR struct {
	CallID         uuid.UUID
	StartedAt      time.Time
	AnsweredAt     time.Time
	EndedAt        time.Time
	CallType       string
	Language       string
	FromNumber     string
	ToNumber       string
	DID            string
	FlowID         *uuid.UUID
	QueueID        *uuid.UUID
	AgentIDs       []uuid.UUID
	PrimaryAgentID *uuid.UUID
	RingSec        int
	BotSec         int
	QueueWaitSec   int
	TalkSec        int
	TotalSec       int
	Status         string
	HangupCause    string
	MissedReason   string
	IsContained    bool
	HasRecording   bool
}

// QueueEvent is the read-side view of queue_events.
type QueueEvent struct {
	OccurredAt time.Time
	QueueID    uuid.UUID
	Event      string
	AgentID    *uuid.UUID
	WaitMs     int
}

// Summary is the one-row-per-call projection the dashboard searches. Every
// field is derived from the ledger and the normalized event chain; definitions
// live in summary.go and are covered by unit tests.
type Summary struct {
	CallID               uuid.UUID
	StartedAt            *time.Time
	AnsweredAt           *time.Time
	EndedAt              *time.Time
	CallType             string
	FromNumber           string
	ToNumber             string
	DID                  string
	SIPCallID            string
	Language             string
	FlowID               *uuid.UUID
	QueueID              *uuid.UUID
	AgentIDs             []uuid.UUID
	PrimaryAgentID       *uuid.UUID
	Status               string
	Outcome              string
	IsFinished           bool
	IsContained          bool
	MissedReason         string
	HangupParty          string
	HangupCause          string
	HangupSIPStatus      int
	TransferAttempted    bool
	HumanAnswered        bool
	HumanAnsweredAt      *time.Time
	QueueJoinedAt        *time.Time
	QueueWaitSec         int
	BotSec               int
	TalkSec              int
	TotalSec             int
	RingSec              int
	FirstMediaAt         *time.Time
	FirstMediaMs         *int
	FirstCallerSpeechAt  *time.Time
	CallerSpeechLevelDb  *float64
	CallerNoiseFloorDb   *float64
	OpeningAudioAt       *time.Time
	OpeningAudioMs       *int
	FirstModelResponseAt *time.Time
	FirstModelReplyAt    *time.Time
	FirstModelReplyMs    *int
	Verdict              string
	PrimaryIssueCode     string
	PrimaryIssueText     string
	PrimaryProblemStage  string
	PrimaryProblemDomain string
	PrimaryUserImpact    string
	PrimaryConfidence    string
	PrimaryEvidence      map[string]any
	AbnormalCount        int
	WarnCount            int
	ErrorCount           int
	HighestSeverity      string
	AbnormalCodes        []string
	AbnormalCategories   []string
	HasUserImpact        bool
	HasBackofficeImpact  bool
	SlowestStage         string
	SlowestMs            int
	DataQuality          string
	EventCount           int
	HasCDR               bool
	HasRecording         bool
}

// Anomaly is one observed abnormal fact. Evidence is intentionally structured
// so the UI can explain a diagnosis without opening the raw logs first.
type Anomaly struct {
	CallID      uuid.UUID
	Code        string
	Category    string
	Stage       string
	Source      string
	Severity    string
	UserImpact  string
	OccurredAt  time.Time
	Title       string
	Summary     string
	Evidence    map[string]any
	RuleVersion string
}

// Filter is shared by the list and aggregate queries. Empty strings and nil
// pointers mean "no filter".
type Filter struct {
	From                *time.Time
	To                  *time.Time
	CallID              *uuid.UUID
	SIPCallID           string
	Number              string
	Caller              string
	Callee              string
	Callers             []string
	Callees             []string
	DID                 string
	QueueID             *uuid.UUID
	AgentID             *uuid.UUID
	CallType            string
	Status              string
	Outcome             string
	Verdict             string
	HangupParty         string
	PrimaryIssueCodes   []string
	AnomalyCode         string
	AnomalyCategory     string
	Severity            string
	IsTransferred       *bool
	IsHumanAnswered     *bool
	HasUserImpact       *bool
	HasBackofficeImpact *bool
	HasError            *bool
	HasWarningOnly      *bool
	MinFirstMediaMs     *int
	MinFirstModelMs     *int
	MinQueueWaitSec     *int
	Limit               int
	Offset              int
}

// Stats is the aggregate half of the dashboard. Distribution maps are keyed
// by the raw code/name, which lets the UI label them from the same catalog.
type Stats struct {
	Total             int
	Verdicts          map[string]int
	Outcomes          map[string]int
	HangupParties     map[string]int
	PrimaryIssues     map[string]int
	AnomalyCategories map[string]int
	AnomalyCodes      map[string]int
	Severities        map[string]int
	Callers           map[string]int
	Callees           map[string]int
	// ErrorCalls and WarnCalls count calls, not anomaly rows: a call with any
	// user-facing error goes to ErrorCalls (and not WarnCalls), a call whose
	// only user-facing anomalies are warnings goes to WarnCalls. Calls whose
	// only anomalies are post-call/backoffice are counted by their verdict.
	ErrorCalls      int
	WarnCalls       int
	AvgFirstMediaMs *float64
	P95FirstMediaMs *float64
	AvgFirstModelMs *float64
	P95FirstModelMs *float64
	AvgBotSec       *float64
	AvgTalkSec      *float64
	AvgQueueWaitSec *float64
	P95QueueWaitSec *float64
	AvgTotalSec     *float64
}

// Store is the persistence side the importer writes. Reader is the query side
// the API reads.
type Store interface {
	IngestEvents(context.Context, []Event) error
	LoadEvents(context.Context, uuid.UUID) ([]Event, error)
	SaveResult(context.Context, Summary, []Anomaly) error
	GetState(context.Context, string) (string, bool, error)
	SetState(context.Context, string, string) error
}

// Reader is what the HTTP layer consumes. ListEvents is in Store, so the
// concrete CallChainStore satisfies both halves.
type Reader interface {
	ListSummaries(context.Context, Filter) ([]Summary, int64, error)
	GetSummary(context.Context, uuid.UUID) (Summary, error)
	ListAnomalies(context.Context, uuid.UUID) ([]Anomaly, error)
	Stats(context.Context, Filter) (Stats, error)
}

type CDRLedger interface {
	CallChainCDR(ctx context.Context, callID uuid.UUID) (CDR, bool, error)
	CallChainCDRIDsSince(ctx context.Context, from, to time.Time) ([]uuid.UUID, error)
	CallChainQueueEvents(ctx context.Context, callID uuid.UUID) ([]QueueEvent, error)
}

// CallerAudioCandidate is one stored call whose recording can supply the
// caller-audio metrics that live calls log from their uplink frames.
type CallerAudioCandidate struct {
	CallID       uuid.UUID
	OccurredAt   time.Time
	RecordingKey string
}

// callerAudioBackfillStore is the optional store capability used once per
// recording-backed deployment to backfill calls recorded before audio levels
// were logged.
type callerAudioBackfillStore interface {
	CallerAudioBackfillCandidates(ctx context.Context, since time.Time) ([]CallerAudioCandidate, error)
}
