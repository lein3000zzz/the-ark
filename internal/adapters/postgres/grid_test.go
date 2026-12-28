package postgres_test

import (
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/widgets"
	"github.com/lein3000zzz/the-ark/internal/plugintest"
)

// beforeTheGrid is the last migration of version 0.2.0.
const beforeTheGrid = 4

// What version 0.2.0 sends to the database.
const (
	oldCreate = "INSERT INTO dashboard_widgets (id, kind, title, config, col_span, position) VALUES ($1, $2, $3, '{}', $4, $5)"
	oldPlace  = "UPDATE dashboard_widgets SET col_span = $2, position = $3 WHERE id = $1"
	oldList   = "SELECT id, kind, title, config, col_span, position, created_at, updated_at FROM dashboard_widgets"
)

// openOld makes a database as version 0.2.0 leaves it.
func openOld(t *testing.T) *postgres.DB {
	t.Helper()

	db := openBare(t)
	conn := stdlib.OpenDBFromPool(db.Pool())

	t.Cleanup(func() { _ = conn.Close() })

	provider, err := goose.NewProvider(goose.DialectPostgres, conn, os.DirFS("migrations"))
	require.NoError(t, err)

	_, err = provider.UpTo(t.Context(), beforeTheGrid)
	require.NoError(t, err)

	return db
}

type oldWidget struct {
	kind     string
	colSpan  int
	position int
}

func addOld(t *testing.T, db *postgres.DB, widget oldWidget) uuid.UUID {
	t.Helper()

	id := uuid.New()
	_, err := db.Pool().Exec(t.Context(), oldCreate, id, widget.kind, widget.kind, widget.colSpan, widget.position)
	require.NoError(t, err)

	return id
}

func TestWidgetsOfOlderVersionsArePutOnTheGrid(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		widgets []oldWidget
		want    []domain.GridRect
	}{
		"none": {},
		"what a new installation had": {
			widgets: []oldWidget{{"system_health", 1, 0}, {"bookmarks", 3, 1}},
			want:    []domain.GridRect{{X: 0, Y: 0, W: 3, H: 3}, {X: 3, Y: 0, W: 9, H: 4}},
		},
		"rows that are not full, and positions with gaps": {
			widgets: []oldWidget{
				{"bookmarks", 2, 8}, {"system_health", 1, 2}, {"grafana_alerts", 4, 5}, {"connector_summary", 1, 11}, {"bookmarks", 3, 9},
			},
			want: []domain.GridRect{
				{X: 0, Y: 7, W: 6, H: 4}, {X: 0, Y: 0, W: 3, H: 3}, {X: 0, Y: 3, W: 12, H: 4}, {X: 9, Y: 7, W: 3, H: 4},
				{X: 0, Y: 11, W: 9, H: 4},
			},
		},
		"the same position twice": {
			widgets: []oldWidget{{"bookmarks", 4, 0}, {"bookmarks", 4, 0}, {"bookmarks", 1, 0}},
			want:    []domain.GridRect{{X: 0, Y: 0, W: 12, H: 4}, {X: 0, Y: 4, W: 12, H: 4}, {X: 0, Y: 8, W: 3, H: 4}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			db := openOld(t)
			ids := make([]uuid.UUID, len(test.widgets))

			for i, widget := range test.widgets {
				ids[i] = addOld(t, db, widget)
			}

			_, err := db.Migrate(t.Context())
			require.NoError(t, err)

			stored, err := db.Store().Widgets(t.Context())
			require.NoError(t, err)
			require.Len(t, stored, len(ids))

			byID := map[uuid.UUID]domain.Widget{}
			for i, widget := range stored {
				byID[widget.ID] = widget

				require.NoError(t, widget.Rect().Validate())
				assert.Equal(t, domain.DefaultBoard, widget.BoardID)

				for _, other := range stored[:i] {
					assert.False(t, widget.Rect().Overlaps(other.Rect()), "%v and %v", widget.Rect(), other.Rect())
				}
			}

			for i, id := range ids {
				assert.Equal(t, test.want[i], byID[id].Rect(), i)
				assert.Equal(t, test.widgets[i].colSpan, byID[id].ColSpan, "what the version before goes by stays")
				assert.Equal(t, test.widgets[i].position, byID[id].Position)
			}

			// It is the layout that a file of that version gets, and it is left as it is.
			places := map[uuid.UUID]domain.GridRect{}
			for _, widget := range domain.RestoreGrid(stored) {
				places[widget.ID] = widget.Rect()
			}

			for i, id := range ids {
				assert.Equal(t, test.want[i], places[id], i)
			}
		})
	}
}

// After a failed update version 0.2.0 runs on the new schema, and later the new version once more.
func TestTheVersionBeforeRunsOnTheGrid(t *testing.T) {
	t.Parallel()

	ctx, db := t.Context(), openEmpty(t)
	service := widgets.New(db.Store(), plugintest.Registry(t), events.New())

	first, err := service.List(ctx)
	require.NoError(t, err)

	added := addOld(t, db, oldWidget{"bookmarks", 4, 2})

	_, err = db.Pool().Exec(ctx, oldPlace, first[0].ID, 2, 3)
	require.NoError(t, err)

	rows, err := db.Pool().Query(ctx, oldList)
	require.NoError(t, err)
	rows.Close()
	require.NoError(t, rows.Err())

	list, err := service.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 3)

	for i, want := range []struct {
		id   uuid.UUID
		rect domain.GridRect
	}{
		{first[1].ID, domain.GridRect{X: 0, Y: 0, W: 9, H: 4}},
		{added, domain.GridRect{X: 0, Y: 4, W: 12, H: 4}},
		{first[0].ID, domain.GridRect{X: 0, Y: 8, W: 6, H: 3}},
	} {
		assert.Equal(t, want.id, list[i].ID)
		assert.Equal(t, want.rect, list[i].Rect())
	}

	// The next change stores it as it looks.
	require.NoError(t, service.Delete(ctx, added))

	stored, err := db.Store().Widgets(ctx)
	require.NoError(t, err)
	assert.Equal(t, []domain.GridRect{{X: 0, Y: 0, W: 9, H: 4}, {X: 0, Y: 4, W: 6, H: 3}},
		[]domain.GridRect{stored[0].Rect(), stored[1].Rect()})
}
