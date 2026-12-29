-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
ALTER TABLE call_chain_summary
    ADD COLUMN caller_speech_level_db double precision,
    ADD COLUMN caller_noise_floor_db double precision;

-- +goose Down
ALTER TABLE call_chain_summary
    DROP COLUMN caller_noise_floor_db,
    DROP COLUMN caller_speech_level_db;
