package telemetry

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	day = 24 * time.Hour
	// dayStep keeps a chart of a day to a few hundred values, however often a source is polled.
	dayStep = 5 * time.Minute
)

// ReadHistory returns a source's metrics over time: up to a day from the snapshots, further
// back from the hours. Times without a measurement are left out. At a time with one that
// brought no value for a metric, such as a latency without an answer, the value is nil.
func ReadHistory(
	ctx context.Context, store ports.TelemetryStore, kind domain.SourceKind, id uuid.UUID,
	period domain.HistoryRange, now time.Time,
) (domain.History, error) {
	switch period {
	case domain.RangeHour:
		return fromSnapshots(ctx, store, kind, id, period, now.Add(-time.Hour), 0)
	case domain.RangeDay:
		return fromSnapshots(ctx, store, kind, id, period, now.Add(-day), dayStep)
	case domain.RangeWeek:
		return fromRollups(ctx, store, kind, id, period, now.Add(-7*day))
	case domain.RangeMonth:
		return fromRollups(ctx, store, kind, id, period, now.Add(-30*day))
	default:
		return domain.History{}, domain.Invalid("the range must be one of 1h, 24h, 7d and 30d")
	}
}

func fromSnapshots(
	ctx context.Context, store ports.TelemetryStore, kind domain.SourceKind, id uuid.UUID,
	period domain.HistoryRange, since time.Time, step time.Duration,
) (domain.History, error) {
	snapshots, err := store.SnapshotsSince(ctx, kind, id, since)
	if err != nil {
		return domain.History{}, fmt.Errorf("read snapshots: %w", err)
	}

	var rollups []domain.Rollup

	for _, snapshot := range snapshots {
		// Truncating to a step of 0 only takes the clock's reading off.
		at := snapshot.RecordedAt.UTC().Truncate(step)

		for key, value := range snapshot.Metrics {
			rollups = append(rollups, domain.Rollup{Key: key, Bucket: at, Avg: value, Min: value, Max: value, Count: 1})
		}
	}

	return columns(period, step, rollups), nil
}

func fromRollups(
	ctx context.Context, store ports.TelemetryStore, kind domain.SourceKind, id uuid.UUID,
	period domain.HistoryRange, since time.Time,
) (domain.History, error) {
	rollups, err := store.RollupsSince(ctx, kind, id, since)
	if err != nil {
		return domain.History{}, fmt.Errorf("read rollups: %w", err)
	}

	return columns(period, time.Hour, rollups), nil
}

type cell struct {
	key string
	at  int64
}

// columns puts values of the same metric and time together and turns rows into columns.
func columns(period domain.HistoryRange, step time.Duration, rows []domain.Rollup) domain.History {
	history := domain.History{Range: period, Step: step, Times: []time.Time{}, Series: []domain.Series{}}
	cells := make(map[cell]domain.Rollup, len(rows))
	keys := map[string]struct{}{}
	times := map[int64]time.Time{}

	for _, row := range rows {
		at := cell{key: row.Key, at: row.Bucket.UnixNano()}
		keys[row.Key] = struct{}{}
		times[at.at] = row.Bucket

		sum, ok := cells[at]
		if !ok {
			cells[at] = row

			continue
		}

		sum.Count += row.Count
		sum.Avg += (row.Avg - sum.Avg) * float64(row.Count) / float64(sum.Count)
		sum.Min = min(sum.Min, row.Min)
		sum.Max = max(sum.Max, row.Max)
		cells[at] = sum
	}

	for _, at := range times {
		history.Times = append(history.Times, at)
	}

	slices.SortFunc(history.Times, time.Time.Compare)

	names := make([]string, 0, len(keys))
	for key := range keys {
		names = append(names, key)
	}

	slices.Sort(names)

	for _, key := range names {
		series := domain.Series{
			Key: key,
			Avg: make([]*float64, len(history.Times)),
			Min: make([]*float64, len(history.Times)),
			Max: make([]*float64, len(history.Times)),
		}

		for i, at := range history.Times {
			if row, ok := cells[cell{key: key, at: at.UnixNano()}]; ok {
				series.Avg[i], series.Min[i], series.Max[i] = &row.Avg, &row.Min, &row.Max
			}
		}

		history.Series = append(history.Series, series)
	}

	return history
}
