// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/rasonyang/ai-native-callcenter/internal/serverusage"
)

func TestServerUsageStoreKeepsOrderAndPrunesOldSamples(t *testing.T) {
	ctx := context.Background()
	dsn := scratchDB(t)
	db := openScratch(t, dsn)
	gooseFor(t)
	if err := goose.UpContext(ctx, db, "migrations"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := Open(ctx, dsn, 4)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)

	usage := st.ServerUsage()
	latest, err := usage.Latest(ctx)
	if err != nil {
		t.Fatalf("latest on empty table: %v", err)
	}
	if latest != nil {
		t.Fatalf("latest on empty table = %+v, want nil", latest)
	}

	base := time.Date(2026, 12, 25, 4, 0, 0, 0, time.UTC)
	samples := []serverusage.Sample{
		{
			SampledAt: base.Add(-3 * time.Hour), CPUUsagePct: 10, Load1: 0.1, Load5: 0.2, Load15: 0.3,
			MemoryUsedBytes: 1000, MemoryTotalBytes: 4000, MemoryUsagePct: 25,
			DiskUsedBytes: 2000, DiskTotalBytes: 8000, DiskUsagePct: 25,
		},
		{
			SampledAt: base, CPUUsagePct: 20, Load1: 0.4, Load5: 0.5, Load15: 0.6,
			MemoryUsedBytes: 2000, MemoryTotalBytes: 4000, MemoryUsagePct: 50,
			DiskUsedBytes: 4000, DiskTotalBytes: 8000, DiskUsagePct: 50,
		},
		{
			SampledAt: base.Add(time.Hour), CPUUsagePct: 30, Load1: 0.7, Load5: 0.8, Load15: 0.9,
			MemoryUsedBytes: 3000, MemoryTotalBytes: 4000, MemoryUsagePct: 75,
			DiskUsedBytes: 6000, DiskTotalBytes: 8000, DiskUsagePct: 75,
		},
	}
	for _, sample := range samples {
		if err := usage.Insert(ctx, sample); err != nil {
			t.Fatalf("insert sample: %v", err)
		}
	}

	since, err := usage.ListSince(ctx, base.Add(-30*time.Minute))
	if err != nil {
		t.Fatalf("list since: %v", err)
	}
	if len(since) != 2 || since[0].CPUUsagePct != 20 || since[1].CPUUsagePct != 30 {
		t.Fatalf("list since = %+v", since)
	}
	if !since[1].SampledAt.Equal(base.Add(time.Hour)) || since[1].DiskUsagePct != 75 {
		t.Fatalf("list since order/values = %+v", since)
	}

	latest, err = usage.Latest(ctx)
	if err != nil || latest == nil {
		t.Fatalf("latest = %+v, %v", latest, err)
	}
	if latest.CPUUsagePct != 30 || latest.Load15 != 0.9 || latest.MemoryTotalBytes != 4000 {
		t.Fatalf("latest sample = %+v", latest)
	}

	deleted, err := usage.DeleteBefore(ctx, base)
	if err != nil {
		t.Fatalf("delete before: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted rows = %d, want 1", deleted)
	}
	remaining, err := usage.ListSince(ctx, base.Add(-4*time.Hour))
	if err != nil {
		t.Fatalf("list remaining: %v", err)
	}
	if len(remaining) != 2 || !remaining[0].SampledAt.Equal(base) {
		t.Fatalf("remaining samples = %+v", remaining)
	}
}
