-- SPDX-License-Identifier: Apache-2.0
-- Multiple provider credentials and the model defaults a flow inherits.
--
-- The API key is stored as the operator entered it. The API never returns it
-- and the page shows only key_hint; logs and audit records carry neither. The
-- first account is imported from ALIYUN_API_KEY at startup when the table is
-- empty, so an existing deployment keeps working without a manual migration.

-- +goose Up
CREATE TABLE model_accounts (
    id uuid PRIMARY KEY,
    provider text NOT NULL,
    name text NOT NULL,
    api_key text NOT NULL,
    key_hint text NOT NULL,
    endpoint text NOT NULL DEFAULT '',
    is_enabled boolean NOT NULL DEFAULT true,
    weight integer NOT NULL DEFAULT 1 CHECK (weight >= 0),
    priority integer NOT NULL DEFAULT 0,
    tpm_limit integer NOT NULL DEFAULT 100000 CHECK (tpm_limit >= 0),
    session_limit integer NOT NULL DEFAULT 60 CHECK (session_limit >= 0),
    detected_tpm_limit integer NOT NULL DEFAULT 100000 CHECK (detected_tpm_limit >= 0),
    detected_session_limit integer NOT NULL DEFAULT 60 CHECK (detected_session_limit >= 0),
    last_test_at timestamptz,
    last_test_ok boolean NOT NULL DEFAULT false,
    last_test_latency_ms integer NOT NULL DEFAULT 0,
    last_test_error text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX model_accounts_enabled ON model_accounts (priority, created_at) WHERE is_enabled;

CREATE TABLE model_settings (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    provider text NOT NULL DEFAULT 'qwen',
    model text NOT NULL DEFAULT '',
    voice text NOT NULL DEFAULT '',
    turn_mode text NOT NULL DEFAULT 'server_vad' CHECK (turn_mode IN ('server_vad', 'smart_turn', 'smart_turn_v2')),
    turn_threshold double precision CHECK (turn_threshold IS NULL OR (turn_threshold >= -1 AND turn_threshold <= 1)),
    turn_silence_ms integer NOT NULL DEFAULT 500 CHECK (turn_silence_ms = 0 OR (turn_silence_ms >= 200 AND turn_silence_ms <= 6000)),
    enable_search boolean NOT NULL DEFAULT false,
    temperature double precision CHECK (temperature IS NULL OR (temperature >= 0 AND temperature < 2)),
    strategy text NOT NULL DEFAULT 'round_robin' CHECK (strategy IN ('round_robin')),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE model_settings;
DROP TABLE model_accounts;
