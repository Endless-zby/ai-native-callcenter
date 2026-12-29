// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/rasonyang/ai-native-callcenter/internal/callchain"
)

const callChainSummaryColumns = `s.call_id, s.started_at, s.answered_at, s.ended_at,
	s.call_type, s.from_number, s.to_number, s.did, s.sip_call_id, s.language,
	s.flow_id, s.queue_id, s.agent_ids, s.primary_agent_id,
	s.status, s.outcome, s.is_finished, s.is_contained, s.missed_reason,
	s.hangup_party, s.hangup_cause, s.hangup_sip_status, s.transfer_attempted, s.human_answered,
	s.human_answered_at, s.queue_joined_at, s.queue_wait_sec, s.bot_sec,
	s.talk_sec, s.total_sec, s.ring_sec,
	s.first_media_at, s.first_media_ms, s.first_caller_speech_at,
	s.caller_speech_level_db, s.caller_noise_floor_db,
	s.opening_audio_at, s.opening_audio_ms,
	s.first_model_response_at, s.first_model_reply_at, s.first_model_reply_ms,
	s.verdict, s.primary_issue_code, s.primary_issue_text,
	s.primary_problem_stage, s.primary_problem_domain, s.primary_user_impact,
	s.primary_confidence, s.primary_evidence,
	s.abnormal_count, s.warn_count, s.error_count, s.highest_severity, s.abnormal_codes, s.abnormal_categories,
	s.has_user_impact, s.has_backoffice_impact, s.slowest_stage, s.slowest_ms,
	s.data_quality, s.event_count, s.has_cdr, s.has_recording`

// CallChainStore owns the call-chain read model. All writes are idempotent:
// the importer can replay a log line or rebuild a call after a restart without
// duplicating its summary or anomalies.
type CallChainStore struct {
	store *Store
}

func (s *Store) CallChain() *CallChainStore {
	return &CallChainStore{store: s}
}

func (s *CallChainStore) IngestEvents(ctx context.Context, events []callchain.Event) error {
	if len(events) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, event := range events {
		attributes, err := jsonObject(event.Attributes)
		if err != nil {
			return fmt.Errorf("encode call chain event attributes: %w", err)
		}
		raw, err := jsonObject(event.Raw)
		if err != nil {
			return fmt.Errorf("encode call chain event raw reference: %w", err)
		}
		batch.Queue(`INSERT INTO call_chain_events
			(call_id, event_key, occurred_at, stage, event_code, source, actor,
			 source_role, target_role, transport, protocol, status, leg, party_id,
			 channel_id, queue_id, agent_id, duration_ms, attributes, raw_ref)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)
			ON CONFLICT (event_key) DO UPDATE SET
				occurred_at = EXCLUDED.occurred_at,
				stage = EXCLUDED.stage,
				event_code = EXCLUDED.event_code,
				source = EXCLUDED.source,
				actor = EXCLUDED.actor,
				source_role = EXCLUDED.source_role,
				target_role = EXCLUDED.target_role,
				transport = EXCLUDED.transport,
				protocol = EXCLUDED.protocol,
				status = EXCLUDED.status,
				leg = EXCLUDED.leg,
				party_id = EXCLUDED.party_id,
				channel_id = EXCLUDED.channel_id,
				queue_id = EXCLUDED.queue_id,
				agent_id = EXCLUDED.agent_id,
				duration_ms = EXCLUDED.duration_ms,
				attributes = EXCLUDED.attributes,
				raw_ref = EXCLUDED.raw_ref`,
			event.CallID, event.Key, event.OccurredAt, event.Stage, event.Code, event.Source,
			event.Actor, event.SourceRole, event.TargetRole, event.Transport, event.Protocol,
			event.Status, event.Leg, event.PartyID, event.ChannelID, event.QueueID, event.AgentID,
			nullableInt(event.DurationMs), attributes, raw)
	}
	results := s.store.Pool.SendBatch(ctx, batch)
	defer results.Close()
	for range events {
		if _, err := results.Exec(); err != nil {
			return err
		}
	}
	return nil
}

// CallerAudioBackfillCandidates lists calls in the lookback window that have
// a readable FS recording and no caller-audio measurement yet. Old recordings
// keep the caller on channel 0, so the importer derives the same metrics the
// live uplink meter logs.
func (s *CallChainStore) CallerAudioBackfillCandidates(ctx context.Context, since time.Time) ([]callchain.CallerAudioCandidate, error) {
	rows, err := s.store.Pool.Query(ctx, `SELECT s.call_id, COALESCE(s.ended_at, s.started_at), r.object_key
		FROM call_chain_summary s
		JOIN LATERAL (
			SELECT object_key FROM recordings rec
			WHERE rec.call_id = s.call_id AND rec.deleted_at IS NULL AND rec.backend = 'FS'
			ORDER BY rec.created_at DESC LIMIT 1
		) r ON true
		WHERE s.started_at >= $1
		  AND (s.flow_id IS NOT NULL OR s.bot_sec > 0)
		  AND s.caller_speech_level_db IS NULL
		  AND s.caller_noise_floor_db IS NULL
		  AND NOT EXISTS (
			SELECT 1 FROM call_chain_events e
			WHERE e.call_id = s.call_id AND e.event_code = 'CALLER_AUDIO_LEVEL'
		  )
		ORDER BY s.started_at`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []callchain.CallerAudioCandidate
	for rows.Next() {
		var candidate callchain.CallerAudioCandidate
		if err := rows.Scan(&candidate.CallID, &candidate.OccurredAt, &candidate.RecordingKey); err != nil {
			return nil, err
		}
		out = append(out, candidate)
	}
	return out, rows.Err()
}

func (s *CallChainStore) LoadEvents(ctx context.Context, callID uuid.UUID) ([]callchain.Event, error) {
	rows, err := s.store.Pool.Query(ctx, `SELECT call_id, event_key, occurred_at, stage,
		event_code, source, actor, source_role, target_role, transport, protocol, status,
		leg, party_id, channel_id, queue_id, agent_id, duration_ms, attributes, raw_ref
		FROM call_chain_events WHERE call_id = $1 ORDER BY occurred_at, id`, callID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []callchain.Event
	for rows.Next() {
		var event callchain.Event
		var attributes, raw []byte
		if err := rows.Scan(&event.CallID, &event.Key, &event.OccurredAt, &event.Stage,
			&event.Code, &event.Source, &event.Actor, &event.SourceRole, &event.TargetRole,
			&event.Transport, &event.Protocol, &event.Status, &event.Leg, &event.PartyID,
			&event.ChannelID, &event.QueueID, &event.AgentID, &event.DurationMs,
			&attributes, &raw); err != nil {
			return nil, err
		}
		event.Attributes = decodeObject(attributes)
		event.Raw = decodeObject(raw)
		events = append(events, event)
	}
	return events, rows.Err()
}

func (s *CallChainStore) SaveResult(ctx context.Context, summary callchain.Summary, anomalies []callchain.Anomaly) error {
	evidence, err := jsonObject(summary.PrimaryEvidence)
	if err != nil {
		return fmt.Errorf("encode call chain evidence: %w", err)
	}
	agentIDs := summary.AgentIDs
	if agentIDs == nil {
		agentIDs = []uuid.UUID{}
	}
	codes := summary.AbnormalCodes
	if codes == nil {
		codes = []string{}
	}
	categories := summary.AbnormalCategories
	if categories == nil {
		categories = []string{}
	}
	tx, err := s.store.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	_, err = tx.Exec(ctx, `INSERT INTO call_chain_summary (
		call_id, started_at, answered_at, ended_at, call_type, from_number, to_number,
		did, sip_call_id, language, flow_id, queue_id, agent_ids, primary_agent_id,
		status, outcome, is_finished, is_contained, missed_reason, hangup_party,
		hangup_cause, hangup_sip_status, transfer_attempted, human_answered, human_answered_at,
		queue_joined_at, queue_wait_sec, bot_sec, talk_sec, total_sec, ring_sec,
		first_media_at, first_media_ms, first_caller_speech_at,
		caller_speech_level_db, caller_noise_floor_db, opening_audio_at,
		opening_audio_ms, first_model_response_at, first_model_reply_at,
		first_model_reply_ms, verdict, primary_issue_code, primary_issue_text,
		primary_problem_stage, primary_problem_domain, primary_user_impact,
		primary_confidence, primary_evidence, abnormal_count, warn_count, error_count, highest_severity,
		abnormal_codes, abnormal_categories, has_user_impact, has_backoffice_impact,
		slowest_stage, slowest_ms, data_quality, event_count, has_cdr, has_recording,
		updated_at)
		VALUES (
		@call_id, @started_at, @answered_at, @ended_at, @call_type, @from_number, @to_number,
		@did, @sip_call_id, @language, @flow_id, @queue_id, @agent_ids, @primary_agent_id,
		@status, @outcome, @is_finished, @is_contained, @missed_reason, @hangup_party,
		@hangup_cause, @hangup_sip_status, @transfer_attempted, @human_answered, @human_answered_at,
		@queue_joined_at, @queue_wait_sec, @bot_sec, @talk_sec, @total_sec, @ring_sec,
		@first_media_at, @first_media_ms, @first_caller_speech_at,
		@caller_speech_level_db, @caller_noise_floor_db, @opening_audio_at,
		@opening_audio_ms, @first_model_response_at, @first_model_reply_at,
		@first_model_reply_ms, @verdict, @primary_issue_code, @primary_issue_text,
		@primary_problem_stage, @primary_problem_domain, @primary_user_impact,
		@primary_confidence, @primary_evidence, @abnormal_count, @warn_count, @error_count, @highest_severity,
		@abnormal_codes, @abnormal_categories, @has_user_impact, @has_backoffice_impact,
		@slowest_stage, @slowest_ms, @data_quality, @event_count, @has_cdr, @has_recording,
		now())
		ON CONFLICT (call_id) DO UPDATE SET
		started_at = EXCLUDED.started_at, answered_at = EXCLUDED.answered_at,
		ended_at = EXCLUDED.ended_at, call_type = EXCLUDED.call_type,
		from_number = EXCLUDED.from_number, to_number = EXCLUDED.to_number,
		did = EXCLUDED.did, sip_call_id = EXCLUDED.sip_call_id, language = EXCLUDED.language,
		flow_id = EXCLUDED.flow_id, queue_id = EXCLUDED.queue_id, agent_ids = EXCLUDED.agent_ids,
		primary_agent_id = EXCLUDED.primary_agent_id, status = EXCLUDED.status,
		outcome = EXCLUDED.outcome, is_finished = EXCLUDED.is_finished,
		is_contained = EXCLUDED.is_contained, missed_reason = EXCLUDED.missed_reason,
		hangup_party = EXCLUDED.hangup_party, hangup_cause = EXCLUDED.hangup_cause,
		hangup_sip_status = EXCLUDED.hangup_sip_status,
		transfer_attempted = EXCLUDED.transfer_attempted, human_answered = EXCLUDED.human_answered,
		human_answered_at = EXCLUDED.human_answered_at, queue_joined_at = EXCLUDED.queue_joined_at,
		queue_wait_sec = EXCLUDED.queue_wait_sec, bot_sec = EXCLUDED.bot_sec,
		talk_sec = EXCLUDED.talk_sec, total_sec = EXCLUDED.total_sec, ring_sec = EXCLUDED.ring_sec,
		first_media_at = EXCLUDED.first_media_at, first_media_ms = EXCLUDED.first_media_ms,
		first_caller_speech_at = EXCLUDED.first_caller_speech_at,
		caller_speech_level_db = EXCLUDED.caller_speech_level_db,
		caller_noise_floor_db = EXCLUDED.caller_noise_floor_db,
		opening_audio_at = EXCLUDED.opening_audio_at, opening_audio_ms = EXCLUDED.opening_audio_ms,
		first_model_response_at = EXCLUDED.first_model_response_at,
		first_model_reply_at = EXCLUDED.first_model_reply_at,
		first_model_reply_ms = EXCLUDED.first_model_reply_ms, verdict = EXCLUDED.verdict,
		primary_issue_code = EXCLUDED.primary_issue_code,
		primary_issue_text = EXCLUDED.primary_issue_text,
		primary_problem_stage = EXCLUDED.primary_problem_stage,
		primary_problem_domain = EXCLUDED.primary_problem_domain,
		primary_user_impact = EXCLUDED.primary_user_impact,
		primary_confidence = EXCLUDED.primary_confidence,
		primary_evidence = EXCLUDED.primary_evidence,
		abnormal_count = EXCLUDED.abnormal_count, warn_count = EXCLUDED.warn_count,
		error_count = EXCLUDED.error_count, highest_severity = EXCLUDED.highest_severity,
		abnormal_codes = EXCLUDED.abnormal_codes, abnormal_categories = EXCLUDED.abnormal_categories,
		has_user_impact = EXCLUDED.has_user_impact,
		has_backoffice_impact = EXCLUDED.has_backoffice_impact,
		slowest_stage = EXCLUDED.slowest_stage, slowest_ms = EXCLUDED.slowest_ms,
		data_quality = EXCLUDED.data_quality, event_count = EXCLUDED.event_count,
		has_cdr = EXCLUDED.has_cdr, has_recording = EXCLUDED.has_recording, updated_at = now()`,
		pgx.NamedArgs{
			"call_id": summary.CallID, "started_at": summary.StartedAt, "answered_at": summary.AnsweredAt,
			"ended_at": summary.EndedAt, "call_type": summary.CallType, "from_number": summary.FromNumber,
			"to_number": summary.ToNumber, "did": summary.DID, "sip_call_id": summary.SIPCallID,
			"language": summary.Language, "flow_id": summary.FlowID, "queue_id": summary.QueueID,
			"agent_ids": agentIDs, "primary_agent_id": summary.PrimaryAgentID, "status": summary.Status,
			"outcome": summary.Outcome, "is_finished": summary.IsFinished, "is_contained": summary.IsContained,
			"missed_reason": summary.MissedReason, "hangup_party": summary.HangupParty,
			"hangup_cause": summary.HangupCause, "hangup_sip_status": summary.HangupSIPStatus,
			"transfer_attempted": summary.TransferAttempted,
			"human_answered":     summary.HumanAnswered, "human_answered_at": summary.HumanAnsweredAt,
			"queue_joined_at": summary.QueueJoinedAt, "queue_wait_sec": summary.QueueWaitSec,
			"bot_sec": summary.BotSec, "talk_sec": summary.TalkSec, "total_sec": summary.TotalSec,
			"ring_sec": summary.RingSec, "first_media_at": summary.FirstMediaAt,
			"first_media_ms": summary.FirstMediaMs, "first_caller_speech_at": summary.FirstCallerSpeechAt,
			"caller_speech_level_db": summary.CallerSpeechLevelDb,
			"caller_noise_floor_db":  summary.CallerNoiseFloorDb,
			"opening_audio_at":       summary.OpeningAudioAt, "opening_audio_ms": summary.OpeningAudioMs,
			"first_model_response_at": summary.FirstModelResponseAt, "first_model_reply_at": summary.FirstModelReplyAt,
			"first_model_reply_ms": summary.FirstModelReplyMs, "verdict": summary.Verdict,
			"primary_issue_code": summary.PrimaryIssueCode, "primary_issue_text": summary.PrimaryIssueText,
			"primary_problem_stage":  summary.PrimaryProblemStage,
			"primary_problem_domain": summary.PrimaryProblemDomain,
			"primary_user_impact":    summary.PrimaryUserImpact,
			"primary_confidence":     summary.PrimaryConfidence, "primary_evidence": evidence,
			"abnormal_count": summary.AbnormalCount, "warn_count": summary.WarnCount,
			"error_count": summary.ErrorCount, "highest_severity": summary.HighestSeverity,
			"abnormal_codes": codes, "abnormal_categories": categories,
			"has_user_impact": summary.HasUserImpact, "has_backoffice_impact": summary.HasBackofficeImpact,
			"slowest_stage": summary.SlowestStage, "slowest_ms": summary.SlowestMs,
			"data_quality": summary.DataQuality, "event_count": summary.EventCount,
			"has_cdr": summary.HasCDR, "has_recording": summary.HasRecording,
		})
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM call_chain_anomalies WHERE call_id = $1`, summary.CallID); err != nil {
		return err
	}
	for _, anomaly := range anomalies {
		evidence, err := jsonObject(anomaly.Evidence)
		if err != nil {
			return fmt.Errorf("encode call chain anomaly evidence: %w", err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO call_chain_anomalies
			(call_id, code, category, stage, source, severity, user_impact, occurred_at,
			 title, summary, evidence, rule_version)
			VALUES (@call_id, @code, @category, @stage, @source, @severity, @user_impact,
			 @occurred_at, @title, @summary, @evidence, @rule_version)`,
			pgx.NamedArgs{
				"call_id": anomaly.CallID, "code": anomaly.Code, "category": anomaly.Category,
				"stage": anomaly.Stage, "source": anomaly.Source, "severity": anomaly.Severity,
				"user_impact": anomaly.UserImpact, "occurred_at": anomaly.OccurredAt,
				"title": anomaly.Title, "summary": anomaly.Summary, "evidence": evidence,
				"rule_version": anomaly.RuleVersion,
			}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *CallChainStore) GetState(ctx context.Context, key string) (string, bool, error) {
	var value string
	err := s.store.Pool.QueryRow(ctx, `SELECT value FROM call_chain_ingest_state WHERE key = $1`, key).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

func (s *CallChainStore) SetState(ctx context.Context, key, value string) error {
	_, err := s.store.Pool.Exec(ctx, `INSERT INTO call_chain_ingest_state (key, value, updated_at)
		VALUES ($1, $2, now()) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = now()`,
		key, value)
	return err
}

func (s *CallChainStore) CallChainCDR(ctx context.Context, callID uuid.UUID) (callchain.CDR, bool, error) {
	cdr, err := s.store.Ledger().GetCDR(ctx, callID)
	if errors.Is(err, pgx.ErrNoRows) {
		return callchain.CDR{}, false, nil
	}
	if err != nil {
		return callchain.CDR{}, false, err
	}
	return callChainCDR(cdr), true, nil
}

func (s *CallChainStore) CallChainCDRIDsSince(ctx context.Context, from, to time.Time) ([]uuid.UUID, error) {
	rows, err := s.store.Pool.Query(ctx, `SELECT call_id FROM cdrs
		WHERE ended_at > $1 AND ended_at <= $2 ORDER BY ended_at`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *CallChainStore) CallChainQueueEvents(ctx context.Context, callID uuid.UUID) ([]callchain.QueueEvent, error) {
	events, err := s.store.Ledger().QueueEventsByCall(ctx, callID)
	if err != nil {
		return nil, err
	}
	out := make([]callchain.QueueEvent, 0, len(events))
	for _, event := range events {
		out = append(out, callchain.QueueEvent{
			OccurredAt: event.OccurredAt, QueueID: event.QueueID, Event: event.Event,
			AgentID: event.AgentID, WaitMs: event.WaitMs,
		})
	}
	return out, nil
}

func callChainCDR(cdr CDR) callchain.CDR {
	return callchain.CDR{
		CallID: cdr.CallID, StartedAt: cdr.StartedAt, AnsweredAt: cdr.AnsweredAt,
		EndedAt: cdr.EndedAt, CallType: cdr.CallType, Language: cdr.Language,
		FromNumber: cdr.FromNumber, ToNumber: cdr.ToNumber, DID: cdr.DID,
		FlowID: cdr.FlowID, QueueID: cdr.QueueID, AgentIDs: cdr.AgentIDs,
		PrimaryAgentID: cdr.PrimaryAgentID, RingSec: cdr.RingSec, BotSec: cdr.BotSec,
		QueueWaitSec: cdr.QueueWaitSec, TalkSec: cdr.TalkSec, TotalSec: cdr.TotalSec,
		Status: cdr.Status, HangupCause: cdr.HangupCause, MissedReason: cdr.MissedReason,
		IsContained: cdr.IsContained, HasRecording: cdr.HasRecording,
	}
}

func (s *CallChainStore) ListSummaries(ctx context.Context, filter callchain.Filter) ([]callchain.Summary, int64, error) {
	where, args := summaryWhere(filter)
	var total int64
	if err := s.store.Pool.QueryRow(ctx, `SELECT count(*) FROM call_chain_summary s`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	rows, err := s.store.Pool.Query(ctx, `SELECT `+callChainSummaryColumns+
		` FROM call_chain_summary s`+where+fmt.Sprintf(
		` ORDER BY s.started_at DESC NULLS LAST, s.call_id DESC LIMIT $%d OFFSET $%d`,
		len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []callchain.Summary
	for rows.Next() {
		summary, err := scanCallChainSummary(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, summary)
	}
	return out, total, rows.Err()
}

func (s *CallChainStore) GetSummary(ctx context.Context, callID uuid.UUID) (callchain.Summary, error) {
	summary, err := scanCallChainSummary(s.store.Pool.QueryRow(ctx,
		`SELECT `+callChainSummaryColumns+` FROM call_chain_summary s WHERE s.call_id = $1`, callID))
	if errors.Is(err, pgx.ErrNoRows) {
		return callchain.Summary{}, callchain.ErrNotFound
	}
	return summary, err
}

func (s *CallChainStore) ListAnomalies(ctx context.Context, callID uuid.UUID) ([]callchain.Anomaly, error) {
	rows, err := s.store.Pool.Query(ctx, `SELECT call_id, code, category, stage, source,
		severity, user_impact, occurred_at, title, summary, evidence, rule_version
		FROM call_chain_anomalies WHERE call_id = $1 ORDER BY occurred_at, id`, callID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []callchain.Anomaly
	for rows.Next() {
		var anomaly callchain.Anomaly
		var evidence []byte
		if err := rows.Scan(&anomaly.CallID, &anomaly.Code, &anomaly.Category, &anomaly.Stage,
			&anomaly.Source, &anomaly.Severity, &anomaly.UserImpact, &anomaly.OccurredAt,
			&anomaly.Title, &anomaly.Summary, &evidence, &anomaly.RuleVersion); err != nil {
			return nil, err
		}
		anomaly.Evidence = decodeObject(evidence)
		out = append(out, anomaly)
	}
	return out, rows.Err()
}

func (s *CallChainStore) Stats(ctx context.Context, filter callchain.Filter) (callchain.Stats, error) {
	where, args := summaryWhere(filter)
	stats := callchain.Stats{
		Verdicts: map[string]int{}, Outcomes: map[string]int{}, HangupParties: map[string]int{},
		PrimaryIssues: map[string]int{}, AnomalyCategories: map[string]int{}, AnomalyCodes: map[string]int{},
		Severities: map[string]int{}, Callers: map[string]int{}, Callees: map[string]int{},
	}
	var total int64
	if err := s.store.Pool.QueryRow(ctx, `SELECT count(*),
		avg(first_media_ms)::float8,
		percentile_cont(0.95) WITHIN GROUP (ORDER BY first_media_ms)::float8,
		avg(first_model_reply_ms)::float8,
		percentile_cont(0.95) WITHIN GROUP (ORDER BY first_model_reply_ms)::float8,
		avg(bot_sec)::float8, avg(talk_sec)::float8,
		avg(queue_wait_sec)::float8,
		percentile_cont(0.95) WITHIN GROUP (ORDER BY queue_wait_sec)::float8,
		avg(total_sec)::float8
		FROM call_chain_summary s`+where, args...).Scan(
		&total, &stats.AvgFirstMediaMs, &stats.P95FirstMediaMs,
		&stats.AvgFirstModelMs, &stats.P95FirstModelMs,
		&stats.AvgBotSec, &stats.AvgTalkSec, &stats.AvgQueueWaitSec, &stats.P95QueueWaitSec,
		&stats.AvgTotalSec); err != nil {
		return stats, err
	}
	stats.Total = int(total)
	if err := s.groupSummaries(ctx, where, args, "verdict", stats.Verdicts); err != nil {
		return stats, err
	}
	if err := s.groupSummaries(ctx, where, args, "outcome", stats.Outcomes); err != nil {
		return stats, err
	}
	if err := s.groupSummaries(ctx, where, args, "hangup_party", stats.HangupParties); err != nil {
		return stats, err
	}
	if err := s.groupSummaries(ctx, where, args, "primary_issue_code", stats.PrimaryIssues); err != nil {
		return stats, err
	}
	if err := s.groupAnomalies(ctx, where, args, "a.category", stats.AnomalyCategories); err != nil {
		return stats, err
	}
	if err := s.groupAnomalies(ctx, where, args, "a.code", stats.AnomalyCodes); err != nil {
		return stats, err
	}
	if err := s.groupAnomalies(ctx, where, args, "a.severity", stats.Severities); err != nil {
		return stats, err
	}
	if err := s.store.Pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE s.error_count > 0 AND s.verdict <> 'BACKOFFICE_ONLY'),
		count(*) FILTER (WHERE s.warn_count > 0 AND s.error_count = 0 AND s.verdict <> 'BACKOFFICE_ONLY')
		FROM call_chain_summary s`+where, args...).Scan(&stats.ErrorCalls, &stats.WarnCalls); err != nil {
		return stats, err
	}
	if err := s.topNumbers(ctx, where, args, "from_number", stats.Callers, 50); err != nil {
		return stats, err
	}
	if err := s.topNumbers(ctx, where, args, "to_number", stats.Callees, 50); err != nil {
		return stats, err
	}
	return stats, nil
}

// topNumbers returns the busiest exact numbers for a summary column (caller
// or callee) so the dashboard can offer them as filters without loading every
// page. Selected values outside this list are merged by the UI.
func (s *CallChainStore) topNumbers(ctx context.Context, where string, args []any, column string, into map[string]int, limit int) error {
	if strings.TrimSpace(where) == "" {
		where = " WHERE s." + column + " <> ''"
	} else {
		where += " AND s." + column + " <> ''"
	}
	rows, err := s.store.Pool.Query(ctx, `SELECT s.`+column+`, count(*) FROM call_chain_summary s`+
		where+` GROUP BY s.`+column+` ORDER BY count(*) DESC, s.`+column+` LIMIT `+fmt.Sprintf("%d", limit), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var count int64
		if err := rows.Scan(&key, &count); err != nil {
			return err
		}
		into[key] = int(count)
	}
	return rows.Err()
}

func (s *CallChainStore) groupSummaries(ctx context.Context, where string, args []any, column string, into map[string]int) error {
	if strings.TrimSpace(where) == "" {
		where = " WHERE s." + column + " <> ''"
	} else {
		where += " AND s." + column + " <> ''"
	}
	rows, err := s.store.Pool.Query(ctx, `SELECT s.`+column+`, count(*) FROM call_chain_summary s`+
		where+` GROUP BY s.`+column, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var count int64
		if err := rows.Scan(&key, &count); err != nil {
			return err
		}
		into[key] = int(count)
	}
	return rows.Err()
}

func (s *CallChainStore) groupAnomalies(ctx context.Context, where string, args []any, column string, into map[string]int) error {
	joinWhere := where
	if strings.TrimSpace(joinWhere) == "" {
		joinWhere = " WHERE true"
	} else {
		joinWhere = joinWhere + " AND true"
	}
	rows, err := s.store.Pool.Query(ctx, `SELECT `+column+`, count(*)
		FROM call_chain_anomalies a JOIN call_chain_summary s ON s.call_id = a.call_id`+
		joinWhere+` GROUP BY `+column, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var count int64
		if err := rows.Scan(&key, &count); err != nil {
			return err
		}
		into[key] = int(count)
	}
	return rows.Err()
}

func summaryWhere(filter callchain.Filter) (string, []any) {
	var where []string
	var args []any
	next := func(value any) string {
		args = append(args, value)
		return fmt.Sprintf("$%d", len(args))
	}
	add := func(condition string) { where = append(where, condition) }
	// A call ID identifies one call on its own: ignore the window and every
	// other filter so a lookup still finds a call outside the current view.
	if filter.CallID != nil {
		return " WHERE s.call_id = " + next(*filter.CallID), args
	}
	if filter.From != nil {
		add("s.started_at >= " + next(*filter.From))
	}
	if filter.To != nil {
		add("s.started_at <= " + next(*filter.To))
	}
	if filter.SIPCallID != "" {
		add("s.sip_call_id = " + next(filter.SIPCallID))
	}
	if filter.Number != "" {
		value := next(filter.Number)
		add(fmt.Sprintf("(strpos(lower(s.from_number), lower(%s)) > 0 OR strpos(lower(s.to_number), lower(%s)) > 0)", value, value))
	}
	if filter.Caller != "" {
		add("s.from_number = " + next(filter.Caller))
	}
	if filter.Callee != "" {
		add("s.to_number = " + next(filter.Callee))
	}
	if len(filter.Callers) > 0 {
		add("s.from_number = ANY(" + next(filter.Callers) + ")")
	}
	if len(filter.Callees) > 0 {
		add("s.to_number = ANY(" + next(filter.Callees) + ")")
	}
	if filter.DID != "" {
		add("s.did = " + next(filter.DID))
	}
	if filter.QueueID != nil {
		add("s.queue_id = " + next(*filter.QueueID))
	}
	if filter.AgentID != nil {
		first := next(*filter.AgentID)
		second := next(*filter.AgentID)
		add(fmt.Sprintf("(s.primary_agent_id = %s OR %s = ANY(s.agent_ids))", first, second))
	}
	if filter.CallType != "" {
		add("s.call_type = " + next(filter.CallType))
	}
	if filter.Status != "" {
		add("s.status = " + next(filter.Status))
	}
	if filter.Outcome != "" {
		add("s.outcome = " + next(filter.Outcome))
	}
	if filter.Verdict != "" {
		add("s.verdict = " + next(filter.Verdict))
	}
	if filter.HangupParty != "" {
		add("s.hangup_party = " + next(filter.HangupParty))
	}
	if len(filter.PrimaryIssueCodes) > 0 {
		primary := next(filter.PrimaryIssueCodes)
		anyAnomaly := next(filter.PrimaryIssueCodes)
		add(fmt.Sprintf("(s.primary_issue_code = ANY(%s) OR EXISTS (SELECT 1 FROM call_chain_anomalies a WHERE a.call_id = s.call_id AND a.code = ANY(%s)))", primary, anyAnomaly))
	}
	if filter.AnomalyCode != "" {
		add("EXISTS (SELECT 1 FROM call_chain_anomalies a WHERE a.call_id = s.call_id AND a.code = " + next(filter.AnomalyCode) + ")")
	}
	if filter.AnomalyCategory != "" {
		add("EXISTS (SELECT 1 FROM call_chain_anomalies a WHERE a.call_id = s.call_id AND a.category = " + next(filter.AnomalyCategory) + ")")
	}
	if filter.Severity != "" {
		add("s.highest_severity = " + next(filter.Severity))
	}
	if filter.IsTransferred != nil {
		add("s.transfer_attempted = " + next(*filter.IsTransferred))
	}
	if filter.IsHumanAnswered != nil {
		add("s.human_answered = " + next(*filter.IsHumanAnswered))
	}
	if filter.HasUserImpact != nil {
		add("s.has_user_impact = " + next(*filter.HasUserImpact))
	}
	if filter.HasBackofficeImpact != nil {
		add("s.has_backoffice_impact = " + next(*filter.HasBackofficeImpact))
	}
	if filter.HasError != nil {
		add("(s.error_count > 0 AND s.verdict <> 'BACKOFFICE_ONLY') = " + next(*filter.HasError))
	}
	if filter.HasWarningOnly != nil {
		add("(s.warn_count > 0 AND s.error_count = 0 AND s.verdict <> 'BACKOFFICE_ONLY') = " + next(*filter.HasWarningOnly))
	}
	if filter.MinFirstMediaMs != nil {
		add("s.first_media_ms >= " + next(*filter.MinFirstMediaMs))
	}
	if filter.MinFirstModelMs != nil {
		add("s.first_model_reply_ms >= " + next(*filter.MinFirstModelMs))
	}
	if filter.MinQueueWaitSec != nil {
		add("s.queue_wait_sec >= " + next(*filter.MinQueueWaitSec))
	}
	if len(where) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(where, " AND "), args
}

func scanCallChainSummary(row interface{ Scan(dest ...any) error }) (callchain.Summary, error) {
	var summary callchain.Summary
	var started, answered, ended, humanAnsweredAt, queueJoinedAt *time.Time
	var firstMediaAt, firstCallerSpeechAt, openingAudioAt, firstModelResponseAt, firstModelReplyAt *time.Time
	var firstMediaMs, openingAudioMs, firstModelReplyMs *int
	var callerSpeechLevelDb, callerNoiseFloorDb *float64
	var flowID, queueID, primaryAgentID *uuid.UUID
	var agentIDs []uuid.UUID
	var evidence []byte
	var codes, categories []string
	err := row.Scan(
		&summary.CallID, &started, &answered, &ended,
		&summary.CallType, &summary.FromNumber, &summary.ToNumber, &summary.DID,
		&summary.SIPCallID, &summary.Language, &flowID, &queueID, &agentIDs,
		&primaryAgentID, &summary.Status, &summary.Outcome, &summary.IsFinished,
		&summary.IsContained, &summary.MissedReason, &summary.HangupParty,
		&summary.HangupCause, &summary.HangupSIPStatus, &summary.TransferAttempted, &summary.HumanAnswered,
		&humanAnsweredAt, &queueJoinedAt, &summary.QueueWaitSec, &summary.BotSec,
		&summary.TalkSec, &summary.TotalSec, &summary.RingSec,
		&firstMediaAt, &firstMediaMs, &firstCallerSpeechAt, &callerSpeechLevelDb,
		&callerNoiseFloorDb, &openingAudioAt,
		&openingAudioMs, &firstModelResponseAt, &firstModelReplyAt,
		&firstModelReplyMs, &summary.Verdict, &summary.PrimaryIssueCode,
		&summary.PrimaryIssueText, &summary.PrimaryProblemStage,
		&summary.PrimaryProblemDomain, &summary.PrimaryUserImpact,
		&summary.PrimaryConfidence, &evidence, &summary.AbnormalCount,
		&summary.WarnCount, &summary.ErrorCount,
		&summary.HighestSeverity, &codes, &categories, &summary.HasUserImpact,
		&summary.HasBackofficeImpact, &summary.SlowestStage, &summary.SlowestMs,
		&summary.DataQuality, &summary.EventCount, &summary.HasCDR, &summary.HasRecording)
	if err != nil {
		return summary, err
	}
	summary.StartedAt, summary.AnsweredAt, summary.EndedAt = started, answered, ended
	summary.HumanAnsweredAt, summary.QueueJoinedAt = humanAnsweredAt, queueJoinedAt
	summary.FirstMediaAt, summary.FirstMediaMs = firstMediaAt, firstMediaMs
	summary.FirstCallerSpeechAt, summary.OpeningAudioAt = firstCallerSpeechAt, openingAudioAt
	summary.CallerSpeechLevelDb, summary.CallerNoiseFloorDb = callerSpeechLevelDb, callerNoiseFloorDb
	summary.OpeningAudioMs, summary.FirstModelResponseAt = openingAudioMs, firstModelResponseAt
	summary.FirstModelReplyAt, summary.FirstModelReplyMs = firstModelReplyAt, firstModelReplyMs
	summary.FlowID, summary.QueueID, summary.AgentIDs, summary.PrimaryAgentID = flowID, queueID, agentIDs, primaryAgentID
	summary.PrimaryEvidence = decodeObject(evidence)
	summary.AbnormalCodes, summary.AbnormalCategories = codes, categories
	return summary, nil
}

func jsonObject(value map[string]any) ([]byte, error) {
	if value == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(value)
}

func decodeObject(value []byte) map[string]any {
	if len(value) == 0 {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(value, &out); err != nil || out == nil {
		return map[string]any{}
	}
	return out
}

func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}
