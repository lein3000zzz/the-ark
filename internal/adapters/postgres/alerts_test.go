package postgres_test

import (
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// beforeAlerts is the last migration before the one that brings the alerts.
const beforeAlerts = 5

// What version 0.2.0 sends to the database about bookmarks and measurements. What it sends about the
// dashboard is in grid_test.go.
const (
	oldBookmarkColumns = `id, group_name, title, url, description, icon, probe_type, probe_target, probe_interval_sec,
		probe_tls_skip_verify, position, created_at, updated_at`
	oldCreateBookmark = `INSERT INTO bookmarks (
			id, group_name, title, url, description, icon,
			probe_type, probe_target, probe_interval_sec, probe_tls_skip_verify, position
		)
		VALUES ($1, 'Media', $2, 'https://nas.example.com', '', '', 'http', '', 60, false, $3)
		RETURNING ` + oldBookmarkColumns
	oldUpdateBookmark = `UPDATE bookmarks
		SET group_name = 'Tools', title = $2, url = 'https://nas.example.com', description = '', icon = '', probe_type = 'http',
			probe_target = '', probe_interval_sec = 90, probe_tls_skip_verify = true, updated_at = now()
		WHERE id = $1
		RETURNING ` + oldBookmarkColumns
	oldListBookmarks  = "SELECT " + oldBookmarkColumns + " FROM bookmarks ORDER BY position, created_at, id"
	oldPlaceBookmark  = "UPDATE bookmarks SET group_name = $2, position = $3 WHERE id = $1"
	oldDeleteBookmark = "DELETE FROM bookmarks WHERE id = $1"
	oldAddSnapshot    = `INSERT INTO telemetry_snapshots (source_kind, source_id, status, latency_ms, payload, metrics, recorded_at)
		VALUES ('bookmark', $1, 'ok', 12, '{}', '{}', now())
		RETURNING id`
)

// provider steps through the migrations of a database.
func provider(t *testing.T, db *postgres.DB) *goose.Provider {
	t.Helper()

	conn := stdlib.OpenDBFromPool(db.Pool())
	t.Cleanup(func() { _ = conn.Close() })

	steps, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	require.NoError(t, err)

	return steps
}

func exec(t *testing.T, db *postgres.DB, statement string, args ...any) {
	t.Helper()

	tag, err := db.Pool().Exec(t.Context(), statement, args...)
	require.NoError(t, err)
	require.EqualValues(t, 1, tag.RowsAffected())
}

func TestAlertsAreAddedToWhatIsThere(t *testing.T) {
	t.Parallel()

	ctx, db, id := t.Context(), openBare(t), uuid.New()
	steps := provider(t, db)

	_, err := steps.UpTo(ctx, beforeAlerts)
	require.NoError(t, err)

	exec(t, db, oldCreateBookmark, id, "NAS", 3)
	exec(t, db, oldAddSnapshot, id)

	widget := addOld(t, db, oldWidget{"bookmarks", 2, 0})

	applied, err := db.Migrate(ctx)
	require.NoError(t, err)
	assert.Contains(t, applied, int64(beforeAlerts+1))

	store := db.Store()

	bookmark, err := store.Bookmark(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "NAS", bookmark.Title)
	assert.Equal(t, 3, bookmark.Position)
	assert.Equal(t, domain.ProbeAssertions{}, bookmark.ProbeAssertions, "nothing is expected until someone says so")

	page, err := store.SnapshotPage(ctx, domain.SourceBookmark, id, time.Time{}, 0, 10)
	require.NoError(t, err)
	assert.Len(t, page, 1)

	widgets, err := store.Widgets(ctx)
	require.NoError(t, err)
	require.Len(t, widgets, 1)
	assert.Equal(t, widget, widgets[0].ID)

	rules, err := store.AlertRules(ctx)
	require.NoError(t, err)
	assert.Empty(t, rules)

	// And back, which leaves what was there before.
	_, err = steps.DownTo(ctx, beforeAlerts)
	require.NoError(t, err)
	exec(t, db, oldUpdateBookmark, id, "changed")
}

// After a failed update version 0.2.0 runs on the new schema, and later the new version once more.
func TestTheVersionBeforeRunsWithAlerts(t *testing.T) {
	t.Parallel()

	ctx, db, limit := t.Context(), openEmpty(t), 250
	store := db.Store()

	picky, err := store.CreateBookmark(ctx, domain.Bookmark{
		ID: uuid.New(), Title: "picky", Probe: domain.Probe{Type: domain.ProbeHTTP, IntervalSec: 60},
		ProbeAssertions: domain.ProbeAssertions{MaxLatencyMS: &limit},
	})
	require.NoError(t, err)

	added, gone := uuid.New(), uuid.New()
	exec(t, db, oldCreateBookmark, added, "added", 1)
	exec(t, db, oldCreateBookmark, gone, "gone", 2)
	exec(t, db, oldUpdateBookmark, picky.ID, "changed")
	exec(t, db, oldPlaceBookmark, picky.ID, "Media", 5)
	exec(t, db, oldDeleteBookmark, gone)
	exec(t, db, oldAddSnapshot, added)

	widget := addOld(t, db, oldWidget{"bookmarks", 2, 0})
	exec(t, db, oldPlace, widget, 3, 1)

	for _, list := range []string{oldListBookmarks, oldList} {
		rows, err := db.Pool().Query(ctx, list)
		require.NoError(t, err)
		rows.Close()
		require.NoError(t, rows.Err())
	}

	listed, err := store.Bookmarks(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, added, listed[0].ID)
	assert.Equal(t, domain.ProbeAssertions{}, listed[0].ProbeAssertions)
	assert.Equal(t, "changed", listed[1].Title)
	assert.Equal(t, picky.ProbeAssertions, listed[1].ProbeAssertions, "it leaves alone what it does not know")
}
