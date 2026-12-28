package memstore

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// AddSnapshot stores a measurement.
func (m *Store) AddSnapshot(_ context.Context, snapshot domain.Snapshot) (domain.Snapshot, error) {
	defer m.lock()()

	if len(snapshot.Payload) == 0 {
		snapshot.Payload = json.RawMessage("{}")
	}

	m.s.lastSnapshot++
	snapshot.ID = m.s.lastSnapshot
	m.s.snapshots = append(m.s.snapshots, snapshot)

	return snapshot, nil
}

// snapshotsOf returns a source's snapshots, the oldest first.
func (m *Store) snapshotsOf(kind domain.SourceKind, id uuid.UUID) []domain.Snapshot {
	snapshots := []domain.Snapshot{}

	for _, snapshot := range m.s.snapshots {
		if snapshot.SourceKind == kind && snapshot.SourceID == id {
			snapshots = append(snapshots, snapshot)
		}
	}

	slices.SortFunc(snapshots, compareSnapshots)

	return snapshots
}

func compareSnapshots(a, b domain.Snapshot) int {
	return cmp.Or(a.RecordedAt.Compare(b.RecordedAt), cmp.Compare(a.ID, b.ID))
}

func withoutPayloads(snapshots []domain.Snapshot) []domain.Snapshot {
	for i := range snapshots {
		snapshots[i].Payload = nil
	}

	return snapshots
}

// LatestSnapshots returns the newest snapshot of each source that has one.
func (m *Store) LatestSnapshots(
	_ context.Context, kind domain.SourceKind, ids []uuid.UUID,
) ([]domain.Snapshot, error) {
	defer m.lock()()

	latest := []domain.Snapshot{}

	for _, id := range ids {
		if snapshots := m.snapshotsOf(kind, id); len(snapshots) > 0 {
			latest = append(latest, snapshots[len(snapshots)-1])
		}
	}

	return latest, nil
}

// RecentSnapshots returns the newest snapshots of each source, the oldest first.
func (m *Store) RecentSnapshots(
	_ context.Context, kind domain.SourceKind, ids []uuid.UUID, limit int,
) ([]domain.Snapshot, error) {
	defer m.lock()()

	recent := []domain.Snapshot{}

	for _, id := range ids {
		snapshots := m.snapshotsOf(kind, id)
		recent = append(recent, snapshots[max(0, len(snapshots)-limit):]...)
	}

	slices.SortFunc(recent, compareSnapshots)

	return withoutPayloads(recent), nil
}

// SnapshotsSince returns a source's snapshots, the oldest first.
func (m *Store) SnapshotsSince(
	_ context.Context, kind domain.SourceKind, id uuid.UUID, since time.Time,
) ([]domain.Snapshot, error) {
	defer m.lock()()

	return withoutPayloads(slices.DeleteFunc(m.snapshotsOf(kind, id), func(snapshot domain.Snapshot) bool {
		return snapshot.RecordedAt.Before(since)
	})), nil
}

// AddToRollups adds each value to the hour it belongs to.
func (m *Store) AddToRollups(
	_ context.Context, kind domain.SourceKind, id uuid.UUID, samples []domain.MetricSample,
) error {
	defer m.lock()()

	for _, sample := range samples {
		bucket := sample.RecordedAt.UTC().Truncate(time.Hour)
		key := rollupKey{kind: kind, id: id, metric: sample.Key, bucket: bucket.Unix()}

		rollup, ok := m.s.rollups[key]
		if !ok {
			rollup = domain.Rollup{
				SourceKind: kind, SourceID: id, Key: sample.Key, Bucket: bucket, Min: sample.Value, Max: sample.Value,
			}
		}

		rollup.Count++
		rollup.Avg += (sample.Value - rollup.Avg) / float64(rollup.Count)
		rollup.Min = min(rollup.Min, sample.Value)
		rollup.Max = max(rollup.Max, sample.Value)
		m.s.rollups[key] = rollup
	}

	return nil
}

// RollupsSince returns a source's hours, the oldest first.
func (m *Store) RollupsSince(
	_ context.Context, kind domain.SourceKind, id uuid.UUID, since time.Time,
) ([]domain.Rollup, error) {
	defer m.lock()()

	rollups := []domain.Rollup{}

	for key, rollup := range m.s.rollups {
		if key.kind == kind && key.id == id && !rollup.Bucket.Before(since) {
			rollups = append(rollups, rollup)
		}
	}

	slices.SortFunc(rollups, func(a, b domain.Rollup) int {
		return cmp.Or(a.Bucket.Compare(b.Bucket), cmp.Compare(a.Key, b.Key))
	})

	return rollups, nil
}

// RollupMeans returns the mean of one metric for each source that has any.
func (m *Store) RollupMeans(
	_ context.Context, kind domain.SourceKind, ids []uuid.UUID, metric string, since time.Time,
) (map[uuid.UUID]float64, error) {
	defer m.lock()()

	means, counts := map[uuid.UUID]float64{}, map[uuid.UUID]int{}

	for key, rollup := range m.s.rollups {
		if key.kind != kind || key.metric != metric || !slices.Contains(ids, key.id) || rollup.Bucket.Before(since) {
			continue
		}

		counts[key.id] += rollup.Count
		means[key.id] += (rollup.Avg - means[key.id]) * float64(rollup.Count) / float64(counts[key.id])
	}

	return means, nil
}

// SnapshotPage returns a part of a source's snapshots with their payloads, the oldest first.
func (m *Store) SnapshotPage(
	_ context.Context, kind domain.SourceKind, id uuid.UUID, after time.Time, afterID int64, limit int,
) ([]domain.Snapshot, error) {
	defer m.lock()()

	last := domain.Snapshot{RecordedAt: after, ID: afterID}
	page := slices.DeleteFunc(m.snapshotsOf(kind, id), func(snapshot domain.Snapshot) bool {
		return compareSnapshots(snapshot, last) <= 0
	})

	return page[:min(limit, len(page))], nil
}

func dayOf(at time.Time) time.Time { return at.UTC().Truncate(24 * time.Hour) }

// AddToUptime counts one measurement on its day, in UTC.
func (m *Store) AddToUptime(_ context.Context, snapshot domain.Snapshot) error {
	defer m.lock()()

	day := dayOf(snapshot.RecordedAt)
	key := uptimeKey{kind: snapshot.SourceKind, id: snapshot.SourceID, day: day.Unix()}

	counted, ok := m.s.uptime[key]
	if !ok {
		counted = domain.UptimeDay{SourceKind: snapshot.SourceKind, SourceID: snapshot.SourceID, Day: day}
	}

	m.s.uptime[key] = counted.Add(snapshot.Status, snapshot.LatencyMS)

	return nil
}

// UptimeDays returns a source's days, the oldest first.
func (m *Store) UptimeDays(
	_ context.Context, kind domain.SourceKind, id uuid.UUID, since time.Time,
) ([]domain.UptimeDay, error) {
	defer m.lock()()

	days, first := []domain.UptimeDay{}, dayOf(since)

	for key, day := range m.s.uptime {
		if key.kind == kind && key.id == id && !day.Day.Before(first) {
			days = append(days, day)
		}
	}

	slices.SortFunc(days, func(a, b domain.UptimeDay) int { return a.Day.Compare(b.Day) })

	return days, nil
}

// DeleteTelemetry removes everything measured of a source.
func (m *Store) DeleteTelemetry(_ context.Context, kind domain.SourceKind, id uuid.UUID) error {
	defer m.lock()()

	m.s.snapshots = slices.DeleteFunc(m.s.snapshots, func(snapshot domain.Snapshot) bool {
		return snapshot.SourceKind == kind && snapshot.SourceID == id
	})
	maps.DeleteFunc(m.s.rollups, func(key rollupKey, _ domain.Rollup) bool { return key.kind == kind && key.id == id })
	maps.DeleteFunc(m.s.uptime, func(key uptimeKey, _ domain.UptimeDay) bool { return key.kind == kind && key.id == id })

	return nil
}

// PruneTelemetry removes what is older than the two times. The days stay.
func (m *Store) PruneTelemetry(
	_ context.Context, snapshotsBefore, rollupsBefore time.Time,
) (snapshots, rollups int64, err error) {
	defer m.lock()()

	snapshots, rollups = int64(len(m.s.snapshots)), int64(len(m.s.rollups))

	m.s.snapshots = slices.DeleteFunc(m.s.snapshots, func(snapshot domain.Snapshot) bool {
		return snapshot.RecordedAt.Before(snapshotsBefore)
	})
	maps.DeleteFunc(m.s.rollups, func(_ rollupKey, rollup domain.Rollup) bool {
		return rollup.Bucket.Before(rollupsBefore)
	})

	return snapshots - int64(len(m.s.snapshots)), rollups - int64(len(m.s.rollups)), nil
}
