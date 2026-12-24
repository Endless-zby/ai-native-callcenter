-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
CREATE TABLE call_chain_events (
    id              bigserial PRIMARY KEY,
    call_id         uuid NOT NULL,
    event_key       text NOT NULL UNIQUE,
    occurred_at     timestamptz NOT NULL,
    ingested_at     timestamptz NOT NULL DEFAULT now(),
    stage           text NOT NULL,
    event_code      text NOT NULL,
    source          text NOT NULL,
    actor           text NOT NULL DEFAULT '',
    source_role     text NOT NULL DEFAULT '',
    target_role     text NOT NULL DEFAULT '',
    transport       text NOT NULL DEFAULT '',
    protocol        text NOT NULL DEFAULT '',
    status          text NOT NULL DEFAULT '',
    leg             text NOT NULL DEFAULT '',
    party_id        text NOT NULL DEFAULT '',
    channel_id      text NOT NULL DEFAULT '',
    queue_id        uuid,
    agent_id        uuid,
    duration_ms     bigint,
    attributes      jsonb NOT NULL DEFAULT '{}'::jsonb,
    raw_ref         jsonb NOT NULL DEFAULT '{}'::jsonb
);

CREATE INDEX idx_call_chain_events_call_time
    ON call_chain_events (call_id, occurred_at, id);
CREATE INDEX idx_call_chain_events_code_time
    ON call_chain_events (event_code, occurred_at);
CREATE INDEX idx_call_chain_events_occurred
    ON call_chain_events (occurred_at);

CREATE TABLE call_chain_summary (
    call_id                     uuid PRIMARY KEY,
    started_at                  timestamptz,
    answered_at                 timestamptz,
    ended_at                    timestamptz,
    call_type                   text NOT NULL DEFAULT '',
    from_number                 text NOT NULL DEFAULT '',
    to_number                   text NOT NULL DEFAULT '',
    did                         text NOT NULL DEFAULT '',
    sip_call_id                 text NOT NULL DEFAULT '',
    language                    text NOT NULL DEFAULT '',
    flow_id                     uuid,
    queue_id                    uuid,
    agent_ids                   uuid[] NOT NULL DEFAULT '{}',
    primary_agent_id            uuid,
    status                      text NOT NULL DEFAULT '',
    outcome                     text NOT NULL DEFAULT 'OTHER',
    is_finished                 boolean NOT NULL DEFAULT false,
    is_contained                boolean NOT NULL DEFAULT false,
    missed_reason               text NOT NULL DEFAULT '',
    hangup_party                text NOT NULL DEFAULT '',
    hangup_cause                text NOT NULL DEFAULT '',
    transfer_attempted          boolean NOT NULL DEFAULT false,
    human_answered              boolean NOT NULL DEFAULT false,
    human_answered_at           timestamptz,
    queue_joined_at             timestamptz,
    queue_wait_sec              integer NOT NULL DEFAULT 0,
    bot_sec                     integer NOT NULL DEFAULT 0,
    talk_sec                    integer NOT NULL DEFAULT 0,
    total_sec                   integer NOT NULL DEFAULT 0,
    ring_sec                    integer NOT NULL DEFAULT 0,
    first_media_at              timestamptz,
    first_media_ms              integer,
    first_caller_speech_at      timestamptz,
    opening_audio_at            timestamptz,
    opening_audio_ms            integer,
    first_model_response_at     timestamptz,
    first_model_reply_at        timestamptz,
    first_model_reply_ms        integer,
    verdict                     text NOT NULL DEFAULT 'UNKNOWN',
    primary_issue_code          text NOT NULL DEFAULT '',
    primary_issue_text          text NOT NULL DEFAULT '',
    primary_problem_stage       text NOT NULL DEFAULT '',
    primary_problem_domain      text NOT NULL DEFAULT '',
    primary_user_impact         text NOT NULL DEFAULT '',
    primary_confidence          text NOT NULL DEFAULT '',
    primary_evidence            jsonb NOT NULL DEFAULT '{}'::jsonb,
    abnormal_count              integer NOT NULL DEFAULT 0,
    highest_severity            text NOT NULL DEFAULT '',
    abnormal_codes              text[] NOT NULL DEFAULT '{}',
    abnormal_categories         text[] NOT NULL DEFAULT '{}',
    has_user_impact             boolean NOT NULL DEFAULT false,
    has_backoffice_impact       boolean NOT NULL DEFAULT false,
    slowest_stage               text NOT NULL DEFAULT '',
    slowest_ms                  integer NOT NULL DEFAULT 0,
    data_quality                text NOT NULL DEFAULT '',
    event_count                 integer NOT NULL DEFAULT 0,
    has_cdr                     boolean NOT NULL DEFAULT false,
    has_recording               boolean NOT NULL DEFAULT false,
    updated_at                  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_call_chain_summary_started
    ON call_chain_summary (started_at DESC);
CREATE INDEX idx_call_chain_summary_caller
    ON call_chain_summary (from_number);
CREATE INDEX idx_call_chain_summary_callee
    ON call_chain_summary (to_number);
CREATE INDEX idx_call_chain_summary_verdict
    ON call_chain_summary (verdict, started_at DESC);
CREATE INDEX idx_call_chain_summary_primary_issue
    ON call_chain_summary (primary_issue_code, started_at DESC);
CREATE INDEX idx_call_chain_summary_hangup_party
    ON call_chain_summary (hangup_party, started_at DESC);
CREATE INDEX idx_call_chain_summary_queue
    ON call_chain_summary (queue_id, started_at DESC);
CREATE INDEX idx_call_chain_summary_agent
    ON call_chain_summary (primary_agent_id, started_at DESC);
CREATE INDEX idx_call_chain_summary_abnormal_codes
    ON call_chain_summary USING GIN (abnormal_codes);

CREATE TABLE call_chain_anomalies (
    id              bigserial PRIMARY KEY,
    call_id         uuid NOT NULL REFERENCES call_chain_summary (call_id) ON DELETE CASCADE,
    code            text NOT NULL,
    category        text NOT NULL,
    stage           text NOT NULL,
    source          text NOT NULL,
    severity        text NOT NULL,
    user_impact     text NOT NULL,
    occurred_at     timestamptz NOT NULL,
    title           text NOT NULL,
    summary         text NOT NULL,
    evidence        jsonb NOT NULL DEFAULT '{}'::jsonb,
    rule_version    text NOT NULL DEFAULT ''
);

CREATE INDEX idx_call_chain_anomalies_call
    ON call_chain_anomalies (call_id, occurred_at, id);
CREATE INDEX idx_call_chain_anomalies_code
    ON call_chain_anomalies (code, occurred_at DESC);
CREATE INDEX idx_call_chain_anomalies_category
    ON call_chain_anomalies (category, severity, occurred_at DESC);

CREATE TABLE call_chain_ingest_state (
    key         text PRIMARY KEY,
    value       text NOT NULL DEFAULT '',
    updated_at  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE call_chain_anomalies;
DROP TABLE call_chain_summary;
DROP TABLE call_chain_events;
DROP TABLE call_chain_ingest_state;
