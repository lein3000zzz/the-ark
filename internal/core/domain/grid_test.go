package domain_test

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

type rect = domain.GridRect

// at makes widgets whose IDs go up, in the given places.
func at(rects ...rect) []domain.Widget {
	widgets := make([]domain.Widget, len(rects))
	for i, rect := range rects {
		widgets[i] = domain.Widget{ID: uuid.UUID{15: byte(i + 1)}, Position: i}.At(rect)
	}

	return widgets
}

// placesOf returns where the widgets of at are, in the order in which they were made.
func placesOf(widgets []domain.Widget) []rect {
	places := make([]rect, len(widgets))
	for _, widget := range widgets {
		places[widget.ID[15]-1] = widget.Rect()
	}

	return places
}

// checkLayout is what holds for every layout that is stored.
func checkLayout(t *testing.T, widgets []domain.Widget) {
	t.Helper()

	for i, widget := range widgets {
		require.NoError(t, widget.Rect().Validate())
		require.Equal(t, i, widget.Position)
		require.Equal(t, domain.ColSpanOf(widget.GridW), widget.ColSpan)

		if i > 0 {
			before := widgets[i-1]
			require.True(t, before.GridY < widget.GridY || before.GridY == widget.GridY && before.GridX < widget.GridX)
		}

		above := widget.Rect()
		above.Y--
		held := widget.GridY == 0

		for _, other := range widgets {
			if other.ID != widget.ID {
				require.False(t, widget.Rect().Overlaps(other.Rect()), "%v and %v", widget.Rect(), other.Rect())

				held = held || above.Overlaps(other.Rect())
			}
		}

		require.True(t, held, "nothing keeps %v from moving up", widget.Rect())
	}
}

func TestGridRect(t *testing.T) {
	t.Parallel()

	for _, good := range []rect{{0, 0, 2, 2}, {10, 0, 2, 12}, {0, domain.MaxGridY, 12, 2}} {
		require.NoError(t, good.Validate(), "%v", good)
	}

	for _, bad := range []rect{
		{-1, 0, 4, 4}, {0, -1, 4, 4}, {9, 0, 4, 4}, {0, 0, 1, 4}, {0, 0, 13, 4}, {0, 0, 4, 1}, {0, 0, 4, 13},
		{0, domain.MaxGridY + 1, 4, 4}, {},
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, bad.Validate(), &invalid, "%v", bad)
	}

	assert.True(t, rect{0, 0, 4, 4}.Overlaps(rect{3, 3, 4, 4}))
	assert.False(t, rect{0, 0, 4, 4}.Overlaps(rect{4, 0, 4, 4}), "side by side")
	assert.False(t, rect{0, 0, 4, 4}.Overlaps(rect{0, 4, 4, 4}), "one below the other")

	for width, span := range map[int]int{2: 1, 3: 1, 4: 1, 5: 2, 6: 2, 7: 2, 8: 3, 9: 3, 10: 3, 11: 4, 12: 4} {
		assert.Equal(t, span, domain.ColSpanOf(width), width)
	}
}

func TestCompactGrid(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		before, after []rect
		wanted        []int
	}{
		"closes gaps": {
			before: []rect{{0, 3, 6, 4}, {6, 9, 6, 2}, {0, 20, 12, 3}},
			after:  []rect{{0, 0, 6, 4}, {6, 0, 6, 2}, {0, 4, 12, 3}},
		},
		"takes overlaps apart, the upper one first": {
			before: []rect{{0, 1, 6, 4}, {0, 0, 6, 4}, {3, 0, 6, 4}},
			after:  []rect{{0, 8, 6, 4}, {0, 0, 6, 4}, {3, 4, 6, 4}},
		},
		"a wanted one pushes the others down, in their order": {
			before: []rect{{0, 0, 12, 4}, {0, 4, 12, 2}, {0, 1, 6, 3}},
			after:  []rect{{0, 3, 12, 4}, {0, 7, 12, 2}, {0, 0, 6, 3}},
			wanted: []int{2},
		},
		"and stays below what is not in its way": {
			before: []rect{{0, 0, 6, 4}, {6, 0, 6, 8}, {6, 4, 6, 2}},
			after:  []rect{{0, 0, 6, 4}, {6, 2, 6, 8}, {6, 0, 6, 2}},
			wanted: []int{2},
		},
		"nor does what goes below one of them end up in the way of another": {
			before: []rect{{0, 0, 6, 4}, {0, 0, 6, 4}, {0, 4, 6, 4}, {0, 4, 6, 2}},
			after:  []rect{{0, 8, 6, 4}, {0, 0, 6, 4}, {0, 4, 6, 4}, {0, 12, 6, 2}},
			wanted: []int{1, 2},
		},
	} {
		widgets := at(test.before...)

		var wanted []uuid.UUID
		for _, i := range test.wanted {
			wanted = append(wanted, widgets[i].ID)
		}

		compact := domain.CompactGrid(widgets, wanted...)
		checkLayout(t, compact)
		assert.Equal(t, test.after, placesOf(compact), name)
		assert.Equal(t, test.before, placesOf(widgets), "what is given stays as it is")
	}
}

func TestFlowGrid(t *testing.T) {
	t.Parallel()

	widgets := []domain.Widget{
		{Kind: domain.WidgetSystemHealth, ColSpan: 1}, {Kind: domain.WidgetBookmarks, ColSpan: 3},
		{Kind: domain.WidgetBookmarks, ColSpan: 2}, {Kind: domain.WidgetBookmarks, ColSpan: 3},
		{Kind: domain.WidgetBookmarks, ColSpan: 1},
	}
	for i := range widgets {
		widgets[i].ID = uuid.UUID{15: byte(i + 1)}
	}

	flow := domain.FlowGrid(widgets)
	checkLayout(t, flow)
	assert.Equal(t, []rect{{0, 0, 3, 3}, {3, 0, 9, 4}, {0, 4, 6, 4}, {0, 8, 9, 4}, {9, 4, 3, 4}}, placesOf(flow))
}

func TestFirstFit(t *testing.T) {
	t.Parallel()

	widgets := at(rect{0, 0, 3, 3}, rect{3, 0, 6, 4}, rect{0, 4, 12, 2})

	assert.Equal(t, rect{9, 0, 3, 4}, domain.FirstFit(widgets, 3, 4))
	assert.Equal(t, rect{0, 6, 4, 2}, domain.FirstFit(widgets, 4, 2))
	assert.Equal(t, rect{0, 0, 12, 12}, domain.FirstFit(nil, 12, 12))
}

// An older version that ran in between moves, resizes, adds and removes without the grid.
func TestRestoreGrid(t *testing.T) {
	t.Parallel()

	stored := at(rect{0, 0, 4, 5}, rect{4, 0, 8, 5}, rect{0, 5, 12, 3})
	assert.Equal(t, placesOf(stored), placesOf(domain.RestoreGrid(stored)), "nothing happened")

	removed := domain.RestoreGrid(slices.Clone(stored[1:]))
	assert.Equal(t, rect{4, 0, 8, 5}, removed[0].Rect(), "the rest moves up")
	assert.Equal(t, rect{0, 5, 12, 3}, removed[1].Rect())

	resized := slices.Clone(stored)
	resized[2].ColSpan = 1
	assert.Equal(t, []rect{{0, 0, 4, 5}, {4, 0, 8, 5}, {0, 5, 3, 3}}, placesOf(domain.RestoreGrid(resized)))

	reordered := domain.RestoreGrid([]domain.Widget{stored[2], stored[0], stored[1]})
	assert.Equal(t, []rect{{0, 3, 4, 5}, {4, 3, 8, 5}, {0, 0, 12, 3}}, placesOf(reordered))

	added := domain.Widget{ID: uuid.UUID{15: 4}, ColSpan: 3, Position: 3, GridW: 6, GridH: 4}
	assert.Equal(t, rect{0, 8, 9, 4}, domain.RestoreGrid(append(stored, added))[3].Rect())

	// What it has not touched stays, also where the order alone does not lead to it.
	mosaic := at(rect{0, 0, 5, 7}, rect{5, 0, 7, 2}, rect{5, 2, 7, 5}, rect{0, 0, 6, 4}, rect{0, 0, 6, 4})
	mosaic[4].ColSpan = 1
	assert.Equal(t, []rect{{0, 0, 5, 7}, {5, 0, 7, 2}, {5, 2, 7, 5}, {0, 7, 6, 4}, {6, 7, 3, 4}},
		placesOf(domain.RestoreGrid(mosaic)))
}

func TestGridSize(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		spec          domain.WidgetSpec
		width, height int
	}{
		{domain.WidgetSpec{DefaultColSpan: 2, DefaultW: 5, DefaultH: 3}, 5, 3},
		{domain.WidgetSpec{DefaultColSpan: 3}, 9, 4},
		{domain.WidgetSpec{}, 3, 4},
		{domain.WidgetSpec{DefaultW: 99, DefaultH: 1}, 12, 2},
	} {
		width, height := test.spec.GridSize()
		assert.Equal(t, [2]int{test.width, test.height}, [2]int{width, height})
	}
}

// Whatever is thrown at it, what comes out can be stored, and is left alone from then on.
func TestGridHoldsForAnyLayout(t *testing.T) {
	t.Parallel()

	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: only to have many layouts, the same each time.

	for range 500 {
		rects := make([]rect, 1+random.IntN(domain.MaxWidgets))
		for i := range rects {
			width := domain.MinGridSize + random.IntN(domain.MaxGridSize-domain.MinGridSize+1)
			rects[i] = rect{
				random.IntN(domain.GridColumns - width + 1), random.IntN(40), width,
				domain.MinGridSize + random.IntN(domain.MaxGridSize-domain.MinGridSize+1),
			}
		}

		widgets := at(rects...)
		wanted := widgets[random.IntN(len(widgets))].ID

		compact := domain.CompactGrid(widgets, wanted)
		checkLayout(t, compact)
		assert.Equal(t, compact, domain.CompactGrid(compact))
		assert.Equal(t, compact, domain.RestoreGrid(compact))

		// A layout that is asked for is the one there is, whatever else there was.
		others := at(rects...)
		all := slices.Clone(compact)

		var asked []uuid.UUID

		for i := range others {
			asked = append(asked, compact[i].ID)
			others[i].ID[0] = 1
		}

		all = domain.CompactGrid(append(all, others...), asked...)
		checkLayout(t, all)

		for _, widget := range compact {
			i := slices.IndexFunc(all, func(other domain.Widget) bool { return other.ID == widget.ID })
			require.Equal(t, widget.Rect(), all[i].Rect())
		}

		flow := domain.FlowGrid(widgets)
		checkLayout(t, flow)
		assert.Equal(t, flow, domain.RestoreGrid(flow))

		added := domain.Widget{ID: uuid.New()}.At(domain.FirstFit(compact, 3, 4))
		full := domain.CompactGrid(append(slices.Clone(compact), added))
		checkLayout(t, full)
		assert.Contains(t, full, func() domain.Widget {
			added.Position = slices.IndexFunc(full, func(widget domain.Widget) bool { return widget.ID == added.ID })

			return added
		}(), "a free place is one where it stays")
	}
}
