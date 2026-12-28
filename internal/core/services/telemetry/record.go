// Package telemetry reads from the systems The Ark is connected to, keeps what it measures
// and does both on a schedule.
package telemetry

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const maxMetricKey = 200

// Observer looks at a snapshot that was just stored, within the same transaction. An error of it undoes
// all of that.
type Observer func(ctx context.Context, saved domain.Snapshot) error

// Watch returns an Observer that lets a watcher see the snapshot, if there is a watcher. committed is set
// to what has to be called after the transaction.
func Watch(watcher ports.SnapshotWatcher, tx ports.Store, seen domain.Observation, committed *func()) Observer {
	return func(ctx context.Context, saved domain.Snapshot) error {
		if watcher == nil {
			return nil
		}

		seen.Snapshot = saved

		after, err := watcher.Observe(ctx, tx, seen)
		if err != nil {
			return fmt.Errorf("look for alerts: %w", err)
		}

		*committed = after

		return nil
	}
}

// Record stores a snapshot, adds its numbers to their hours and counts it on its day, and shows it to
// the observers. It belongs in a transaction that has locked the source: otherwise what is measured
// while the source is being deleted would stay behind.
func Record(
	ctx context.Context, tx ports.TelemetryStore, snapshot domain.Snapshot, samples []domain.MetricSample, observers ...Observer,
) (domain.Snapshot, error) {
	samples = complete(snapshot, samples)

	snapshot.Metrics = make(map[string]float64, len(samples))
	for _, sample := range samples {
		snapshot.Metrics[sample.Key] = sample.Value
	}

	saved, err := tx.AddSnapshot(ctx, snapshot)
	if err != nil {
		return domain.Snapshot{}, fmt.Errorf("store snapshot: %w", err)
	}

	if err := tx.AddToRollups(ctx, snapshot.SourceKind, snapshot.SourceID, samples); err != nil {
		return domain.Snapshot{}, fmt.Errorf("add to rollups: %w", err)
	}

	if err := tx.AddToUptime(ctx, saved); err != nil {
		return domain.Snapshot{}, fmt.Errorf("add to uptime: %w", err)
	}

	for _, observe := range observers {
		if err := observe(ctx, saved); err != nil {
			return domain.Snapshot{}, err
		}
	}

	return saved, nil
}

// validKey says whether the database takes a key, which may have a name from another machine in
// it.
func validKey(key string) bool {
	return key != "" && len(key) <= maxMetricKey && utf8.ValidString(key) && !strings.ContainsFunc(key, unicode.IsControl)
}

// complete returns the samples that can be stored, each with a time, and with the metrics that
// every source has.
func complete(snapshot domain.Snapshot, samples []domain.MetricSample) []domain.MetricSample {
	up := 1.0
	if snapshot.Status == domain.StatusError {
		up = 0
	}

	all := []domain.MetricSample{{Key: domain.MetricUp, Value: up, RecordedAt: snapshot.RecordedAt}}

	if snapshot.LatencyMS != nil {
		all = append(all, domain.MetricSample{
			Key: domain.MetricLatency, Value: float64(*snapshot.LatencyMS), RecordedAt: snapshot.RecordedAt,
		})
	}

	oldest := snapshot.RecordedAt.Add(-time.Hour)

	for _, sample := range samples {
		if !validKey(sample.Key) || sample.Key == domain.MetricUp || sample.Key == domain.MetricLatency ||
			math.IsNaN(sample.Value) || math.IsInf(sample.Value, 0) {
			continue
		}

		// Another machine's clock must not put a value into an hour that is not on the chart.
		if sample.RecordedAt.Before(oldest) || sample.RecordedAt.After(snapshot.RecordedAt) {
			sample.RecordedAt = snapshot.RecordedAt
		}

		all = append(all, sample)
	}

	return all
}
