// SPDX-License-Identifier: Apache-2.0

package serverusage

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"
)

type fakeStore struct {
	samples       []Sample
	latest        *Sample
	inserted      []Sample
	listSinceFrom []time.Time
	listSince     []Sample
	deletedBefore []time.Time
	insertErr     error
	listErr       error
	latestErr     error
	deleteErr     error
}

func (s *fakeStore) Insert(_ context.Context, sample Sample) error {
	if s.insertErr != nil {
		return s.insertErr
	}
	s.inserted = append(s.inserted, sample)
	return nil
}

func (s *fakeStore) ListSince(_ context.Context, from time.Time) ([]Sample, error) {
	s.listSinceFrom = append(s.listSinceFrom, from)
	if s.listErr != nil {
		return nil, s.listErr
	}
	return s.listSince, nil
}

func (s *fakeStore) Latest(context.Context) (*Sample, error) {
	if s.latestErr != nil {
		return nil, s.latestErr
	}
	return s.latest, nil
}

func (s *fakeStore) DeleteBefore(_ context.Context, before time.Time) (int64, error) {
	s.deletedBefore = append(s.deletedBefore, before)
	if s.deleteErr != nil {
		return 0, s.deleteErr
	}
	return 0, nil
}

type fakeCollector struct {
	sample Sample
	err    error
}

func (c fakeCollector) Collect(context.Context) (Sample, error) {
	return c.sample, c.err
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestCollectOnceStoresSampleAndPrunesThreeDays(t *testing.T) {
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	store := &fakeStore{}
	service := New(store, fakeCollector{sample: Sample{
		CPUUsagePct: 12.5, Load1: 0.4, Load5: 0.5, Load15: 0.6,
		MemoryUsedBytes: 100, MemoryTotalBytes: 200, MemoryUsagePct: 50,
		DiskUsedBytes: 300, DiskTotalBytes: 600, DiskUsagePct: 50,
	}})
	service.now = func() time.Time { return now.Add(time.Hour) }

	if !service.collectOnce(context.Background(), discardLogger()) {
		t.Fatal("collectOnce stopped for a supported collector")
	}
	if len(store.inserted) != 1 {
		t.Fatalf("inserted samples = %d, want 1", len(store.inserted))
	}
	if got := store.inserted[0]; !got.SampledAt.Equal(now.Add(time.Hour)) || got.CPUUsagePct != 12.5 || got.DiskTotalBytes != 600 {
		t.Fatalf("inserted sample = %+v", got)
	}
	if len(store.deletedBefore) != 1 || !store.deletedBefore[0].Equal(now.Add(time.Hour).Add(-DefaultRetention)) {
		t.Fatalf("pruned before = %v, want %v", store.deletedBefore, now.Add(time.Hour).Add(-DefaultRetention))
	}
}

func TestCollectOnceStopsOnUnsupportedPlatform(t *testing.T) {
	store := &fakeStore{}
	service := New(store, fakeCollector{err: ErrUnsupported})
	if service.collectOnce(context.Background(), discardLogger()) {
		t.Fatal("collectOnce kept running on an unsupported platform")
	}
	if len(store.inserted) != 0 {
		t.Fatalf("inserted samples = %d, want 0", len(store.inserted))
	}
}

func TestCollectOnceKeepsRunningWhenCollectionOrStoreFails(t *testing.T) {
	store := &fakeStore{insertErr: errors.New("db down")}
	service := New(store, fakeCollector{sample: Sample{CPUUsagePct: 1}})
	if !service.collectOnce(context.Background(), discardLogger()) {
		t.Fatal("collectOnce stopped after a store failure")
	}
	store = &fakeStore{}
	service = New(store, fakeCollector{err: errors.New("proc missing")})
	if !service.collectOnce(context.Background(), discardLogger()) {
		t.Fatal("collectOnce stopped after a collection failure")
	}
	if len(store.inserted) != 0 {
		t.Fatalf("inserted samples = %d, want 0", len(store.inserted))
	}
}

func TestSnapshotReturnsMetadataAndEmptyHistory(t *testing.T) {
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	store := &fakeStore{}
	service := New(store, fakeCollector{})
	service.now = func() time.Time { return now }

	snapshot, err := service.Snapshot(context.Background(), 3600)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if snapshot.WindowSec != 3600 || snapshot.SampleIntervalSec != 30 || snapshot.RetentionSec != 259200 {
		t.Fatalf("snapshot metadata = %+v", snapshot)
	}
	if snapshot.Latest != nil {
		t.Fatalf("latest = %+v, want nil", snapshot.Latest)
	}
	if snapshot.Samples == nil || len(snapshot.Samples) != 0 {
		t.Fatalf("samples = %#v, want empty non-nil slice", snapshot.Samples)
	}
	if len(store.listSinceFrom) != 1 || !store.listSinceFrom[0].Equal(now.Add(-time.Hour)) {
		t.Fatalf("list since = %v, want %v", store.listSinceFrom, now.Add(-time.Hour))
	}
}

func TestSnapshotClampsWindowAndReturnsLatest(t *testing.T) {
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	latest := Sample{SampledAt: now.Add(-30 * time.Second), CPUUsagePct: 42}
	store := &fakeStore{latest: &latest}
	service := New(store, fakeCollector{})
	service.now = func() time.Time { return now }

	short, err := service.Snapshot(context.Background(), 10)
	if err != nil || short.WindowSec != MinWindowSec {
		t.Fatalf("short window = %+v, %v", short, err)
	}
	long, err := service.Snapshot(context.Background(), 999999)
	if err != nil || long.WindowSec != MaxWindowSec {
		t.Fatalf("long window = %+v, %v", long, err)
	}
	if long.Latest == nil || long.Latest.CPUUsagePct != 42 {
		t.Fatalf("latest = %+v", long.Latest)
	}
}

func TestSnapshotDownsamplesLongHistory(t *testing.T) {
	now := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	start := now.Add(-1000 * time.Second)
	history := make([]Sample, 0, 1000)
	for index := 0; index < 1000; index++ {
		history = append(history, Sample{
			SampledAt:        start.Add(time.Duration(index) * time.Second),
			CPUUsagePct:      50,
			Load1:            1,
			MemoryUsedBytes:  1000,
			MemoryTotalBytes: 2000,
			MemoryUsagePct:   60,
			DiskUsedBytes:    3000,
			DiskTotalBytes:   6000,
			DiskUsagePct:     80,
		})
	}
	store := &fakeStore{listSince: history}
	service := New(store, fakeCollector{})
	service.now = func() time.Time { return now }

	snapshot, err := service.Snapshot(context.Background(), 3600)
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snapshot.Samples) != MaxChartPoints {
		t.Fatalf("downsampled points = %d, want %d", len(snapshot.Samples), MaxChartPoints)
	}
	for index, point := range snapshot.Samples {
		if point.CPUUsagePct != 50 || point.MemoryUsagePct != 60 || point.DiskUsagePct != 80 {
			t.Fatalf("point %d = %+v", index, point)
		}
		if point.MemoryUsedBytes != 1000 || point.DiskTotalBytes != 6000 || point.Load1 != 1 {
			t.Fatalf("point %d averages = %+v", index, point)
		}
		if index > 0 && point.SampledAt.Before(snapshot.Samples[index-1].SampledAt) {
			t.Fatalf("samples are not ordered at %d: %v before %v", index, point.SampledAt, snapshot.Samples[index-1].SampledAt)
		}
	}
	if !snapshot.Samples[0].SampledAt.After(start) && !snapshot.Samples[0].SampledAt.Equal(start) {
		t.Fatalf("first point time = %v before start %v", snapshot.Samples[0].SampledAt, start)
	}
	if snapshot.Samples[len(snapshot.Samples)-1].SampledAt.After(now) {
		t.Fatalf("last point time = %v after now %v", snapshot.Samples[len(snapshot.Samples)-1].SampledAt, now)
	}
}

func TestDownsampleKeepsShortHistoryAndEmptySlices(t *testing.T) {
	empty := downsample(nil, MaxChartPoints)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("empty downsample = %#v", empty)
	}
	start := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	short := []Sample{{SampledAt: start, CPUUsagePct: 1}, {SampledAt: start.Add(time.Second), CPUUsagePct: 2}}
	got := downsample(short, MaxChartPoints)
	if len(got) != 2 || got[0].CPUUsagePct != 1 || got[1].CPUUsagePct != 2 {
		t.Fatalf("short history = %+v", got)
	}
}

func TestSnapshotPropagatesStoreErrors(t *testing.T) {
	service := New(&fakeStore{listErr: errors.New("boom")}, fakeCollector{})
	if _, err := service.Snapshot(context.Background(), 3600); err == nil {
		t.Fatal("Snapshot hid ListSince error")
	}
	service = New(&fakeStore{latestErr: errors.New("boom")}, fakeCollector{})
	if _, err := service.Snapshot(context.Background(), 3600); err == nil {
		t.Fatal("Snapshot hid Latest error")
	}
}
