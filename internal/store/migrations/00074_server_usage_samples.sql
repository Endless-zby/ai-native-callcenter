-- SPDX-License-Identifier: Apache-2.0

-- +goose Up
CREATE TABLE server_usage_samples (
    id                 bigserial PRIMARY KEY,
    sampled_at         timestamptz NOT NULL,
    cpu_usage_pct      double precision NOT NULL CHECK (cpu_usage_pct BETWEEN 0 AND 100),
    load1              double precision NOT NULL DEFAULT 0 CHECK (load1 >= 0),
    load5              double precision NOT NULL DEFAULT 0 CHECK (load5 >= 0),
    load15             double precision NOT NULL DEFAULT 0 CHECK (load15 >= 0),
    memory_used_bytes  bigint NOT NULL CHECK (memory_used_bytes >= 0),
    memory_total_bytes bigint NOT NULL CHECK (memory_total_bytes > 0),
    memory_usage_pct   double precision NOT NULL CHECK (memory_usage_pct BETWEEN 0 AND 100),
    disk_used_bytes    bigint NOT NULL CHECK (disk_used_bytes >= 0),
    disk_total_bytes   bigint NOT NULL CHECK (disk_total_bytes > 0),
    disk_usage_pct     double precision NOT NULL CHECK (disk_usage_pct BETWEEN 0 AND 100)
);

CREATE INDEX idx_server_usage_samples_sampled_at
    ON server_usage_samples (sampled_at DESC);

-- +goose Down
DROP TABLE server_usage_samples;
