-- SPDX-License-Identifier: Apache-2.0

-- name: InsertServerUsageSample :exec
INSERT INTO server_usage_samples (
    sampled_at, cpu_usage_pct, load1, load5, load15,
    memory_used_bytes, memory_total_bytes, memory_usage_pct,
    disk_used_bytes, disk_total_bytes, disk_usage_pct
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11);

-- name: ListServerUsageSamples :many
SELECT * FROM server_usage_samples
WHERE sampled_at >= sqlc.arg(from_at)
ORDER BY sampled_at ASC, id ASC;

-- name: LatestServerUsageSample :one
SELECT * FROM server_usage_samples
ORDER BY sampled_at DESC, id DESC
LIMIT 1;

-- name: DeleteServerUsageSamplesBefore :execrows
DELETE FROM server_usage_samples
WHERE sampled_at < sqlc.arg(before_at);
