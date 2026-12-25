// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rasonyang/ai-native-callcenter/internal/serverusage"
	"github.com/rasonyang/ai-native-callcenter/internal/store/queries"
)

type ServerUsageStore struct {
	queries *queries.Queries
}

func (s *Store) ServerUsage() *ServerUsageStore {
	return &ServerUsageStore{queries: s.Queries}
}

func (s *ServerUsageStore) Insert(ctx context.Context, sample serverusage.Sample) error {
	return s.queries.InsertServerUsageSample(ctx, queries.InsertServerUsageSampleParams{
		SampledAt:        stamp(sample.SampledAt),
		CpuUsagePct:      sample.CPUUsagePct,
		Load1:            sample.Load1,
		Load5:            sample.Load5,
		Load15:           sample.Load15,
		MemoryUsedBytes:  sample.MemoryUsedBytes,
		MemoryTotalBytes: sample.MemoryTotalBytes,
		MemoryUsagePct:   sample.MemoryUsagePct,
		DiskUsedBytes:    sample.DiskUsedBytes,
		DiskTotalBytes:   sample.DiskTotalBytes,
		DiskUsagePct:     sample.DiskUsagePct,
	})
}

func (s *ServerUsageStore) ListSince(ctx context.Context, from time.Time) ([]serverusage.Sample, error) {
	rows, err := s.queries.ListServerUsageSamples(ctx, stamp(from))
	if err != nil {
		return nil, err
	}
	samples := make([]serverusage.Sample, 0, len(rows))
	for _, row := range rows {
		samples = append(samples, serverUsageFrom(row))
	}
	return samples, nil
}

func (s *ServerUsageStore) Latest(ctx context.Context) (*serverusage.Sample, error) {
	row, err := s.queries.LatestServerUsageSample(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sample := serverUsageFrom(row)
	return &sample, nil
}

func (s *ServerUsageStore) DeleteBefore(ctx context.Context, before time.Time) (int64, error) {
	return s.queries.DeleteServerUsageSamplesBefore(ctx, stamp(before))
}

func serverUsageFrom(row queries.ServerUsageSample) serverusage.Sample {
	return serverusage.Sample{
		SampledAt:        row.SampledAt.Time,
		CPUUsagePct:      row.CpuUsagePct,
		Load1:            row.Load1,
		Load5:            row.Load5,
		Load15:           row.Load15,
		MemoryUsedBytes:  row.MemoryUsedBytes,
		MemoryTotalBytes: row.MemoryTotalBytes,
		MemoryUsagePct:   row.MemoryUsagePct,
		DiskUsedBytes:    row.DiskUsedBytes,
		DiskTotalBytes:   row.DiskTotalBytes,
		DiskUsagePct:     row.DiskUsagePct,
	}
}
