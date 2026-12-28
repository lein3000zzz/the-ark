package storetest

import (
	"encoding/json"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

func testProbeAssertions(t *testing.T, store ports.Store) {
	ctx, limit := t.Context(), 250

	plain, err := store.CreateBookmark(ctx, domain.Bookmark{ID: uuid.New(), Title: "plain", Probe: domain.Probe{Type: domain.ProbeHTTP}})
	require.NoError(t, err)
	assert.Equal(t, domain.ProbeAssertions{}, plain.ProbeAssertions)

	full := domain.ProbeAssertions{
		ExpectedStatuses: []int{200, 401}, BodyContains: "<b>ok</b>", BodyNotContains: "error", JSONPath: "db.healthy",
		JSONOp: domain.JSONEq, JSONValue: "true", HeaderName: "Server", HeaderContains: "nginx", MaxLatencyMS: &limit,
	}

	picky, err := store.CreateBookmark(ctx, domain.Bookmark{
		ID: uuid.New(), Title: "picky", Position: 1, Probe: domain.Probe{Type: domain.ProbeHTTP}, ProbeAssertions: full,
	})
	require.NoError(t, err)
	assert.Equal(t, full, picky.ProbeAssertions)

	listed, err := store.Bookmarks(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, []domain.ProbeAssertions{{}, full}, []domain.ProbeAssertions{listed[0].ProbeAssertions, listed[1].ProbeAssertions})

	locked, err := store.LockBookmark(ctx, picky.ID)
	require.NoError(t, err)
	assert.Equal(t, full, locked.ProbeAssertions)

	require.NoError(t, store.PlaceBookmark(ctx, picky.ID, "Tools", 0))

	saved, err := store.Bookmark(ctx, picky.ID)
	require.NoError(t, err)
	assert.Equal(t, full, saved.ProbeAssertions, "moving it does not change them")

	picky.ProbeAssertions = domain.ProbeAssertions{ExpectedStatuses: []int{}}
	changed, err := store.UpdateBookmark(ctx, picky)
	require.NoError(t, err)
	assert.Equal(t, domain.ProbeAssertions{}, changed.ProbeAssertions)
}

func testSnapshotPages(t *testing.T, store ports.Store) {
	ctx, at, source := t.Context(), now(), uuid.New()

	add := func(kind domain.SourceKind, id uuid.UUID, number int, recorded time.Time) int64 {
		saved, err := store.AddSnapshot(ctx, domain.Snapshot{
			SourceKind: kind, SourceID: id, Status: domain.StatusOK, RecordedAt: recorded, LatencyMS: &number,
			Payload: json.RawMessage(`{"number":` + strconv.Itoa(number) + `}`), Metrics: map[string]float64{"number": float64(number)},
		})
		require.NoError(t, err)

		return saved.ID
	}

	// Four at the same time, so that a page ends between them, and one that was stored late.
	want := make([]int64, 7)
	want[6] = add(domain.SourceConnector, source, 6, at.Add(time.Minute))

	for i := range 4 {
		want[2+i] = add(domain.SourceConnector, source, 2+i, at)
	}

	want[0] = add(domain.SourceConnector, source, 0, at.Add(-time.Hour))
	want[1] = add(domain.SourceConnector, source, 1, at.Add(-time.Minute))

	add(domain.SourceConnector, uuid.New(), 9, at)
	add(domain.SourceBookmark, source, 9, at)

	for _, limit := range []int{1, 2, 3, 4, 7, 100} {
		var (
			got   []int64
			after time.Time
			last  int64
		)

		for range len(want) + 1 {
			page, err := store.SnapshotPage(ctx, domain.SourceConnector, source, after, last, limit)
			require.NoError(t, err)
			require.LessOrEqual(t, len(page), limit)

			if len(page) == 0 {
				break
			}

			got = append(got, idsOf(page)...)
			after, last = page[len(page)-1].RecordedAt, page[len(page)-1].ID
		}

		assert.Equal(t, want, got, "each one once, the oldest first, %d at a time", limit)
	}

	page, err := store.SnapshotPage(ctx, domain.SourceConnector, source, at, want[4], 1)
	require.NoError(t, err)
	require.Len(t, page, 1)
	assert.Equal(t, want[5], page[0].ID)
	assert.JSONEq(t, `{"number":5}`, string(page[0].Payload))
	assert.InDelta(t, 5, page[0].Metrics["number"], 0)
	assert.Equal(t, 5, *page[0].LatencyMS)
	assert.Equal(t, domain.SourceConnector, page[0].SourceKind)
	assert.Equal(t, source, page[0].SourceID)
	assert.Equal(t, domain.StatusOK, page[0].Status)
	assert.True(t, page[0].RecordedAt.Equal(at))
}

func testUptime(t *testing.T, store ports.Store) {
	ctx, source, other := t.Context(), uuid.New(), uuid.New()
	midnight := time.Date(2026, time.March, 2, 0, 0, 0, 0, time.UTC)
	// There it is the day before at midnight in UTC.
	west := time.FixedZone("west", -8*60*60)
	ten, thirty := 10, 30

	for _, seen := range []struct {
		status  domain.Status
		latency *int
		at      time.Time
	}{
		{domain.StatusOK, &ten, midnight},
		{domain.StatusOK, &thirty, midnight.Add(time.Hour).In(west)},
		{domain.StatusDegraded, &ten, midnight.Add(12 * time.Hour)},
		{domain.StatusError, nil, midnight.Add(24*time.Hour - time.Microsecond)},
		{domain.StatusUnknown, nil, midnight.Add(time.Minute)},
		{domain.StatusError, nil, midnight.Add(-time.Microsecond)},
		{domain.StatusOK, &ten, midnight.Add(48 * time.Hour)},
	} {
		require.NoError(t, store.AddToUptime(ctx, domain.Snapshot{
			SourceKind: domain.SourceBookmark, SourceID: source, Status: seen.status, LatencyMS: seen.latency, RecordedAt: seen.at,
		}))
	}

	for _, snapshot := range []domain.Snapshot{
		{SourceKind: domain.SourceBookmark, SourceID: other}, {SourceKind: domain.SourceConnector, SourceID: source},
	} {
		snapshot.Status, snapshot.RecordedAt = domain.StatusOK, midnight
		require.NoError(t, store.AddToUptime(ctx, snapshot))
	}

	days := []domain.UptimeDay{
		{Day: midnight.Add(-24 * time.Hour), Total: 1, Error: 1},
		{Day: midnight, Total: 5, OK: 2, Degraded: 1, Error: 1, LatencySumMS: 50, LatencyCount: 3},
		{Day: midnight.Add(48 * time.Hour), Total: 1, OK: 1, LatencySumMS: 10, LatencyCount: 1},
	}
	for i := range days {
		days[i].SourceKind, days[i].SourceID = domain.SourceBookmark, source
	}

	for name, test := range map[string]struct {
		since time.Time
		want  []domain.UptimeDay
	}{
		"all":                             {want: days},
		"since a day":                     {since: midnight, want: days[1:]},
		"since a time on it":              {since: midnight.Add(23 * time.Hour), want: days[1:]},
		"since a time in another zone":    {since: midnight.Add(time.Hour).In(west), want: days[1:]},
		"since one on which nothing came": {since: midnight.Add(24 * time.Hour), want: days[2:]},
		"since later":                     {since: midnight.Add(72 * time.Hour), want: []domain.UptimeDay{}},
	} {
		got, err := store.UptimeDays(ctx, domain.SourceBookmark, source, test.since)
		require.NoError(t, err, name)
		assert.Equal(t, test.want, utc(got), name)
	}

	_, _, err := store.PruneTelemetry(ctx, midnight.Add(1000*time.Hour), midnight.Add(1000*time.Hour))
	require.NoError(t, err)

	got, err := store.UptimeDays(ctx, domain.SourceBookmark, source, time.Time{})
	require.NoError(t, err)
	assert.Len(t, got, 3, "the days outlive the rest")

	require.NoError(t, store.DeleteTelemetry(ctx, domain.SourceBookmark, source))

	for _, left := range []struct {
		kind domain.SourceKind
		id   uuid.UUID
		want int
	}{{domain.SourceBookmark, source, 0}, {domain.SourceBookmark, other, 1}, {domain.SourceConnector, source, 1}} {
		got, err := store.UptimeDays(ctx, left.kind, left.id, time.Time{})
		require.NoError(t, err)
		assert.Len(t, got, left.want, "only those of the source are removed")
	}
}

func testUptimeRace(t *testing.T, store ports.Store) {
	ctx, at, source := t.Context(), now(), uuid.New()

	var group sync.WaitGroup

	for latency := range contenders {
		group.Go(func() {
			assert.NoError(t, store.AddToUptime(ctx, domain.Snapshot{
				SourceKind: domain.SourceBookmark, SourceID: source, Status: domain.StatusOK, LatencyMS: &latency, RecordedAt: at,
			}))
		})
	}

	group.Wait()

	days, err := store.UptimeDays(ctx, domain.SourceBookmark, source, at)
	require.NoError(t, err)
	require.Len(t, days, 1)
	assert.Equal(t, contenders, days[0].Total, "none is lost")
	assert.Equal(t, contenders, days[0].OK)
	assert.Equal(t, contenders, days[0].LatencyCount)
	assert.InDelta(t, contenders*(contenders-1)/2, days[0].LatencySumMS, 0)
}
