package widgets_test

import (
	"encoding/json"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/widgets"
	"github.com/lein3000zzz/the-ark/internal/memstore"
	"github.com/lein3000zzz/the-ark/internal/plugintest"
)

func kinds(list []domain.Widget) []domain.WidgetKind {
	all := make([]domain.WidgetKind, len(list))
	for i, widget := range list {
		all[i] = widget.Kind
	}

	return all
}

func draft(widget domain.Widget) domain.WidgetDraft { return domain.WidgetDraft{Widget: widget} }

func TestFirstWidgets(t *testing.T) {
	t.Parallel()

	service := widgets.New(memstore.New(), plugintest.Registry(t), events.New())

	var group sync.WaitGroup

	for range 8 {
		group.Go(func() {
			list, err := service.List(t.Context())
			if assert.NoError(t, err) {
				assert.Equal(t, []domain.WidgetKind{domain.WidgetSystemHealth, domain.WidgetBookmarks}, kinds(list))
			}
		})
	}

	group.Wait()

	list, err := service.List(t.Context())
	require.NoError(t, err)

	for _, widget := range list {
		require.NoError(t, service.Delete(t.Context(), widget.ID))
	}

	list, err = service.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, list, "whoever removes all of them wants none")
}

func TestLayout(t *testing.T) {
	t.Parallel()

	hub := events.New()
	service := widgets.New(memstore.New(), plugintest.Registry(t), hub)

	list, err := service.List(t.Context())
	require.NoError(t, err)

	added, err := service.Create(t.Context(), draft(domain.Widget{Kind: domain.WidgetConnectorSummary, Title: "Connectors"}))
	require.NoError(t, err)
	assert.Equal(t, 1, added.ColSpan)

	queue := hub.Subscribe(t.Context())
	wide, tooWide := 4, 5

	require.NoError(t, service.Reorder(t.Context(), []domain.WidgetPlace{{ID: added.ID, ColSpan: &wide}, {ID: list[1].ID}}))
	assert.Equal(t, domain.EventWidgetChanged, (<-queue).Kind)

	list, err = service.List(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.WidgetKind{
		domain.WidgetConnectorSummary, domain.WidgetBookmarks, domain.WidgetSystemHealth,
	}, kinds(list))
	assert.Equal(t, 4, list[0].ColSpan)
	assert.Equal(t, 3, list[1].ColSpan, "it keeps the width it had")

	require.Error(t, service.Reorder(t.Context(), []domain.WidgetPlace{{ID: list[2].ID}, {ID: added.ID, ColSpan: &tooWide}}))
	require.ErrorIs(t, service.Reorder(t.Context(), []domain.WidgetPlace{{ID: list[2].ID}, {ID: uuid.New()}}), domain.ErrNotFound)

	after, err := service.List(t.Context())
	require.NoError(t, err)
	assert.Equal(t, list, after, "all of it or nothing")
}

func TestUpdate(t *testing.T) {
	t.Parallel()

	service := widgets.New(memstore.New(), plugintest.Registry(t), events.New())

	list, err := service.List(t.Context())
	require.NoError(t, err)

	widget, err := service.Update(t.Context(), draft(domain.Widget{
		ID: list[1].ID, Title: "Media", ColSpan: 2, Config: json.RawMessage(`{"group": "Media"}`),
	}))
	require.NoError(t, err)
	assert.Equal(t, domain.WidgetBookmarks, widget.Kind)
	assert.JSONEq(t, `{"group":"Media"}`, string(widget.Config))

	_, err = service.Update(t.Context(), draft(domain.Widget{ID: uuid.New(), Title: "x", ColSpan: 1}))
	require.ErrorIs(t, err, domain.ErrNotFound)
	require.ErrorIs(t, service.Delete(t.Context(), uuid.New()), domain.ErrNotFound)

	for name, bad := range map[string]domain.Widget{
		"unknown kind": {Kind: "clock", Title: "x"},
		"no title":     {Kind: domain.WidgetBookmarks},
		"too wide":     {Kind: domain.WidgetBookmarks, Title: "x", ColSpan: 5},
		"no object":    {Kind: domain.WidgetBookmarks, Title: "x", Config: json.RawMessage(`[1]`)},
	} {
		var invalid *domain.InvalidError

		_, err := service.Create(t.Context(), draft(bad))
		require.ErrorAs(t, err, &invalid, name)
	}
}

func cell(value int) *int { return &value }

func wish(x, y, w, h int) domain.GridWish { return domain.GridWish{X: &x, Y: &y, W: &w, H: &h} }

func rects(list []domain.Widget) []domain.GridRect {
	all := make([]domain.GridRect, len(list))
	for i, widget := range list {
		all[i] = widget.Rect()
	}

	return all
}

func TestGrid(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	service := widgets.New(memstore.New(), plugintest.Registry(t), events.New())

	places := func() []domain.GridRect {
		list, err := service.List(ctx)
		require.NoError(t, err)

		for i, widget := range list {
			assert.Equal(t, i, widget.Position)
			assert.Equal(t, domain.ColSpanOf(widget.GridW), widget.ColSpan)
			assert.Equal(t, domain.DefaultBoard, widget.BoardID)
		}

		return rects(list)
	}

	require.Equal(t, []domain.GridRect{{X: 0, Y: 0, W: 3, H: 3}, {X: 3, Y: 0, W: 9, H: 4}}, places())

	first, err := service.List(ctx)
	require.NoError(t, err)

	health, links := first[0].ID, first[1].ID

	// The size is that of its kind, and the place the first that has room for it.
	added, err := service.Create(ctx, draft(domain.Widget{Kind: domain.WidgetBookmarks, Title: "More"}))
	require.NoError(t, err)
	assert.Equal(t, domain.GridRect{X: 0, Y: 4, W: 6, H: 4}, added.Rect())
	assert.Equal(t, 2, added.Position)

	// Where it is wanted, the others make room.
	top, err := service.Create(ctx, domain.WidgetDraft{
		Widget: domain.Widget{Kind: domain.WidgetBookmarks, Title: "Top"}, Grid: wish(0, 0, 12, 2),
	})
	require.NoError(t, err)
	assert.Equal(t, 0, top.Position)
	assert.Equal(t, 4, top.ColSpan)
	assert.Equal(t, []domain.GridRect{
		{X: 0, Y: 0, W: 12, H: 2}, {X: 0, Y: 2, W: 3, H: 3}, {X: 3, Y: 2, W: 9, H: 4}, {X: 0, Y: 6, W: 6, H: 4},
	}, places())

	// The gap that a widget leaves is closed.
	require.NoError(t, service.Delete(ctx, top.ID))
	assert.Equal(t, []domain.GridRect{{X: 0, Y: 0, W: 3, H: 3}, {X: 3, Y: 0, W: 9, H: 4}, {X: 0, Y: 4, W: 6, H: 4}}, places())

	layout := []domain.WidgetPlace{
		{ID: links, Grid: wish(0, 0, 7, 5)}, {ID: health, Grid: wish(7, 0, 5, 2)}, {ID: added.ID, Grid: wish(7, 2, 5, 3)},
	}
	require.NoError(t, service.Reorder(ctx, layout))

	want := []domain.GridRect{{X: 0, Y: 0, W: 7, H: 5}, {X: 7, Y: 0, W: 5, H: 2}, {X: 7, Y: 2, W: 5, H: 3}}
	assert.Equal(t, want, places())

	// What says nothing new about the layout leaves it alone.
	require.NoError(t, service.Reorder(ctx, nil))
	require.NoError(t, service.Reorder(ctx, []domain.WidgetPlace{{ID: links, ColSpan: cell(2)}}))

	renamed, err := service.Update(ctx, draft(domain.Widget{ID: links, Title: "Renamed", ColSpan: 2}))
	require.NoError(t, err)
	assert.Equal(t, want[0], renamed.Rect())
	assert.Equal(t, want, places())

	// One widget by itself.
	higher, err := service.Update(ctx, domain.WidgetDraft{
		Widget: domain.Widget{ID: health, Title: "Health"}, Grid: domain.GridWish{H: cell(6)},
	})
	require.NoError(t, err)
	assert.Equal(t, domain.GridRect{X: 7, Y: 0, W: 5, H: 6}, higher.Rect())
	assert.Equal(t, domain.GridRect{X: 7, Y: 6, W: 5, H: 3}, places()[2])

	narrow, err := service.Update(ctx, draft(domain.Widget{ID: links, Title: "Renamed", ColSpan: 1}))
	require.NoError(t, err)
	assert.Equal(t, 3, narrow.GridW)

	before := places()

	for name, bad := range map[string][]domain.WidgetPlace{
		"out of the grid": {{ID: health, Grid: wish(0, 0, 4, 4)}, {ID: links, Grid: domain.GridWish{X: cell(11)}}},
		"too narrow":      {{ID: links, Grid: domain.GridWish{W: cell(1)}}},
		"twice":           {{ID: links, Grid: wish(0, 0, 4, 4)}, {ID: links, Grid: wish(4, 0, 4, 4)}},
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, service.Reorder(ctx, bad), &invalid, name)
	}

	require.ErrorIs(t, service.Reorder(ctx, []domain.WidgetPlace{{ID: uuid.New(), Grid: wish(0, 0, 4, 4)}}), domain.ErrNotFound)

	_, err = service.Create(ctx, domain.WidgetDraft{
		Widget: domain.Widget{Kind: domain.WidgetBookmarks, Title: "Half a place"}, Grid: domain.GridWish{X: cell(3)},
	})
	require.Error(t, err)
	assert.Equal(t, before, places(), "all of it or nothing")
}

// Callers that know nothing of the grid give the order in a list, or by numbers.
func TestReorderByPosition(t *testing.T) {
	t.Parallel()

	service := widgets.New(memstore.New(), plugintest.Registry(t), events.New())

	list, err := service.List(t.Context())
	require.NoError(t, err)

	require.NoError(t, service.Reorder(t.Context(), []domain.WidgetPlace{
		{ID: list[0].ID, Position: cell(1)}, {ID: list[1].ID, Position: cell(0), ColSpan: cell(4)},
	}))

	list, err = service.List(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []domain.WidgetKind{domain.WidgetBookmarks, domain.WidgetSystemHealth}, kinds(list))
	assert.Equal(t, []domain.GridRect{{X: 0, Y: 0, W: 12, H: 4}, {X: 0, Y: 4, W: 3, H: 3}}, rects(list))
}

// A position counts among all of the widgets, also when only some are named.
func TestReorderSomeByPosition(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		places map[string]int
		want   string
	}{
		"where it is":      {map[string]int{"D": 3}, "ABCD"},
		"first to last":    {map[string]int{"A": 3}, "BCDA"},
		"last to second":   {map[string]int{"D": 1}, "ADBC"},
		"beyond the end":   {map[string]int{"B": 40}, "ACDB"},
		"two at a time":    {map[string]int{"D": 0, "A": 2}, "DBAC"},
		"all, with a base": {map[string]int{"D": 1, "C": 2, "B": 3, "A": 4}, "DCBA"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			service := widgets.New(memstore.New(), plugintest.Registry(t), events.New())

			first, err := service.List(t.Context())
			require.NoError(t, err)

			ids := map[string]uuid.UUID{}

			for _, title := range []string{"A", "B", "C", "D"} {
				widget, err := service.Create(t.Context(), draft(domain.Widget{Kind: domain.WidgetBookmarks, Title: title, ColSpan: 4}))
				require.NoError(t, err)

				ids[title] = widget.ID
			}

			for _, widget := range first {
				require.NoError(t, service.Delete(t.Context(), widget.ID))
			}

			var places []domain.WidgetPlace
			for title, position := range test.places {
				places = append(places, domain.WidgetPlace{ID: ids[title], Position: &position})
			}

			require.NoError(t, service.Reorder(t.Context(), places))

			list, err := service.List(t.Context())
			require.NoError(t, err)

			var order string
			for _, widget := range list {
				order += widget.Title
			}

			assert.Equal(t, test.want, order)
		})
	}
}

func TestNewWidgetsHaveTheSizeOfTheirKind(t *testing.T) {
	t.Parallel()

	registry := plugintest.Registry(t)
	service := widgets.New(memstore.New(), registry, events.New())

	specs := domain.CoreWidgetSpecs()
	for _, plugin := range registry.Manifests() {
		specs = append(specs, plugin.WidgetSpecs...)
	}

	require.Greater(t, len(specs), 3)

	for _, spec := range specs {
		width, height := spec.GridSize()

		widget, err := service.Create(t.Context(), draft(domain.Widget{Kind: spec.Kind, Title: spec.Title}))
		require.NoError(t, err)
		assert.Equal(t, [2]int{width, height}, [2]int{widget.GridW, widget.GridH}, spec.Kind)
	}
}
