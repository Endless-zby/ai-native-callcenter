// SPDX-License-Identifier: Apache-2.0

// Package callaudit judges one finished AI call after callback reconciliation
// has settled its callbacks. It reports findings and may notify staff. It does
// not create tasks or rewrite work orders.
package callaudit

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/rasonyang/ai-native-callcenter/internal/modelconfig"
	"github.com/rasonyang/ai-native-callcenter/internal/provider"
	"github.com/rasonyang/ai-native-callcenter/internal/store"
	"github.com/rasonyang/ai-native-callcenter/internal/tasknotify"
)

const (
	decisionModelURL = "https://llm-1gkswspeu601tpd4.cn-beijing.maas.aliyuncs.com/compatible-mode/v1/systemone"
	decisionModel    = "decision-model"
	maxResponseBytes = 16 << 20
	defaultTimeout   = 60 * time.Second
	pollInterval     = 5 * time.Second
	maxAttempts      = 3
	leaseFor         = 90 * time.Second
	maxErrorRunes    = 1000
	maxNoticeTries   = 3
	noticeTimeout    = 40 * time.Second
	noticeLeaseFor   = 60 * time.Second
	noticeRetryAfter = 30 * time.Second
	// staleAfter is how long an audit or notice stays worth doing. Older work,
	// such as what a long outage left behind, is given up.
	staleAfter = 30 * time.Minute
)

// The stages a failed audit names in its last error.
const (
	StageSettings   = "SETTINGS"
	StageReadCall   = "READ_CALL"
	StageBuildInput = "BUILD_INPUT"
	StageSaveInput  = "SAVE_INPUT"
	StageAccount    = "MODEL_ACCOUNT"
	StageModelCall  = "MODEL_CALL"
	StageDecide     = "DECIDE"
	StageSaveResult = "SAVE_RESULT"
	StagePanic      = "PANIC"
)

type stageError struct {
	stage string
	err   error
}

func (e *stageError) Error() string { return "[" + e.stage + "] " + e.err.Error() }
func (e *stageError) Unwrap() error { return e.err }

func at(stage string, err error) error {
	if err == nil {
		return nil
	}
	return &stageError{stage: stage, err: err}
}

const (
	SkipNoCustomerSpeech = "NO_CUSTOMER_SPEECH"
	SkipNotAICall        = "NOT_AI_CALL"
	SkipAuditDisabled    = "AUDIT_DISABLED"
)

// Store is the durable audit queue and its notification settings.
type Store interface {
	Settings(context.Context) (store.CallAuditSettings, error)
	Discover(context.Context, time.Duration) (int64, error)
	ExpireStale(context.Context, time.Duration) (int64, error)
	SaveInput(context.Context, store.CallAuditJob) error
	Claim(context.Context, string, time.Time, int) (store.CallAuditJob, bool, error)
	FailExhausted(context.Context, int) (int64, error)
	Finish(context.Context, store.CallAuditJob) error
	Skip(context.Context, store.CallAuditJob, string) error
	Fail(context.Context, store.CallAuditJob, string, string, time.Time) error
	ReconcileRevision(context.Context, uuid.UUID) (*uuid.UUID, error)
	FailAbandonedNotices(context.Context) (int64, error)
	ClaimNotice(context.Context, time.Time) (store.CallAuditJob, bool, error)
	SettleNotice(context.Context, store.CallAuditJob, string, string, time.Time) error
}

// Ledger reads the finished call the audit judges.
type Ledger interface {
	GetCDR(context.Context, uuid.UUID) (store.CDR, error)
	ListTranscript(context.Context, uuid.UUID) ([]store.TranscriptLine, error)
	ListCallbacks(context.Context, string, *uuid.UUID, int, int) ([]store.Callback, int64, error)
}

// Flows supplies the published revision pinned for the call.
type Flows interface {
	Summary(context.Context, uuid.UUID) (store.FlowSummary, error)
	Revision(context.Context, uuid.UUID, uuid.UUID) (store.FlowRevision, error)
}

// Accounts lists the deployment's model credentials.
type Accounts interface {
	ListAccounts(context.Context) ([]modelconfig.Account, error)
}

// Service owns the audit workers.
type Service struct {
	jobs     Store
	ledger   Ledger
	flows    Flows
	accounts Accounts
	client   *http.Client
	notify   Notifier
	log      *slog.Logger
	workerID string
	url      string
	slots    chan struct{}
	notices  chan struct{}
	wake     chan struct{}
	group    sync.WaitGroup
}

// Notifier sends one staff notice. Nil means notifications are unavailable.
type Notifier interface {
	Send(context.Context, store.CallAuditSettings, string, string) error
}

// DSHNotifier sends through the existing scheduled-task MCP endpoint.
type DSHNotifier struct {
	URL   string
	Token string
}

// Send delivers one notice to the configured audience.
func (n DSHNotifier) Send(ctx context.Context, settings store.CallAuditSettings, title, text string) error {
	sender, err := tasknotify.NewDSH(n.URL, n.Token)
	if err != nil {
		return err
	}
	return sender.SendExact(ctx, tasknotify.DSHNotification{
		TargetType: tasknotify.DSHTarget(settings.TargetType), ChannelCode: settings.ChannelCode,
		Title: title, Text: text,
	}, settings.Recipients)
}

// New constructs the auditor. It does not start workers.
func New(jobs Store, ledger Ledger, flows Flows, accounts Accounts, notify Notifier, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	return &Service{
		jobs: jobs, ledger: ledger, flows: flows, accounts: accounts, notify: notify, log: log,
		client: &http.Client{Timeout: defaultTimeout}, workerID: newWorkerID(), url: decisionModelURL,
		slots: make(chan struct{}, 2), notices: make(chan struct{}, 1), wake: make(chan struct{}, 1),
	}
}

func newWorkerID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Run drains due jobs until ctx ends.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		s.guard("poll", func() { s.poll(ctx) })
		select {
		case <-ctx.Done():
			s.group.Wait()
			return
		case <-ticker.C:
		case <-s.wake:
		}
	}
}

// guard keeps a panic in the auditor from ending the process.
func (s *Service) guard(what string, fn func()) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("call audit panicked", "where", what, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
		}
	}()
	fn()
}

func (s *Service) poll(ctx context.Context) {
	// Nothing is claimed until stale work is out of the way.
	if n, err := s.jobs.ExpireStale(ctx, staleAfter); err != nil {
		s.log.ErrorContext(ctx, "cannot expire stale call audits", "error", err)
		return
	} else if n > 0 {
		s.log.WarnContext(ctx, "gave up stale call audits and notices", "count", n)
	}
	s.guard("audit poll", func() { s.drain(ctx) })
	s.guard("notice poll", func() { s.drainNotices(ctx) })
}

func (s *Service) drain(ctx context.Context) {
	if _, err := s.jobs.Discover(ctx, staleAfter); err != nil {
		s.log.ErrorContext(ctx, "cannot discover calls to audit", "error", err)
	}
	if n, err := s.jobs.FailExhausted(ctx, maxAttempts); err != nil {
		s.log.ErrorContext(ctx, "cannot fail exhausted call audits", "error", err)
		return
	} else if n > 0 {
		s.log.WarnContext(ctx, "failed call audits whose final worker disappeared", "jobs", n)
	}
	for len(s.slots) < cap(s.slots) {
		job, ok, err := s.jobs.Claim(ctx, s.workerID, time.Now().Add(leaseFor), maxAttempts)
		if err != nil {
			s.log.ErrorContext(ctx, "cannot claim call audit", "error", err)
			return
		}
		if !ok {
			return
		}
		s.slots <- struct{}{}
		s.group.Add(1)
		go func() {
			defer s.group.Done()
			defer func() { <-s.slots }()
			s.guard("job", func() { s.runJob(job) })
		}()
	}
}

func (s *Service) runJob(job store.CallAuditJob) {
	ctx, cancel := context.WithTimeout(context.Background(), defaultTimeout+15*time.Second)
	defer cancel()
	log := s.log.With("callId", job.CallID, "attempt", job.Attempts, "workerId", s.workerID)
	defer func() {
		if r := recover(); r != nil {
			log.Error("call audit panicked", "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
			// A panic would only repeat, so the call is given up at once.
			job.Attempts = maxAttempts
			s.fail(job, at(StagePanic, fmt.Errorf("%v", r)))
		}
	}()
	if err := s.audit(ctx, &job); err != nil {
		if errors.Is(err, store.ErrCallAuditClaimLost) {
			log.Info("call audit claim was superseded")
			return
		}
		log.Error("call audit failed", "error", err)
		s.fail(job, err)
	}
}

// audit fills job as it reads, so a failure keeps what was already known.
func (s *Service) audit(ctx context.Context, job *store.CallAuditJob) error {
	started := time.Now()
	stage := StageSettings
	err := s.auditStages(ctx, job, started, &stage)
	return at(stage, err)
}

func (s *Service) auditStages(ctx context.Context, job *store.CallAuditJob, started time.Time, stage *string) error {
	settings, err := s.jobs.Settings(ctx)
	if err != nil {
		return fmt.Errorf("read call-audit settings: %w", err)
	}
	if !settings.IsAuditEnabled {
		return s.jobs.Skip(ctx, *job, SkipAuditDisabled)
	}
	*stage = StageReadCall
	cdr, err := s.ledger.GetCDR(ctx, job.CallID)
	if err != nil {
		return fmt.Errorf("read CDR: %w", err)
	}
	job.FromNumber = cdr.FromNumber
	if !cdr.StartedAt.IsZero() {
		startedAt := cdr.StartedAt
		job.StartedAtCall = &startedAt
	}
	lines, err := s.ledger.ListTranscript(ctx, job.CallID)
	if err != nil {
		keepPartialInput(job, cdr, nil, nil)
		return fmt.Errorf("read transcript: %w", err)
	}
	if cdr.FlowID == nil || (cdr.Status != store.CDRStatusAnswered && cdr.BotSec <= 0) {
		*stage = StageSaveResult
		return s.jobs.Skip(ctx, *job, SkipNotAICall)
	}
	*stage = StageBuildInput
	if !HasCustomerSpeech(lines) {
		*stage = StageSaveResult
		return s.jobs.Skip(ctx, *job, SkipNoCustomerSpeech)
	}
	*stage = StageReadCall
	revisionID, spec, err := s.flowSpec(ctx, job.CallID, *cdr.FlowID)
	if err != nil {
		keepPartialInput(job, cdr, lines, nil)
		return err
	}
	job.FlowRevisionID = &revisionID
	hotel, err := s.hotelName(ctx, *cdr.FlowID)
	if err != nil {
		keepPartialInput(job, cdr, lines, spec)
		return err
	}
	callbacks, err := s.callbacks(ctx, job.CallID)
	if err != nil {
		keepPartialInput(job, cdr, lines, spec)
		return err
	}
	*stage = StageBuildInput
	state := BuildState(cdr, lines, spec, callbacks)
	input, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode decision state: %w", err)
	}
	job.Model = decisionModel
	job.ModelInput = input
	*stage = StageSaveInput
	if err := s.jobs.SaveInput(ctx, *job); err != nil {
		return fmt.Errorf("save decision input: %w", err)
	}
	*stage = StageAccount
	account, err := decisionAccount(ctx, s.accounts)
	if err != nil {
		return err
	}
	*stage = StageModelCall
	raw, response, err := s.ask(ctx, account.APIKey, string(input))
	if err != nil {
		return err
	}
	job.ModelOutput = raw
	*stage = StageDecide
	decision := Normalize(response)
	answers, _ := json.Marshal(decision.Answers)
	issues, _ := json.Marshal(decision.Issues)
	passed := decision.QualityPassed
	duration := int(time.Since(started).Milliseconds())
	job.Answers = answers
	job.Issues = issues
	job.NextAction = decision.NextAction
	job.NextActionLabel = decision.NextActionLabel
	job.Priority = decision.Priority
	job.Emotion = decision.Emotion
	job.IsQualityPassed = &passed
	job.DurationMs = &duration
	// The notice is queued with the result and delivered on its own, so a
	// failed delivery or a lost write never repeats the model call or the notice.
	job.NotifyStatus, job.NotifyError = "SKIPPED", ""
	job.NotifyTitle, job.NotifyText = "", ""
	if NeedsNotice(decision.NextAction) {
		job.NotifyStatus = "PENDING"
		job.NotifyTitle, job.NotifyText = NoticeText(job.CallID.String(), hotel, job.FromNumber, decision)
	}
	*stage = StageSaveResult
	if err := s.jobs.Finish(ctx, *job); err != nil {
		return err
	}
	if job.NotifyStatus == "PENDING" {
		select {
		case s.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

// keepPartialInput records what was read before a read failed. An input an
// earlier attempt completed is left as it is.
func keepPartialInput(job *store.CallAuditJob, cdr store.CDR, lines []store.TranscriptLine, spec map[string]any) {
	if len(job.ModelInput) > 0 {
		return
	}
	if input, err := json.Marshal(BuildState(cdr, lines, spec, nil)); err == nil {
		job.ModelInput = input
	}
}

func (s *Service) drainNotices(ctx context.Context) {
	if n, err := s.jobs.FailAbandonedNotices(ctx); err != nil {
		s.log.ErrorContext(ctx, "cannot fail abandoned call-audit notices", "error", err)
		return
	} else if n > 0 {
		s.log.WarnContext(ctx, "failed call-audit notices whose sender disappeared", "notices", n)
	}
	select {
	case s.notices <- struct{}{}:
	default:
		return
	}
	s.group.Add(1)
	go func() {
		defer s.group.Done()
		defer func() { <-s.notices }()
		s.guard("notices", func() {
			for ctx.Err() == nil {
				job, ok, err := s.jobs.ClaimNotice(ctx, time.Now().Add(noticeLeaseFor))
				if err != nil {
					s.log.ErrorContext(ctx, "cannot claim call-audit notice", "error", err)
					return
				}
				if !ok {
					return
				}
				s.deliverNotice(job)
			}
		})
	}()
}

func (s *Service) deliverNotice(job store.CallAuditJob) {
	ctx, cancel := context.WithTimeout(context.Background(), noticeTimeout)
	defer cancel()
	status, reason, next := s.safeSendNotice(ctx, job)
	settle, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	if err := s.jobs.SettleNotice(settle, job, status, reason, next); err != nil && !errors.Is(err, store.ErrCallAuditClaimLost) {
		s.log.Error("cannot record call-audit notice", "callId", job.CallID, "status", status, "error", err)
	}
}

func (s *Service) safeSendNotice(ctx context.Context, job store.CallAuditJob) (status, reason string, next time.Time) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("call-audit notice panicked", "callId", job.CallID, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
			status, reason, next = "FAILED", truncate(fmt.Sprintf("[%s] %v", StagePanic, r)), time.Now()
		}
	}()
	return s.sendNotice(ctx, job)
}

func (s *Service) sendNotice(ctx context.Context, job store.CallAuditJob) (string, string, time.Time) {
	now := time.Now()
	retry := func(err error) (string, string, time.Time) {
		if job.NotifyAttempts < maxNoticeTries {
			return "PENDING", truncate(err.Error()), time.Now().Add(noticeRetryAfter * time.Duration(job.NotifyAttempts))
		}
		return "FAILED", truncate(err.Error()), time.Now()
	}
	settings, err := s.jobs.Settings(ctx)
	if err != nil {
		return retry(err)
	}
	if !settings.IsNotifyEnabled {
		return "DISABLED", "", now
	}
	if s.notify == nil {
		return "FAILED", "DSH notification is not configured", now
	}
	if job.NotifyText == "" {
		return "FAILED", "no call-audit notice was stored", now
	}
	if err := s.notify.Send(ctx, settings, job.NotifyTitle, job.NotifyText); err != nil {
		s.log.Warn("call-audit notice failed", "callId", job.CallID, "attempt", job.NotifyAttempts, "error", err)
		var failure *tasknotify.Failure
		if errors.As(err, &failure) && failure.Retryable && !failure.IsUnknown {
			return retry(err)
		}
		return "FAILED", truncate(err.Error()), time.Now()
	}
	return "SENT", "", time.Now()
}

// hotelName is the name of the flow that answered the call.
func (s *Service) hotelName(ctx context.Context, flowID uuid.UUID) (string, error) {
	summary, err := s.flows.Summary(ctx, flowID)
	if errors.Is(err, store.ErrFlowNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read flow: %w", err)
	}
	return summary.Name, nil
}

func (s *Service) flowSpec(ctx context.Context, callID, flowID uuid.UUID) (uuid.UUID, map[string]any, error) {
	revisionID, err := s.jobs.ReconcileRevision(ctx, callID)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("read pinned flow revision: %w", err)
	}
	if revisionID == nil {
		summary, err := s.flows.Summary(ctx, flowID)
		if err != nil {
			return uuid.Nil, nil, fmt.Errorf("read flow: %w", err)
		}
		if summary.PublishedRevisionID == nil {
			return uuid.Nil, nil, errors.New("flow has no published revision")
		}
		revisionID = summary.PublishedRevisionID
	}
	revision, err := s.flows.Revision(ctx, flowID, *revisionID)
	if err != nil {
		return uuid.Nil, nil, fmt.Errorf("read flow revision: %w", err)
	}
	var spec map[string]any
	if err := json.Unmarshal(revision.Spec, &spec); err != nil {
		return uuid.Nil, nil, fmt.Errorf("decode flow revision: %w", err)
	}
	return *revisionID, spec, nil
}

func (s *Service) callbacks(ctx context.Context, callID uuid.UUID) ([]store.Callback, error) {
	var all []store.Callback
	for offset := 0; ; {
		rows, total, err := s.ledger.ListCallbacks(ctx, "", &callID, 200, offset)
		if err != nil {
			return nil, fmt.Errorf("read callbacks: %w", err)
		}
		all = append(all, rows...)
		if int64(len(all)) >= total || len(rows) == 0 {
			return all, nil
		}
		offset = len(all)
	}
}

func (s *Service) ask(ctx context.Context, key, state string) (json.RawMessage, map[string]any, error) {
	payload, err := json.Marshal(map[string]any{"model": decisionModel, "state": state, "questions": Questions()})
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url, bytes.NewReader(payload))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("decision request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, nil, fmt.Errorf("read decision response: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		detail := []rune(strings.Join(strings.Fields(strings.ToValidUTF8(string(body), "")), " "))
		if len(detail) > 300 {
			detail = detail[:300]
		}
		if len(detail) == 0 {
			return nil, nil, fmt.Errorf("decision response HTTP %d", resp.StatusCode)
		}
		return nil, nil, fmt.Errorf("decision response HTTP %d: %s", resp.StatusCode, string(detail))
	}
	var response map[string]any
	if err := json.Unmarshal(body, &response); err != nil {
		return nil, nil, errors.New("decision response is not a JSON object")
	}
	return body, response, nil
}

func (s *Service) fail(job store.CallAuditJob, cause error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	status := "RETRY"
	next := time.Now().Add(10 * time.Second)
	if job.Attempts >= maxAttempts {
		status = "FAILED"
		next = time.Now()
	}
	reason := truncate(cause.Error())
	err := s.jobs.Fail(ctx, job, status, reason, next)
	if err != nil && !errors.Is(err, store.ErrCallAuditClaimLost) && (len(job.ModelInput) > 0 || len(job.ModelOutput) > 0) {
		// The payloads themselves may be what the database refuses.
		s.log.Warn("cannot record call audit failure with its payloads", "callId", job.CallID, "error", err)
		job.ModelInput, job.ModelOutput = nil, nil
		err = s.jobs.Fail(ctx, job, status, reason, next)
	}
	if err != nil && !errors.Is(err, store.ErrCallAuditClaimLost) {
		s.log.Error("cannot record call audit failure", "callId", job.CallID, "reason", reason, "error", err)
	}
}

// decisionAccount prefers the enabled qwen account on the decision model's
// host and otherwise takes the first enabled qwen account.
func decisionAccount(ctx context.Context, accounts Accounts) (modelconfig.Account, error) {
	rows, err := accounts.ListAccounts(ctx)
	if err != nil {
		return modelconfig.Account{}, fmt.Errorf("list model accounts: %w", err)
	}
	var fallback *modelconfig.Account
	for i, account := range rows {
		if !account.IsEnabled || !strings.EqualFold(account.Provider, provider.NameQwen) {
			continue
		}
		if accountHost(account.Endpoint) == decisionModelHost {
			return account, nil
		}
		if fallback == nil {
			fallback = &rows[i]
		}
	}
	if fallback != nil {
		return *fallback, nil
	}
	return modelconfig.Account{}, errors.New("no enabled qwen account for the decision model")
}

func accountHost(endpoint string) string {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return ""
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

func truncate(text string) string {
	runes := []rune(strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\x00", ""))
	if len(runes) > maxErrorRunes {
		return string(runes[:maxErrorRunes])
	}
	return text
}
