// SPDX-License-Identifier: Apache-2.0

// Package serverusage samples the current server's CPU, memory, disk and load
// usage, stores a bounded history and serves it for the scheduled-tasks
// dashboard.
package serverusage

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"time"
)

const (
	// DefaultSampleInterval is how often the background collector takes a sample.
	DefaultSampleInterval = 30 * time.Second
	// DefaultRetention is the maximum history kept: three days.
	DefaultRetention = 72 * time.Hour
	// MaxChartPoints bounds the number of points returned to the dashboard.
	MaxChartPoints = 360
	// MinWindowSec and MaxWindowSec bound the API lookback window.
	MinWindowSec = 60
	MaxWindowSec = int(DefaultRetention / time.Second)
)

// ErrUnsupported means the current operating system has no collector.
var ErrUnsupported = errors.New("server usage collection is not supported on this platform")

// Sample is one observation of the server's resource usage.
type Sample struct {
	SampledAt        time.Time
	CPUUsagePct      float64
	Load1            float64
	Load5            float64
	Load15           float64
	MemoryUsedBytes  int64
	MemoryTotalBytes int64
	MemoryUsagePct   float64
	DiskUsedBytes    int64
	DiskTotalBytes   int64
	DiskUsagePct     float64
}

// Snapshot is the dashboard payload: the latest sample plus the requested
// window, downsampled for charting.
type Snapshot struct {
	WindowSec         int
	SampleIntervalSec int
	RetentionSec      int
	Latest            *Sample
	Samples           []Sample
}

// Store persists server usage samples.
type Store interface {
	Insert(context.Context, Sample) error
	ListSince(context.Context, time.Time) ([]Sample, error)
	Latest(context.Context) (*Sample, error)
	DeleteBefore(context.Context, time.Time) (int64, error)
}

// Collector takes one sample of the current server.
type Collector interface {
	Collect(context.Context) (Sample, error)
}

// Alerter compares a stored sample with configured thresholds and enqueues
// notifications for newly crossed thresholds.
type Alerter interface {
	Evaluate(context.Context, Sample) error
}

// NewSystemCollector returns the collector for the current platform.
func NewSystemCollector() Collector { return newSystemCollector() }

// Service samples on an interval, prunes history past the retention window and
// answers dashboard snapshots.
type Service struct {
	store     Store
	collector Collector
	alerter   Alerter
	interval  time.Duration
	retention time.Duration
	now       func() time.Time
}

// SetAlerter attaches the threshold evaluator called after each stored sample.
func (s *Service) SetAlerter(alerter Alerter) { s.alerter = alerter }

func New(store Store, collector Collector) *Service {
	return &Service{
		store:     store,
		collector: collector,
		interval:  DefaultSampleInterval,
		retention: DefaultRetention,
		now:       time.Now,
	}
}

// Run collects immediately and then once per interval until ctx ends.
func (s *Service) Run(ctx context.Context, log *slog.Logger) {
	if log == nil {
		log = slog.Default()
	}
	if !s.collectOnce(ctx, log) {
		return
	}
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !s.collectOnce(ctx, log) {
				return
			}
		}
	}
}

func (s *Service) collectOnce(ctx context.Context, log *slog.Logger) bool {
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sample, err := s.collector.Collect(writeCtx)
	if err != nil {
		if errors.Is(err, ErrUnsupported) {
			log.Info("server usage collection is unavailable on this platform")
			return false
		}
		if ctx.Err() == nil {
			log.WarnContext(ctx, "could not collect server usage", "error", err)
		}
		return true
	}
	at := s.now().UTC()
	sample.SampledAt = at
	if err := s.store.Insert(writeCtx, sample); err != nil {
		if ctx.Err() == nil {
			log.WarnContext(ctx, "could not store server usage sample", "error", err)
		}
		return true
	}
	if s.alerter != nil {
		if err := s.alerter.Evaluate(writeCtx, sample); err != nil && ctx.Err() == nil {
			log.WarnContext(ctx, "could not evaluate server usage alerts", "error", err)
		}
	}
	if _, err := s.store.DeleteBefore(writeCtx, at.Add(-s.retention)); err != nil && ctx.Err() == nil {
		log.WarnContext(ctx, "could not prune server usage samples", "error", err)
	}
	return true
}

// Snapshot returns the latest sample and the downsampled history in the
// requested window.
func (s *Service) Snapshot(ctx context.Context, windowSec int) (Snapshot, error) {
	if windowSec < MinWindowSec {
		windowSec = MinWindowSec
	}
	maxWindowSec := int(s.retention / time.Second)
	if windowSec > maxWindowSec {
		windowSec = maxWindowSec
	}
	now := s.now().UTC()
	samples, err := s.store.ListSince(ctx, now.Add(-time.Duration(windowSec)*time.Second))
	if err != nil {
		return Snapshot{}, err
	}
	latest, err := s.store.Latest(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{
		WindowSec:         windowSec,
		SampleIntervalSec: int(s.interval / time.Second),
		RetentionSec:      int(s.retention / time.Second),
		Latest:            latest,
		Samples:           downsample(samples, MaxChartPoints),
	}, nil
}

// downsample averages consecutive samples into at most maxPoints buckets while
// preserving order and the overall time span.
func downsample(samples []Sample, maxPoints int) []Sample {
	if len(samples) == 0 {
		return []Sample{}
	}
	if maxPoints <= 0 || len(samples) <= maxPoints {
		return append([]Sample{}, samples...)
	}
	start := samples[0].SampledAt
	end := samples[len(samples)-1].SampledAt
	span := end.Sub(start)
	if span <= 0 {
		return append([]Sample{}, samples...)
	}
	bucket := (span + time.Duration(maxPoints) - 1) / time.Duration(maxPoints)
	if bucket <= 0 {
		bucket = time.Second
	}

	points := make([]Sample, 0, maxPoints)
	index := 0
	var sum Sample
	count := 0
	var lastInBucket time.Time
	flush := func() {
		if count == 0 {
			return
		}
		point := Sample{
			SampledAt:        start.Add(time.Duration(index)*bucket + bucket/2),
			CPUUsagePct:      clampPct(sum.CPUUsagePct / float64(count)),
			Load1:            round2(sum.Load1 / float64(count)),
			Load5:            round2(sum.Load5 / float64(count)),
			Load15:           round2(sum.Load15 / float64(count)),
			MemoryUsedBytes:  int64(math.Round(float64(sum.MemoryUsedBytes) / float64(count))),
			MemoryTotalBytes: int64(math.Round(float64(sum.MemoryTotalBytes) / float64(count))),
			MemoryUsagePct:   clampPct(sum.MemoryUsagePct / float64(count)),
			DiskUsedBytes:    int64(math.Round(float64(sum.DiskUsedBytes) / float64(count))),
			DiskTotalBytes:   int64(math.Round(float64(sum.DiskTotalBytes) / float64(count))),
			DiskUsagePct:     clampPct(sum.DiskUsagePct / float64(count)),
		}
		if point.SampledAt.After(lastInBucket) {
			point.SampledAt = lastInBucket
		}
		if n := len(points); n > 0 && point.SampledAt.Before(points[n-1].SampledAt) {
			point.SampledAt = points[n-1].SampledAt
		}
		points = append(points, point)
		sum, count = Sample{}, 0
	}

	for _, sample := range samples {
		current := int(sample.SampledAt.Sub(start) / bucket)
		if current >= maxPoints {
			current = maxPoints - 1
		}
		if count > 0 && current != index {
			flush()
			index = current
		}
		index = current
		sum.CPUUsagePct += sample.CPUUsagePct
		sum.Load1 += sample.Load1
		sum.Load5 += sample.Load5
		sum.Load15 += sample.Load15
		sum.MemoryUsedBytes += sample.MemoryUsedBytes
		sum.MemoryTotalBytes += sample.MemoryTotalBytes
		sum.MemoryUsagePct += sample.MemoryUsagePct
		sum.DiskUsedBytes += sample.DiskUsedBytes
		sum.DiskTotalBytes += sample.DiskTotalBytes
		sum.DiskUsagePct += sample.DiskUsagePct
		count++
		lastInBucket = sample.SampledAt
	}
	flush()
	if len(points) > maxPoints {
		points = points[:maxPoints]
	}
	return points
}

func clampPct(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return round2(value)
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}
