package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres/sqlcgen"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// prunedAtOnce is how many old rows one statement deletes.
const prunedAtOnce = 10_000

// AddSnapshot stores a measurement.
func (s *Store) AddSnapshot(ctx context.Context, snapshot domain.Snapshot) (domain.Snapshot, error) {
	metrics := []byte("{}")

	if len(snapshot.Metrics) > 0 {
		var err error
		if metrics, err = json.Marshal(snapshot.Metrics); err != nil {
			return domain.Snapshot{}, fmt.Errorf("encode metrics: %w", err)
		}
	}

	if len(snapshot.Payload) == 0 {
		snapshot.Payload = json.RawMessage("{}")
	}

	var err error

	snapshot.ID, err = s.queries.AddSnapshot(ctx, sqlcgen.AddSnapshotParams{
		SourceKind: string(snapshot.SourceKind),
		SourceID:   snapshot.SourceID,
		Status:     string(snapshot.Status),
		LatencyMs:  int32Pointer(snapshot.LatencyMS),
		Payload:    snapshot.Payload,
		Metrics:    metrics,
		RecordedAt: snapshot.RecordedAt,
	})
	if err != nil {
		return domain.Snapshot{}, err
	}

	return snapshot, nil
}

// LatestSnapshots returns the newest snapshot of each source that has one.
func (s *Store) LatestSnapshots(
	ctx context.Context, kind domain.SourceKind, ids []uuid.UUID,
) ([]domain.Snapshot, error) {
	rows, err := s.queries.LatestSnapshots(ctx, sqlcgen.LatestSnapshotsParams{SourceKind: string(kind), SourceIds: ids})
	if err != nil {
		return nil, err
	}

	snapshots := make([]domain.Snapshot, len(rows))

	for i, row := range rows {
		snapshots[i], err = toSnapshot(kind, sqlcgen.SnapshotsSinceRow{
			ID:         row.ID,
			SourceID:   row.SourceID,
			Status:     row.Status,
			LatencyMs:  row.LatencyMs,
			Metrics:    row.Metrics,
			RecordedAt: row.RecordedAt,
		})
		if err != nil {
			return nil, err
		}

		snapshots[i].Payload = row.Payload
	}

	return snapshots, nil
}

// RecentSnapshots returns the newest snapshots of each source, the oldest first.
func (s *Store) RecentSnapshots(
	ctx context.Context, kind domain.SourceKind, ids []uuid.UUID, limit int,
) ([]domain.Snapshot, error) {
	rows, err := s.queries.RecentSnapshots(ctx, sqlcgen.RecentSnapshotsParams{
		SourceKind: string(kind), SourceIds: ids, MaxEach: int32(limit), //nolint:gosec // G115: a small constant.
	})
	if err != nil {
		return nil, err
	}

	snapshots := make([]domain.Snapshot, len(rows))

	for i, row := range rows {
		if snapshots[i], err = toSnapshot(kind, sqlcgen.SnapshotsSinceRow(row)); err != nil {
			return nil, err
		}
	}

	return snapshots, nil
}

// SnapshotsSince returns a source's snapshots, the oldest first.
func (s *Store) SnapshotsSince(
	ctx context.Context, kind domain.SourceKind, id uuid.UUID, since time.Time,
) ([]domain.Snapshot, error) {
	rows, err := s.queries.SnapshotsSince(ctx, sqlcgen.SnapshotsSinceParams{
		SourceKind: string(kind), SourceID: id, Since: since,
	})
	if err != nil {
		return nil, err
	}

	snapshots := make([]domain.Snapshot, len(rows))

	for i, row := range rows {
		if snapshots[i], err = toSnapshot(kind, row); err != nil {
			return nil, err
		}
	}

	return snapshots, nil
}

// AddToRollups adds each value to the hour it belongs to.
func (s *Store) AddToRollups(
	ctx context.Context, kind domain.SourceKind, id uuid.UUID, samples []domain.MetricSample,
) error {
	params := sqlcgen.AddToRollupsParams{SourceKind: string(kind), SourceID: id}

	for _, sample := range samples {
		params.MetricKeys = append(params.MetricKeys, sample.Key)
		params.Buckets = append(params.Buckets, sample.RecordedAt.UTC().Truncate(time.Hour))
		params.Vals = append(params.Vals, sample.Value)
	}

	return s.queries.AddToRollups(ctx, params)
}

// RollupsSince returns a source's hours, the oldest first.
func (s *Store) RollupsSince(
	ctx context.Context, kind domain.SourceKind, id uuid.UUID, since time.Time,
) ([]domain.Rollup, error) {
	return all(toRollup)(s.queries.RollupsSince(ctx, sqlcgen.RollupsSinceParams{
		SourceKind: string(kind), SourceID: id, Since: since,
	}))
}

// RollupMeans returns the mean of one metric for each source that has any.
func (s *Store) RollupMeans(
	ctx context.Context, kind domain.SourceKind, ids []uuid.UUID, key string, since time.Time,
) (map[uuid.UUID]float64, error) {
	rows, err := s.queries.RollupMeans(ctx, sqlcgen.RollupMeansParams{
		SourceKind: string(kind), SourceIds: ids, MetricKey: key, Since: since,
	})
	if err != nil {
		return nil, err
	}

	means := make(map[uuid.UUID]float64, len(rows))
	for _, row := range rows {
		means[row.SourceID] = row.Mean
	}

	return means, nil
}

// SnapshotPage returns a part of a source's snapshots with their payloads, the oldest first.
func (s *Store) SnapshotPage(
	ctx context.Context, kind domain.SourceKind, id uuid.UUID, after time.Time, afterID int64, limit int,
) ([]domain.Snapshot, error) {
	return decodeAll(func(row sqlcgen.TelemetrySnapshot) (domain.Snapshot, error) {
		snapshot, err := toSnapshot(kind, sqlcgen.SnapshotsSinceRow{
			ID:         row.ID,
			SourceID:   row.SourceID,
			Status:     row.Status,
			LatencyMs:  row.LatencyMs,
			Metrics:    row.Metrics,
			RecordedAt: row.RecordedAt,
		})
		snapshot.Payload = row.Payload

		return snapshot, err
	})(s.queries.SnapshotPage(ctx, sqlcgen.SnapshotPageParams{
		SourceKind: string(kind),
		SourceID:   id,
		After:      after,
		AfterID:    afterID,
		MaxRows:    int32(limit), //nolint:gosec // G115: the size of a page.
	}))
}

// AddToUptime counts one measurement on its day, in UTC.
//
//nolint:gosec // G115: what one measurement adds is 0 or 1.
func (s *Store) AddToUptime(ctx context.Context, snapshot domain.Snapshot) error {
	one := domain.UptimeDay{}.Add(snapshot.Status, snapshot.LatencyMS)

	return s.queries.AddToUptime(ctx, sqlcgen.AddToUptimeParams{
		SourceKind:      string(snapshot.SourceKind),
		SourceID:        snapshot.SourceID,
		Day:             dayOf(snapshot.RecordedAt),
		SamplesTotal:    int32(one.Total),
		SamplesOk:       int32(one.OK),
		SamplesDegraded: int32(one.Degraded),
		SamplesError:    int32(one.Error),
		LatencySumMs:    one.LatencySumMS,
		LatencyCount:    int32(one.LatencyCount),
	})
}

// UptimeDays returns a source's days, the oldest first.
func (s *Store) UptimeDays(
	ctx context.Context, kind domain.SourceKind, id uuid.UUID, since time.Time,
) ([]domain.UptimeDay, error) {
	return all(toUptimeDay)(s.queries.UptimeDays(ctx, sqlcgen.UptimeDaysParams{
		SourceKind: string(kind), SourceID: id, Since: dayOf(since),
	}))
}

// dayOf is the day in UTC, whatever zone the time is in.
func dayOf(at time.Time) pgtype.Date { return pgtype.Date{Time: at.UTC(), Valid: true} }

// DeleteTelemetry removes everything measured of a source.
func (s *Store) DeleteTelemetry(ctx context.Context, kind domain.SourceKind, id uuid.UUID) error {
	// One after the other, as a transaction that has failed takes no more statements.
	err := s.queries.DeleteSnapshotsOf(ctx, sqlcgen.DeleteSnapshotsOfParams{SourceKind: string(kind), SourceID: id})
	if err != nil {
		return err
	}

	err = s.queries.DeleteRollupsOf(ctx, sqlcgen.DeleteRollupsOfParams{SourceKind: string(kind), SourceID: id})
	if err != nil {
		return err
	}

	return s.queries.DeleteUptimeOf(ctx, sqlcgen.DeleteUptimeOfParams{SourceKind: string(kind), SourceID: id})
}

// PruneTelemetry removes what is older than the two times. The days stay, as they are few.
func (s *Store) PruneTelemetry(
	ctx context.Context, snapshotsBefore, rollupsBefore time.Time,
) (snapshots, rollups int64, err error) {
	snapshots, snapshotsErr := inParts(func() (int64, error) {
		return s.queries.DeleteSnapshotsBefore(ctx, sqlcgen.DeleteSnapshotsBeforeParams{
			Before: snapshotsBefore, MaxRows: prunedAtOnce,
		})
	})
	rollups, rollupsErr := inParts(func() (int64, error) {
		return s.queries.DeleteRollupsBefore(ctx, sqlcgen.DeleteRollupsBeforeParams{
			Before: rollupsBefore, MaxRows: prunedAtOnce,
		})
	})

	return snapshots, rollups, errors.Join(snapshotsErr, rollupsErr)
}

// inParts deletes until less is left than fits into one part.
func inParts(remove func() (int64, error)) (int64, error) {
	var total int64

	for {
		removed, err := remove()
		total += removed

		if err != nil || removed < prunedAtOnce {
			return total, err
		}
	}
}

func int32Pointer(value *int) *int32 {
	if value == nil {
		return nil
	}

	small := int32(*value) //nolint:gosec // G115: milliseconds of a request with a timeout.

	return &small
}

func toSnapshot(kind domain.SourceKind, row sqlcgen.SnapshotsSinceRow) (domain.Snapshot, error) {
	snapshot := domain.Snapshot{
		ID:         row.ID,
		SourceKind: kind,
		SourceID:   row.SourceID,
		Status:     domain.Status(row.Status),
		RecordedAt: row.RecordedAt,
	}

	if row.LatencyMs != nil {
		latency := int(*row.LatencyMs)
		snapshot.LatencyMS = &latency
	}

	if err := json.Unmarshal(row.Metrics, &snapshot.Metrics); err != nil {
		return domain.Snapshot{}, fmt.Errorf("decode metrics: %w", err)
	}

	return snapshot, nil
}

func toRollup(row sqlcgen.TelemetryRollupsHourly) domain.Rollup {
	return domain.Rollup{
		SourceKind: domain.SourceKind(row.SourceKind),
		SourceID:   row.SourceID,
		Key:        row.MetricKey,
		Bucket:     row.Bucket,
		Avg:        row.AvgVal,
		Min:        row.MinVal,
		Max:        row.MaxVal,
		Count:      int(row.SampleCount),
	}
}

func toUptimeDay(row sqlcgen.UptimeDaily) domain.UptimeDay {
	return domain.UptimeDay{
		SourceKind:   domain.SourceKind(row.SourceKind),
		SourceID:     row.SourceID,
		Day:          row.Day.Time,
		Total:        int(row.SamplesTotal),
		OK:           int(row.SamplesOk),
		Degraded:     int(row.SamplesDegraded),
		Error:        int(row.SamplesError),
		LatencySumMS: row.LatencySumMs,
		LatencyCount: int(row.LatencyCount),
	}
}
