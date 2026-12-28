package storetest

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

func testBookmarks(t *testing.T, store ports.Store) {
	ctx := t.Context()

	add := func(title string, position int) domain.Bookmark {
		saved, err := store.CreateBookmark(ctx, domain.Bookmark{
			ID: uuid.New(), Group: "Media", Title: title, URL: "https://" + title + ".example.com",
			Description: "About " + title, Icon: "🎬", Position: position,
			Probe: domain.Probe{Type: domain.ProbeTCP, Target: "nas:22", IntervalSec: 90, TLSSkipVerify: true},
		})
		require.NoError(t, err)

		return saved
	}

	second, first := add("second", 1), add("first", 0)
	assert.False(t, first.CreatedAt.IsZero())

	_, err := store.CreateBookmark(ctx, first)
	require.Error(t, err, "one bookmark for each ID")

	listed, err := store.Bookmarks(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, []uuid.UUID{first.ID, second.ID}, []uuid.UUID{listed[0].ID, listed[1].ID})

	saved, err := store.Bookmark(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, first.Probe, saved.Probe)
	assert.Equal(t, "Media", saved.Group)
	assert.Equal(t, "🎬", saved.Icon)

	changed := first
	changed.Title, changed.Position, changed.Probe = "changed", 9, domain.Probe{Type: domain.ProbeNone, IntervalSec: 60}
	saved, err = store.UpdateBookmark(ctx, changed)
	require.NoError(t, err)
	assert.Equal(t, "changed", saved.Title)
	assert.Equal(t, changed.Probe, saved.Probe)
	assert.Equal(t, 0, saved.Position, "an update does not move it")

	require.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockBookmarks(ctx); err != nil {
			return err
		}

		return tx.PlaceBookmark(ctx, first.ID, "Tools", 5)
	}))

	saved, err = store.LockBookmark(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, "Tools", saved.Group)
	assert.Equal(t, 5, saved.Position)

	require.NoError(t, store.DeleteBookmark(ctx, first.ID))
	require.ErrorIs(t, store.DeleteBookmark(ctx, first.ID), domain.ErrNotFound)
	require.ErrorIs(t, store.PlaceBookmark(ctx, first.ID, "x", 0), domain.ErrNotFound)

	_, err = store.UpdateBookmark(ctx, first)
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = store.Bookmark(ctx, first.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = store.LockBookmark(ctx, first.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func testConnectors(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()

	connector, err := store.CreateConnector(ctx, domain.Connector{
		ID: uuid.New(), Kind: "proxmox", Name: "Home", Enabled: true,
		Config: json.RawMessage(`{"url":"https://pve.example.com"}`), SealedSecret: "v1:sealed", PollIntervalSec: 45,
	})
	require.NoError(t, err)
	assert.Equal(t, domain.StatusUnknown, connector.LastStatus)
	assert.Nil(t, connector.LastPolledAt)
	assert.True(t, connector.HasSecret())

	require.NoError(t, store.SetConnectorStatus(ctx, connector.ID, domain.StatusError, "refused", at))

	polled, err := store.Connector(ctx, connector.ID)
	require.NoError(t, err)
	assert.Equal(t, domain.StatusError, polled.LastStatus)
	assert.Equal(t, "refused", polled.LastError)
	assert.True(t, polled.LastPolledAt.Equal(at))
	assert.True(t, polled.UpdatedAt.Equal(connector.UpdatedAt), "a poll is not an update")

	changed := polled
	changed.Kind, changed.Name, changed.Enabled = "grafana", "Lab", false
	changed.Config, changed.SealedSecret, changed.PollIntervalSec = json.RawMessage(`{}`), "", 60
	changed.LastStatus = domain.StatusOK

	saved, err := store.UpdateConnector(ctx, changed)
	require.NoError(t, err)
	assert.Equal(t, domain.ConnectorKind("proxmox"), saved.Kind, "the kind stays")
	assert.Equal(t, "Lab", saved.Name)
	assert.False(t, saved.Enabled)
	assert.JSONEq(t, `{}`, string(saved.Config))
	assert.False(t, saved.HasSecret())
	assert.Equal(t, 60, saved.PollIntervalSec)
	assert.Equal(t, domain.StatusError, saved.LastStatus, "only a poll changes that")

	listed, err := store.Connectors(ctx)
	require.NoError(t, err)
	assert.Len(t, listed, 1)

	require.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockConnectors(ctx); err != nil {
			return err
		}

		if _, err := tx.LockConnector(ctx, connector.ID); err != nil {
			return err
		}

		return tx.DeleteConnector(ctx, connector.ID)
	}))

	require.ErrorIs(t, store.DeleteConnector(ctx, connector.ID), domain.ErrNotFound)

	names := []string{"a", "b", "c", "d", "e", "f"}

	require.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
		for _, name := range names {
			if _, err := tx.CreateConnector(ctx, domain.Connector{
				ID: uuid.New(), Kind: "proxmox", Name: name, Config: json.RawMessage(`{}`),
			}); err != nil {
				return err
			}
		}

		return nil
	}))

	listed, err = store.Connectors(ctx)
	require.NoError(t, err)

	for i, name := range names {
		assert.Equal(t, name, listed[i].Name, "in the order they were made, also within a transaction")
	}

	require.ErrorIs(t, store.SetConnectorStatus(ctx, connector.ID, domain.StatusOK, "", at), domain.ErrNotFound)

	_, err = store.UpdateConnector(ctx, connector)
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = store.Connector(ctx, connector.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func testWidgets(t *testing.T, store ports.Store) {
	ctx := t.Context()

	add := func(title string, position int, rect domain.GridRect) domain.Widget {
		widget, err := store.CreateWidget(ctx, domain.Widget{
			ID: uuid.New(), Kind: domain.WidgetBookmarks, Title: title, Config: json.RawMessage(`{"group":"Media"}`),
			BoardID: domain.DefaultBoard, Position: position,
		}.At(rect))
		require.NoError(t, err)

		return widget
	}

	second := add("second", 1, domain.GridRect{X: 5, Y: 0, W: 7, H: 12})
	first := add("first", 0, domain.GridRect{W: 5, H: 2})

	listed, err := store.Widgets(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, []uuid.UUID{first.ID, second.ID}, []uuid.UUID{listed[0].ID, listed[1].ID})
	assert.JSONEq(t, `{"group":"Media"}`, string(listed[0].Config))
	assert.Equal(t, domain.DefaultBoard, listed[1].BoardID)
	assert.Equal(t, domain.GridRect{X: 5, Y: 0, W: 7, H: 12}, listed[1].Rect())
	assert.Equal(t, 2, listed[1].ColSpan)

	place := domain.GridRect{X: 0, Y: 12, W: 12, H: 6}
	moved := first.At(place)
	moved.Title, moved.Position = "not stored", 7

	require.NoError(t, store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockWidgets(ctx); err != nil {
			return err
		}

		return tx.PlaceWidget(ctx, moved)
	}))

	changed := first
	changed.Title, changed.Config = "changed", json.RawMessage(`{}`)
	saved, err := store.UpdateWidget(ctx, changed)
	require.NoError(t, err)
	assert.Equal(t, "changed", saved.Title)
	assert.Equal(t, place, saved.Rect(), "an update does not move it")
	assert.Equal(t, 4, saved.ColSpan)
	assert.Equal(t, 7, saved.Position)
	assert.Equal(t, domain.DefaultBoard, saved.BoardID)

	for name, rect := range map[string]domain.GridRect{
		"left of the grid":  {X: -1, W: 4, H: 4},
		"above the grid":    {Y: -1, W: 4, H: 4},
		"right of the grid": {X: 9, W: 4, H: 4},
		"too narrow":        {W: 1, H: 4},
		"too wide":          {W: 13, H: 4},
		"too low":           {W: 4, H: 1},
		"too high":          {W: 4, H: 13},
	} {
		require.Error(t, store.PlaceWidget(ctx, first.At(rect)), name)

		bad := first.At(rect)
		bad.ID = uuid.New()
		_, err := store.CreateWidget(ctx, bad)
		require.Error(t, err, name)
	}

	require.NoError(t, store.DeleteWidget(ctx, first.ID))
	require.ErrorIs(t, store.DeleteWidget(ctx, first.ID), domain.ErrNotFound)
	require.ErrorIs(t, store.PlaceWidget(ctx, first), domain.ErrNotFound)

	_, err = store.UpdateWidget(ctx, first)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func addSnapshot(t *testing.T, store ports.Store, source uuid.UUID, latency *int, at time.Time) domain.Snapshot {
	t.Helper()

	snapshot := domain.Snapshot{
		SourceKind: domain.SourceBookmark, SourceID: source, Status: domain.StatusError,
		Payload: json.RawMessage(`{"reason":"refused"}`), RecordedAt: at,
	}

	if latency != nil {
		snapshot.Status, snapshot.LatencyMS = domain.StatusOK, latency
		snapshot.Metrics = map[string]float64{domain.MetricLatency: float64(*latency)}
	}

	saved, err := store.AddSnapshot(t.Context(), snapshot)
	require.NoError(t, err)
	assert.Positive(t, saved.ID)

	return saved
}

func testSnapshots(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()
	one, other, silent := uuid.New(), uuid.New(), uuid.New()
	twelve := 12

	oldest := addSnapshot(t, store, one, &twelve, at.Add(-2*time.Hour))
	middle := addSnapshot(t, store, one, &twelve, at.Add(-time.Hour))
	newest := addSnapshot(t, store, one, nil, at)
	alone := addSnapshot(t, store, other, &twelve, at.Add(-time.Minute))

	latest, err := store.LatestSnapshots(ctx, domain.SourceBookmark, []uuid.UUID{one, other, silent})
	require.NoError(t, err)
	require.Len(t, latest, 2)

	for _, snapshot := range latest {
		assert.Contains(t, []int64{newest.ID, alone.ID}, snapshot.ID)
		assert.Equal(t, domain.SourceBookmark, snapshot.SourceKind)
		assert.JSONEq(t, `{"reason":"refused"}`, string(snapshot.Payload))

		if snapshot.SourceID == one {
			assert.Nil(t, snapshot.LatencyMS)
			assert.Equal(t, domain.StatusError, snapshot.Status)
		} else {
			assert.Equal(t, 12, *snapshot.LatencyMS)
		}
	}

	for _, ids := range [][]uuid.UUID{{one, other}, {other, one}} {
		latest, err = store.LatestSnapshots(ctx, domain.SourceBookmark, ids)
		require.NoError(t, err)
		require.Len(t, latest, 2)

		for i, id := range ids {
			assert.Equal(t, id, latest[i].SourceID, "in the order asked for")
		}
	}

	latest, err = store.LatestSnapshots(ctx, domain.SourceConnector, []uuid.UUID{one})
	require.NoError(t, err)
	assert.Empty(t, latest, "another kind of source")

	recent, err := store.RecentSnapshots(ctx, domain.SourceBookmark, []uuid.UUID{one, other}, 2)
	require.NoError(t, err)
	assert.Equal(t, []int64{middle.ID, alone.ID, newest.ID}, idsOf(recent), "the oldest first")
	assert.Empty(t, recent[0].Payload)

	since, err := store.SnapshotsSince(ctx, domain.SourceBookmark, one, at.Add(-time.Hour))
	require.NoError(t, err)
	assert.Equal(t, []int64{middle.ID, newest.ID}, idsOf(since))
	assert.InDelta(t, 12, since[0].Metrics[domain.MetricLatency], 0)
	assert.True(t, since[1].RecordedAt.Equal(at))

	require.NoError(t, store.DeleteTelemetry(ctx, domain.SourceBookmark, one))

	since, err = store.SnapshotsSince(ctx, domain.SourceBookmark, one, oldest.RecordedAt)
	require.NoError(t, err)
	assert.Empty(t, since)

	since, err = store.SnapshotsSince(ctx, domain.SourceBookmark, other, oldest.RecordedAt)
	require.NoError(t, err)
	assert.Len(t, since, 1, "another source's stay")
}

func idsOf(snapshots []domain.Snapshot) []int64 {
	ids := make([]int64, len(snapshots))
	for i, snapshot := range snapshots {
		ids[i] = snapshot.ID
	}

	return ids
}

func testRollups(t *testing.T, store ports.Store) {
	ctx, source := t.Context(), uuid.New()
	hour := now().Truncate(time.Hour)

	add := func(samples ...domain.MetricSample) {
		require.NoError(t, store.AddToRollups(ctx, domain.SourceConnector, source, samples))
	}

	add()
	// Three of the same hour in one call, and one more in another.
	add(
		domain.MetricSample{Key: "cpu", Value: 10, RecordedAt: hour.Add(time.Minute)},
		domain.MetricSample{Key: "cpu", Value: 30, RecordedAt: hour.Add(59 * time.Minute)},
		domain.MetricSample{Key: "cpu", Value: 50, RecordedAt: hour},
		domain.MetricSample{Key: "cpu", Value: 7, RecordedAt: hour.Add(-time.Second)},
		domain.MetricSample{Key: "memory", Value: -1.5, RecordedAt: hour},
	)
	add(domain.MetricSample{Key: "cpu", Value: 2, RecordedAt: hour.Add(2 * time.Minute)})

	rollups, err := store.RollupsSince(ctx, domain.SourceConnector, source, hour.Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, rollups, 3)

	assert.InDelta(t, 7, rollups[0].Avg, 0)
	assert.True(t, rollups[0].Bucket.Equal(hour.Add(-time.Hour)), "the oldest first")

	cpu := rollups[1]
	assert.Equal(t, "cpu", cpu.Key)
	assert.True(t, cpu.Bucket.Equal(hour))
	assert.InDelta(t, 23, cpu.Avg, 1e-9)
	assert.InDelta(t, 2, cpu.Min, 0)
	assert.InDelta(t, 50, cpu.Max, 0)
	assert.Equal(t, 4, cpu.Count)

	assert.InDelta(t, -1.5, rollups[2].Avg, 0)

	rollups, err = store.RollupsSince(ctx, domain.SourceConnector, source, hour)
	require.NoError(t, err)
	assert.Len(t, rollups, 2)

	other, silent := uuid.New(), uuid.New()
	require.NoError(t, store.AddToRollups(ctx, domain.SourceConnector, other, []domain.MetricSample{
		{Key: "cpu", Value: 4, RecordedAt: hour},
	}))

	ids := []uuid.UUID{source, other, silent}

	means, err := store.RollupMeans(ctx, domain.SourceConnector, ids, "cpu", hour.Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, means, 2, "nothing is not the same as zero")
	assert.InDelta(t, 19.8, means[source], 1e-9, "every value counts for the same, not every hour")
	assert.InDelta(t, 4, means[other], 0)

	means, err = store.RollupMeans(ctx, domain.SourceConnector, ids[:1], "cpu", hour)
	require.NoError(t, err)
	assert.Len(t, means, 1)
	assert.InDelta(t, 23, means[source], 1e-9)

	means, err = store.RollupMeans(ctx, domain.SourceBookmark, ids, "cpu", hour)
	require.NoError(t, err)
	assert.Empty(t, means, "another kind of source")

	require.NoError(t, store.DeleteTelemetry(ctx, domain.SourceConnector, source))

	rollups, err = store.RollupsSince(ctx, domain.SourceConnector, source, hour.Add(-time.Hour))
	require.NoError(t, err)
	assert.Empty(t, rollups)
}

func testRollupRace(t *testing.T, store ports.Store) {
	ctx, source, hour := t.Context(), uuid.New(), now().Truncate(time.Hour)

	var group sync.WaitGroup

	for value := range contenders {
		group.Go(func() {
			assert.NoError(t, store.AddToRollups(ctx, domain.SourceBookmark, source, []domain.MetricSample{
				{Key: "b", Value: float64(value), RecordedAt: hour}, {Key: "a", Value: float64(value), RecordedAt: hour},
			}))
		})
	}

	group.Wait()

	rollups, err := store.RollupsSince(ctx, domain.SourceBookmark, source, hour)
	require.NoError(t, err)
	require.Len(t, rollups, 2)

	for _, rollup := range rollups {
		assert.Equal(t, contenders, rollup.Count, "no value is lost")
		assert.InDelta(t, float64(contenders-1)/2, rollup.Avg, 1e-9)
		assert.InDelta(t, 0, rollup.Min, 0)
		assert.InDelta(t, contenders-1, rollup.Max, 0)
	}
}

func testRetention(t *testing.T, store ports.Store) {
	ctx, at, source := t.Context(), now(), uuid.New()
	snapshotsBefore, rollupsBefore := at.Add(-domain.SnapshotRetention), at.Add(-domain.RollupRetention)
	twelve := 12

	addSnapshot(t, store, source, &twelve, snapshotsBefore.Add(-time.Second))
	addSnapshot(t, store, source, &twelve, snapshotsBefore.Add(-30*24*time.Hour))
	kept := addSnapshot(t, store, source, &twelve, snapshotsBefore.Add(time.Second))
	recent := addSnapshot(t, store, source, &twelve, at)

	for _, recorded := range []time.Time{
		rollupsBefore.Add(-2 * time.Hour), rollupsBefore.Add(2 * time.Hour), snapshotsBefore.Add(-time.Hour), at,
	} {
		require.NoError(t, store.AddToRollups(ctx, domain.SourceBookmark, source, []domain.MetricSample{
			{Key: domain.MetricLatency, Value: 12, RecordedAt: recorded},
		}))
	}

	snapshots, rollups, err := store.PruneTelemetry(ctx, snapshotsBefore, rollupsBefore)
	require.NoError(t, err)
	assert.EqualValues(t, 2, snapshots)
	assert.EqualValues(t, 1, rollups)

	leftSnapshots, err := store.SnapshotsSince(ctx, domain.SourceBookmark, source, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, []int64{kept.ID, recent.ID}, idsOf(leftSnapshots))

	leftRollups, err := store.RollupsSince(ctx, domain.SourceBookmark, source, time.Time{})
	require.NoError(t, err)
	require.Len(t, leftRollups, 3, "hours outlive the snapshots they are made of")

	for _, rollup := range leftRollups {
		assert.False(t, rollup.Bucket.Before(rollupsBefore))
	}

	snapshots, rollups, err = store.PruneTelemetry(ctx, snapshotsBefore, rollupsBefore)
	require.NoError(t, err)
	assert.Zero(t, snapshots+rollups)
}
