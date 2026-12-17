-- SPDX-License-Identifier: Apache-2.0
-- +goose Up

ALTER TABLE flows ADD COLUMN platform_id text;
ALTER TABLE flows ADD CONSTRAINT ck_flows_platform_id
    CHECK (platform_id IS NULL OR (char_length(platform_id) BETWEEN 1 AND 128 AND platform_id ~ '[^[:space:]]'));

-- The call UUID is already minted when a flow is selected. Capturing even a
-- missing binding keeps a later flow edit from changing the call's hotel.
CREATE TABLE call_platform_bindings (
    id          uuid PRIMARY KEY,
    platform_id text
);

-- +goose Down
DROP TABLE call_platform_bindings;
ALTER TABLE flows DROP COLUMN platform_id;
