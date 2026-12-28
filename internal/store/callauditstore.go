// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrCallAuditNotFound is returned when no audit row exists for the call.
var ErrCallAuditNotFound = errors.New("call audit not found")

// ErrCallAuditClaimLost is returned when a worker writes after losing its lease.
var ErrCallAuditClaimLost = errors.New("call audit claim lost")

// CallAuditSettings is the single notification configuration row.
type CallAuditSettings struct {
	IsAuditEnabled  bool      `json:"isAuditEnabled"`
	IsNotifyEnabled bool      `json:"isNotifyEnabled"`
	ChannelCode     string    `json:"channelCode"`
	TargetType      string    `json:"targetType"`
	Recipients      []string  `json:"recipients"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// CallAuditJob is one call's audit queue row and its stored result.
type CallAuditJob struct {
	CallID         uuid.UUID
	Status         string
	Attempts       int
	ClaimToken     uuid.UUID
	FlowRevisionID *uuid.UUID
	Model          string
	FromNumber     string
	// FlowName is set only by Get and List.
	FlowName        string
	StartedAtCall   *time.Time
	ModelInput      json.RawMessage
	ModelOutput     json.RawMessage
	Answers         json.RawMessage
	Issues          json.RawMessage
	NextAction      string
	NextActionLabel string
	Priority        string
	Emotion         string
	IsQualityPassed *bool
	DurationMs      *int
	SkipReason      string
	LastError       string
	NotifyStatus    string
	NotifyError     string
	NotifyTitle     string
	NotifyText      string
	// NotifyAttempts and NotifyClaimToken are set only by ClaimNotice.
	NotifyAttempts   int
	NotifyClaimToken uuid.UUID
	CreatedAt        time.Time
	CompletedAt      *time.Time
}

// CallAuditListFilter narrows the audit listing.
type CallAuditListFilter struct {
	From       *time.Time
	To         *time.Time
	CallID     *uuid.UUID
	FlowID     *uuid.UUID
	Status     string
	NextAction string
	// IsActionRequired selects audits with a next action other than NO_ACTION.
	IsActionRequired *bool
	Limit            int
	Offset           int
}

// CallAuditStats is the aggregate shown on the audit page.
type CallAuditStats struct {
	Total           int            `json:"total"`
	Completed       int            `json:"completed"`
	FailedQuality   int            `json:"failedQuality"`
	NotifyAttempted int            `json:"notifyAttempted"`
	NotifySucceeded int            `json:"notifySucceeded"`
	AvgDurationMs   *int           `json:"avgDurationMs,omitempty"`
	Actions         map[string]int `json:"actions"`
	Issues          map[string]int `json:"issues"`
}

// CallAuditStore persists audit jobs, results and notification settings.
type CallAuditStore struct {
	pool *pgxpool.Pool
}

// CallAudits returns the audit store.
func (s *Store) CallAudits() *CallAuditStore {
	return &CallAuditStore{pool: s.Pool}
}

const callAuditColumns = `call_id, status, attempts, claim_token, flow_revision_id, model,
	from_number, started_at_call, model_input, model_output, answers, issues,
	next_action, next_action_label, priority, emotion, is_quality_passed, duration_ms,
	skip_reason, last_error, notify_status, notify_error, notify_title, notify_text, created_at, completed_at`

// callAuditFlowName is the name of the flow that answered the call.
const callAuditFlowName = `coalesce((
	SELECT f.name FROM cdrs c JOIN flows f ON f.id = c.flow_id
	WHERE c.call_id = call_audit_jobs.call_id), '')`

const callAuditReadColumns = callAuditColumns + `, ` + callAuditFlowName

// callAuditTime is when the call started; idx_call_audit_jobs_call_time indexes it.
const callAuditTime = `coalesce(started_at_call, created_at)`

func scanCallAudit(row pgx.Row) (CallAuditJob, error) {
	return scanCallAuditWith(row, false)
}

func scanCallAuditWith(row pgx.Row, hasFlowName bool) (CallAuditJob, error) {
	var job CallAuditJob
	var token *uuid.UUID
	dest := []any{
		&job.CallID, &job.Status, &job.Attempts, &token, &job.FlowRevisionID, &job.Model,
		&job.FromNumber, &job.StartedAtCall, &job.ModelInput, &job.ModelOutput, &job.Answers, &job.Issues,
		&job.NextAction, &job.NextActionLabel, &job.Priority, &job.Emotion, &job.IsQualityPassed, &job.DurationMs,
		&job.SkipReason, &job.LastError, &job.NotifyStatus, &job.NotifyError, &job.NotifyTitle, &job.NotifyText, &job.CreatedAt, &job.CompletedAt,
	}
	if hasFlowName {
		dest = append(dest, &job.FlowName)
	}
	err := row.Scan(dest...)
	if token != nil {
		job.ClaimToken = *token
	}
	return job, err
}

// Settings reads the notification configuration.
func (s *CallAuditStore) Settings(ctx context.Context) (CallAuditSettings, error) {
	var out CallAuditSettings
	err := s.pool.QueryRow(ctx, `
		SELECT is_audit_enabled, is_notify_enabled, channel_code, target_type, recipients, updated_at
		FROM call_audit_settings WHERE id = 1`).Scan(
		&out.IsAuditEnabled, &out.IsNotifyEnabled, &out.ChannelCode, &out.TargetType, &out.Recipients, &out.UpdatedAt)
	if out.Recipients == nil {
		out.Recipients = []string{}
	}
	return out, err
}

// SaveSettings replaces the notification configuration.
func (s *CallAuditStore) SaveSettings(ctx context.Context, in CallAuditSettings) (CallAuditSettings, error) {
	if in.Recipients == nil {
		in.Recipients = []string{}
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE call_audit_settings
		SET is_notify_enabled = $1, channel_code = $2, target_type = $3,
		    recipients = $4, is_audit_enabled = $5, updated_at = now(),
		    audit_since = CASE WHEN $5 AND NOT is_audit_enabled THEN now() ELSE audit_since END
		WHERE id = 1`, in.IsNotifyEnabled, in.ChannelCode, in.TargetType, in.Recipients, in.IsAuditEnabled)
	if err != nil {
		return CallAuditSettings{}, err
	}
	return s.Settings(ctx)
}

// Enqueue records one call for audit. A second enqueue is a no-op.
func (s *CallAuditStore) Enqueue(ctx context.Context, callID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO call_audit_jobs (call_id, started_at_call)
		VALUES ($1, (SELECT started_at FROM cdrs WHERE call_id = $1))
		ON CONFLICT (call_id) DO NOTHING`, callID)
	return err
}

// callAuditDiscoveryLookback bounds the scan over callback_reconcile_jobs,
// which is indexed by created_at only.
const callAuditDiscoveryLookback = 24 * time.Hour

// Discover queues the calls whose reconciliation settled within window and
// after auditing was last switched on.
func (s *CallAuditStore) Discover(ctx context.Context, window time.Duration) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO call_audit_jobs (call_id, started_at_call)
		SELECT r.call_id, c.started_at
		FROM call_audit_settings s
		JOIN callback_reconcile_jobs r
		  ON r.created_at >= now() - make_interval(secs => $2)
		 AND r.status IN ('DONE', 'FAILED')
		 AND r.completed_at >= greatest(s.audit_since, now() - make_interval(secs => $1))
		LEFT JOIN cdrs c ON c.call_id = r.call_id
		WHERE s.id = 1 AND s.is_audit_enabled
		  AND NOT EXISTS (SELECT 1 FROM call_audit_jobs a WHERE a.call_id = r.call_id)
		ON CONFLICT (call_id) DO NOTHING`, window.Seconds(), callAuditDiscoveryLookback.Seconds())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ExpireStale gives up unfinished audits and pending notices older than window.
func (s *CallAuditStore) ExpireStale(ctx context.Context, window time.Duration) (int64, error) {
	jobs, err := s.pool.Exec(ctx, `
		UPDATE call_audit_jobs
		SET status = 'FAILED', worker_id = '', claim_token = NULL, lease_until = NULL,
		    last_error = '[EXPIRED] the audit was not finished in time' ||
		        CASE WHEN last_error = '' THEN '' ELSE '; last error: ' || last_error END,
		    completed_at = now()
		WHERE (status IN ('PENDING', 'RETRY') OR (status = 'RUNNING' AND lease_until <= now()))
		  AND created_at < now() - make_interval(secs => $1)`, window.Seconds())
	if err != nil {
		return 0, err
	}
	notices, err := s.pool.Exec(ctx, `
		UPDATE call_audit_jobs
		SET notify_status = 'FAILED',
		    notify_error = 'the notice was not delivered in time' ||
		        CASE WHEN notify_error = '' THEN '' ELSE '; last error: ' || notify_error END
		WHERE notify_status = 'PENDING'
		  AND completed_at < now() - make_interval(secs => $1)`, window.Seconds())
	if err != nil {
		return jobs.RowsAffected(), err
	}
	return jobs.RowsAffected() + notices.RowsAffected(), nil
}

// SaveInput stores the decision input before the model is asked.
func (s *CallAuditStore) SaveInput(ctx context.Context, job CallAuditJob) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE call_audit_jobs
		SET from_number = $3, started_at_call = coalesce($4, started_at_call),
		    flow_revision_id = $5, model = $6, model_input = $7
		WHERE call_id = $1 AND status = 'RUNNING' AND claim_token = $2`,
		job.CallID, job.ClaimToken, job.FromNumber, job.StartedAtCall,
		job.FlowRevisionID, job.Model, nullableJSON(job.ModelInput))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCallAuditClaimLost
	}
	return nil
}

// FailExhausted marks jobs whose last worker disappeared.
func (s *CallAuditStore) FailExhausted(ctx context.Context, maxAttempts int) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE call_audit_jobs
		SET status = 'FAILED', worker_id = '', claim_token = NULL, lease_until = NULL,
		    last_error = '[INTERRUPTED] the last worker disappeared after the final allowed attempt',
		    completed_at = now()
		WHERE status = 'RUNNING' AND lease_until <= now() AND attempts >= $1`, maxAttempts)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// Claim takes the next due job.
func (s *CallAuditStore) Claim(ctx context.Context, workerID string, leaseUntil time.Time, maxAttempts int) (CallAuditJob, bool, error) {
	token := uuid.Must(uuid.NewV7())
	row := s.pool.QueryRow(ctx, `
		WITH candidate AS (
		    SELECT call_id FROM call_audit_jobs
		    WHERE ((status IN ('PENDING', 'RETRY') AND next_attempt_at <= now())
		        OR (status = 'RUNNING' AND lease_until <= now()))
		      AND attempts < $1
		    ORDER BY next_attempt_at, created_at
		    FOR UPDATE SKIP LOCKED
		    LIMIT 1
		)
		UPDATE call_audit_jobs AS j
		SET status = 'RUNNING', attempts = j.attempts + 1, worker_id = $2,
		    claim_token = $3, started_at = now(), lease_until = $4, last_error = ''
		FROM candidate
		WHERE j.call_id = candidate.call_id
		RETURNING j.call_id, j.status, j.attempts, j.claim_token, j.flow_revision_id, j.model,
		    j.from_number, j.started_at_call, j.model_input, j.model_output, j.answers, j.issues,
		    j.next_action, j.next_action_label, j.priority, j.emotion, j.is_quality_passed, j.duration_ms,
		    j.skip_reason, j.last_error, j.notify_status, j.notify_error, j.notify_title, j.notify_text, j.created_at, j.completed_at`,
		maxAttempts, workerID, token, leaseUntil)
	job, err := scanCallAudit(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return CallAuditJob{}, false, nil
	}
	return job, err == nil, err
}

// Finish stores a completed audit.
func (s *CallAuditStore) Finish(ctx context.Context, job CallAuditJob) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE call_audit_jobs
		SET status = 'DONE', worker_id = '', claim_token = NULL, lease_until = NULL,
		    flow_revision_id = $3, model = $4, from_number = $5, started_at_call = coalesce($6, started_at_call),
		    model_input = $7, model_output = $8, answers = $9, issues = $10,
		    next_action = $11, next_action_label = $12, priority = $13, emotion = $14,
		    is_quality_passed = $15, duration_ms = $16, notify_status = $17, notify_error = $18,
		    notify_title = $19, notify_text = $20,
		    notify_next_at = now(), completed_at = now(), last_error = ''
		WHERE call_id = $1 AND status = 'RUNNING' AND claim_token = $2`,
		job.CallID, job.ClaimToken, job.FlowRevisionID, job.Model, job.FromNumber, job.StartedAtCall,
		nullableJSON(job.ModelInput), nullableJSON(job.ModelOutput), nullableJSON(job.Answers), issuesOrEmpty(job.Issues),
		job.NextAction, job.NextActionLabel, job.Priority, job.Emotion, job.IsQualityPassed, job.DurationMs,
		job.NotifyStatus, job.NotifyError, job.NotifyTitle, job.NotifyText)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCallAuditClaimLost
	}
	return nil
}

// Skip records a call that was not sent to the decision model.
func (s *CallAuditStore) Skip(ctx context.Context, job CallAuditJob, reason string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE call_audit_jobs
		SET status = 'SKIPPED', worker_id = '', claim_token = NULL, lease_until = NULL,
		    from_number = $3, started_at_call = coalesce($4, started_at_call), skip_reason = $5,
		    notify_status = 'SKIPPED', completed_at = now(), last_error = ''
		WHERE call_id = $1 AND status = 'RUNNING' AND claim_token = $2`,
		job.CallID, job.ClaimToken, job.FromNumber, job.StartedAtCall, reason)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCallAuditClaimLost
	}
	return nil
}

// Fail schedules a retry or marks the job failed. Whatever the attempt had
// already read is kept, so a failed audit still names its call and its input.
func (s *CallAuditStore) Fail(ctx context.Context, job CallAuditJob, status, reason string, next time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE call_audit_jobs
		SET status = $3::varchar(16), worker_id = '', claim_token = NULL, lease_until = NULL,
		    last_error = $4, next_attempt_at = $5,
		    from_number = CASE WHEN $6 = '' THEN from_number ELSE $6 END,
		    started_at_call = coalesce($7, started_at_call),
		    flow_revision_id = coalesce($8, flow_revision_id),
		    model = CASE WHEN $9 = '' THEN model ELSE $9 END,
		    model_input = coalesce($10, model_input),
		    model_output = coalesce($11, model_output),
		    completed_at = CASE WHEN $3::varchar(16) = 'FAILED' THEN now() ELSE completed_at END
		WHERE call_id = $1 AND status = 'RUNNING' AND claim_token = $2`,
		job.CallID, job.ClaimToken, status, reason, next,
		job.FromNumber, job.StartedAtCall, job.FlowRevisionID, job.Model, nullableJSON(job.ModelInput),
		nullableJSON(job.ModelOutput))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCallAuditClaimLost
	}
	return nil
}

// FailAbandonedNotices closes notices whose sender disappeared mid-delivery.
// Whether they arrived is unknown, so they are never sent again.
func (s *CallAuditStore) FailAbandonedNotices(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE call_audit_jobs
		SET notify_status = 'FAILED', notify_claim_token = NULL, notify_lease_until = NULL,
		    notify_error = 'notification delivery was interrupted; its outcome is unknown'
		WHERE notify_status = 'SENDING' AND notify_lease_until <= now()`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ClaimNotice takes the next due notice of a stored audit.
func (s *CallAuditStore) ClaimNotice(ctx context.Context, leaseUntil time.Time) (CallAuditJob, bool, error) {
	token := uuid.Must(uuid.NewV7())
	var callID uuid.UUID
	var attempts int
	err := s.pool.QueryRow(ctx, `
		WITH candidate AS (
		    SELECT call_id FROM call_audit_jobs
		    WHERE status = 'DONE' AND notify_status = 'PENDING' AND notify_next_at <= now()
		    ORDER BY notify_next_at, call_id
		    FOR UPDATE SKIP LOCKED
		    LIMIT 1
		)
		UPDATE call_audit_jobs AS j
		SET notify_status = 'SENDING', notify_attempts = j.notify_attempts + 1,
		    notify_claim_token = $1, notify_lease_until = $2
		FROM candidate
		WHERE j.call_id = candidate.call_id
		RETURNING j.call_id, j.notify_attempts`, token, leaseUntil).Scan(&callID, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return CallAuditJob{}, false, nil
	}
	if err != nil {
		return CallAuditJob{}, false, err
	}
	job, err := s.Get(ctx, callID)
	if err != nil {
		return CallAuditJob{}, false, err
	}
	job.NotifyAttempts = attempts
	job.NotifyClaimToken = token
	return job, true, nil
}

// SettleNotice records a delivery outcome, or returns the notice to PENDING
// for another attempt at next.
func (s *CallAuditStore) SettleNotice(ctx context.Context, job CallAuditJob, status, reason string, next time.Time) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE call_audit_jobs
		SET notify_status = $3, notify_error = $4, notify_next_at = $5,
		    notify_claim_token = NULL, notify_lease_until = NULL
		WHERE call_id = $1 AND notify_status = 'SENDING' AND notify_claim_token = $2`,
		job.CallID, job.NotifyClaimToken, status, reason, next)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrCallAuditClaimLost
	}
	return nil
}

// Get returns one audit row.
func (s *CallAuditStore) Get(ctx context.Context, callID uuid.UUID) (CallAuditJob, error) {
	job, err := scanCallAuditWith(s.pool.QueryRow(ctx, `SELECT `+callAuditReadColumns+` FROM call_audit_jobs WHERE call_id = $1`, callID), true)
	if errors.Is(err, pgx.ErrNoRows) {
		return CallAuditJob{}, ErrCallAuditNotFound
	}
	return job, err
}

// ReconcileRevision returns the flow revision pinned by callback reconciliation.
func (s *CallAuditStore) ReconcileRevision(ctx context.Context, callID uuid.UUID) (*uuid.UUID, error) {
	var id *uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT flow_revision_id FROM callback_reconcile_jobs WHERE call_id = $1`, callID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return id, err
}

// List returns audit summaries, newest call first. The model payloads,
// answers, issues and notice content are left to Get.
func (s *CallAuditStore) List(ctx context.Context, filter CallAuditListFilter) ([]CallAuditJob, int, error) {
	if filter.Limit <= 0 || filter.Limit > 200 {
		filter.Limit = 50
	}
	where, args := callAuditWhere(filter)
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM call_audit_jobs `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, filter.Limit, filter.Offset)
	rows, err := s.pool.Query(ctx, `SELECT call_id, status, attempts, from_number, started_at_call,
		next_action, next_action_label, priority, emotion, is_quality_passed, duration_ms,
		skip_reason, last_error, notify_status, notify_error, created_at, completed_at, `+callAuditFlowName+`
		FROM call_audit_jobs `+where+
		fmt.Sprintf(` ORDER BY `+callAuditTime+` DESC, call_id DESC LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []CallAuditJob
	for rows.Next() {
		var job CallAuditJob
		err := rows.Scan(&job.CallID, &job.Status, &job.Attempts, &job.FromNumber, &job.StartedAtCall,
			&job.NextAction, &job.NextActionLabel, &job.Priority, &job.Emotion, &job.IsQualityPassed, &job.DurationMs,
			&job.SkipReason, &job.LastError, &job.NotifyStatus, &job.NotifyError, &job.CreatedAt, &job.CompletedAt,
			&job.FlowName)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, job)
	}
	if out == nil {
		out = []CallAuditJob{}
	}
	return out, total, rows.Err()
}

// Stats aggregates audits in the selected window.
func (s *CallAuditStore) Stats(ctx context.Context, filter CallAuditListFilter) (CallAuditStats, error) {
	where, args := callAuditWhere(filter)
	stats := CallAuditStats{Actions: map[string]int{}, Issues: map[string]int{}}
	var avg *float64
	err := s.pool.QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE status = 'DONE'),
		       count(*) FILTER (WHERE status = 'DONE' AND is_quality_passed = false),
		       count(*) FILTER (WHERE notify_status IN ('SENT', 'FAILED')),
		       count(*) FILTER (WHERE notify_status = 'SENT'),
		       avg(duration_ms) FILTER (WHERE duration_ms IS NOT NULL)
		FROM call_audit_jobs `+where, args...).Scan(
		&stats.Total, &stats.Completed, &stats.FailedQuality, &stats.NotifyAttempted, &stats.NotifySucceeded, &avg)
	if err != nil {
		return CallAuditStats{}, err
	}
	if avg != nil {
		n := int(*avg + 0.5)
		stats.AvgDurationMs = &n
	}
	actionRows, err := s.pool.Query(ctx, `
		SELECT next_action, count(*) FROM call_audit_jobs `+where+`
		  AND next_action <> '' GROUP BY next_action`, args...)
	if err != nil {
		return CallAuditStats{}, err
	}
	defer actionRows.Close()
	for actionRows.Next() {
		var name string
		var n int
		if err := actionRows.Scan(&name, &n); err != nil {
			return CallAuditStats{}, err
		}
		stats.Actions[name] = n
	}
	if err := actionRows.Err(); err != nil {
		return CallAuditStats{}, err
	}
	issueRows, err := s.pool.Query(ctx, `
		SELECT issue->>'errorCode', count(*)
		FROM call_audit_jobs, jsonb_array_elements(issues) AS issue
		`+where+` AND issue->>'errorCode' IS NOT NULL
		GROUP BY 1`, args...)
	if err != nil {
		return CallAuditStats{}, err
	}
	defer issueRows.Close()
	for issueRows.Next() {
		var name string
		var n int
		if err := issueRows.Scan(&name, &n); err != nil {
			return CallAuditStats{}, err
		}
		stats.Issues[name] = n
	}
	return stats, issueRows.Err()
}

func callAuditWhere(filter CallAuditListFilter) (string, []any) {
	where := `WHERE 1=1`
	args := []any{}
	add := func(clause string, value any) {
		args = append(args, value)
		where += fmt.Sprintf(clause, len(args))
	}
	if filter.From != nil {
		add(` AND `+callAuditTime+` >= $%d`, *filter.From)
	}
	if filter.To != nil {
		add(` AND `+callAuditTime+` < $%d`, *filter.To)
	}
	if filter.CallID != nil {
		add(` AND call_id = $%d`, *filter.CallID)
	}
	if filter.FlowID != nil {
		add(` AND EXISTS (SELECT 1 FROM cdrs c WHERE c.call_id = call_audit_jobs.call_id AND c.flow_id = $%d)`, *filter.FlowID)
	}
	if filter.Status != "" {
		add(` AND status = $%d`, filter.Status)
	}
	if filter.NextAction != "" {
		add(` AND next_action = $%d`, filter.NextAction)
	}
	if filter.IsActionRequired != nil {
		add(` AND (next_action NOT IN ('', 'NO_ACTION')) = $%d`, *filter.IsActionRequired)
	}
	return where, args
}

func nullableJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return raw
}

func issuesOrEmpty(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage(`[]`)
	}
	return raw
}
