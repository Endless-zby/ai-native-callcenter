-- SPDX-License-Identifier: Apache-2.0
-- least_tpm is now an implemented routing strategy.

-- +goose Up
ALTER TABLE model_settings DROP CONSTRAINT model_settings_strategy_check;
ALTER TABLE model_settings ADD CONSTRAINT model_settings_strategy_check
    CHECK (strategy IN ('round_robin', 'least_tpm'));

-- +goose Down
UPDATE model_settings SET strategy = 'round_robin' WHERE strategy = 'least_tpm';
ALTER TABLE model_settings DROP CONSTRAINT model_settings_strategy_check;
ALTER TABLE model_settings ADD CONSTRAINT model_settings_strategy_check
    CHECK (strategy IN ('round_robin'));
