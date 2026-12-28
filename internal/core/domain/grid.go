package domain

import (
	"bytes"
	"cmp"
	"slices"

	"github.com/google/uuid"
)

// The grid of the overview: twelve columns, and rows as far down as there are widgets.
const (
	GridColumns = 12
	MinGridSize = 2
	MaxGridSize = 12
	// MaxGridY is far below what the most widgets can fill.
	MaxGridY = 10_000

	// DefaultBoard is the only board there is.
	DefaultBoard = "default"

	defaultGridH = 4
	// columnsPerSpan is how many columns of the grid make one of the four columns there were before.
	columnsPerSpan = GridColumns / MaxColSpan
)

// unplaced is where the database puts a widget of a version that does not know the grid.
var unplaced = GridRect{W: 6, H: 4}

// GridRect is the cells that a widget takes. The first column and the first row are 0.
type GridRect struct {
	X, Y, W, H int
}

// Validate says what is wrong with a place on the grid, if anything.
func (r GridRect) Validate() error {
	switch {
	case r.W < MinGridSize || r.W > MaxGridSize:
		return Invalid("a widget is %d to %d cells wide", MinGridSize, MaxGridSize)
	case r.H < MinGridSize || r.H > MaxGridSize:
		return Invalid("a widget is %d to %d cells high", MinGridSize, MaxGridSize)
	case r.X < 0 || r.X > GridColumns-r.W:
		return Invalid("a widget must be within the %d columns of the grid", GridColumns)
	case r.Y < 0 || r.Y > MaxGridY:
		return Invalid("a widget must be in one of the rows 0 to %d", MaxGridY)
	default:
		return nil
	}
}

// Overlaps says whether two places share a cell.
func (r GridRect) Overlaps(other GridRect) bool {
	return r.sharesColumns(other) && r.Y < other.Y+other.H && other.Y < r.Y+r.H
}

func (r GridRect) sharesColumns(other GridRect) bool {
	return r.X < other.X+other.W && other.X < r.X+r.W
}

// GridWish is where someone wants a widget, as far as they say. The rest is nil.
type GridWish struct {
	X, Y, W, H *int
}

// IsZero says whether there is no wish at all.
func (w GridWish) IsZero() bool { return w == GridWish{} }

// Placed says whether the wish names a cell, and not only a size.
func (w GridWish) Placed() bool { return w.X != nil && w.Y != nil }

// Over returns a place with what the wish says in place of what there was.
func (w GridWish) Over(rect GridRect) GridRect {
	for _, part := range []struct {
		target *int
		value  *int
	}{{&rect.X, w.X}, {&rect.Y, w.Y}, {&rect.W, w.W}, {&rect.H, w.H}} {
		if part.value != nil {
			*part.target = *part.value
		}
	}

	return rect
}

// WidgetDraft is a widget that is about to be stored, and where it is wanted.
type WidgetDraft struct {
	Widget

	Grid GridWish
}

// Rect is where the widget is.
func (w Widget) Rect() GridRect { return GridRect{X: w.GridX, Y: w.GridY, W: w.GridW, H: w.GridH} }

// At returns the widget in another place. Its width in columns follows.
func (w Widget) At(rect GridRect) Widget {
	w.GridX, w.GridY, w.GridW, w.GridH = rect.X, rect.Y, rect.W, rect.H
	w.ColSpan = ColSpanOf(rect.W)

	return w
}

// ColSpanOf is the nearest width in the four columns that older versions know.
func ColSpanOf(width int) int {
	return min(max((width+columnsPerSpan/2)/columnsPerSpan, MinColSpan), MaxColSpan)
}

// GridWidthOf is the width on the grid of so many of the four columns.
func GridWidthOf(colSpan int) int { return colSpan * columnsPerSpan }

// DefaultGridHeight is the height of a widget for which nobody chose one.
func DefaultGridHeight(kind WidgetKind) int {
	if kind == WidgetSystemHealth {
		return 3
	}

	return defaultGridH
}

// GridSize is the size of a new widget of the kind. What the kind does not say follows from its
// width in columns.
func (s WidgetSpec) GridSize() (width, height int) {
	width, height = s.DefaultW, s.DefaultH

	if width == 0 {
		width = GridWidthOf(max(s.DefaultColSpan, MinColSpan))
	}

	if height == 0 {
		height = defaultGridH
	}

	return min(max(width, MinGridSize), MaxGridSize), min(max(height, MinGridSize), MaxGridSize)
}

// skyline is how far down each column is taken.
type skyline [GridColumns]int

// below returns the place right below everything that is in its columns.
func (s *skyline) below(rect GridRect) GridRect {
	rect.Y = slices.Max(s[rect.X : rect.X+rect.W])

	return rect
}

// drop returns that place, and takes it.
func (s *skyline) drop(rect GridRect) GridRect {
	rect = s.below(rect)

	for x := rect.X; x < rect.X+rect.W; x++ {
		s[x] = rect.Y + rect.H
	}

	return rect
}

// queued is a widget that waits for its place.
type queued struct {
	Widget

	// row is where the widget counts from: its own row, or that of what pushes it down.
	row    int
	wanted bool
}

// CompactGrid moves every widget up as far as it goes, the upper ones first, so that there are
// neither gaps nor overlaps. What is already so stays as it is. The wanted widgets keep their
// cells: whatever is in the way goes below them. The result is in the order of the positions.
func CompactGrid(widgets []Widget, wanted ...uuid.UUID) []Widget {
	queue := make([]queued, len(widgets))

	for i, widget := range widgets {
		queue[i] = queued{Widget: widget, row: widget.GridY, wanted: slices.Contains(wanted, widget.ID)}

		for _, other := range widgets {
			if !queue[i].wanted && slices.Contains(wanted, other.ID) && widget.Rect().Overlaps(other.Rect()) {
				queue[i].row = max(queue[i].row, other.GridY)
			}
		}
	}

	slices.SortFunc(queue, func(a, b queued) int {
		if order := cmp.Compare(a.row, b.row); order != 0 {
			return order
		}

		if a.wanted != b.wanted {
			if a.wanted {
				return -1
			}

			return 1
		}

		return compareWidgets(a.Widget, b.Widget)
	})

	var columns skyline

	placed := make([]Widget, 0, len(queue))

	for len(queue) > 0 {
		next := nextInQueue(queue, &columns)
		placed = append(placed, queue[next].At(columns.drop(queue[next].Rect())))
		queue = slices.Delete(queue, next, next+1)
	}

	return numbered(placed)
}

// nextInQueue is the first widget that is wanted, or that does not push down one that is. What is
// below a widget that waits for that waits with it.
func nextInQueue(queue []queued, columns *skyline) int {
	for i, widget := range queue {
		if widget.wanted {
			return i
		}

		rect := columns.below(widget.Rect())

		if !slices.ContainsFunc(queue, func(other queued) bool {
			return other.wanted && rect.sharesColumns(other.Rect()) && rect.Y+rect.H > other.GridY
		}) && !slices.ContainsFunc(queue[:i], func(other queued) bool { return rect.sharesColumns(other.Rect()) }) {
			return i
		}
	}

	return 0
}

// FlowGrid lays the widgets out in the order they have, row by row, as the four columns of older
// versions did. A widget without a width on the grid, or with one that is not that of its columns,
// gets it from them.
func FlowGrid(widgets []Widget) []Widget {
	var (
		columns skyline
		x       int
	)

	placed := make([]Widget, len(widgets))

	for i, widget := range widgets {
		rect := widget.Rect()

		if rect.W == 0 || ColSpanOf(rect.W) != widget.ColSpan {
			rect.W = GridWidthOf(min(max(widget.ColSpan, MinColSpan), MaxColSpan))
		}

		if rect.H == 0 {
			rect.H = DefaultGridHeight(widget.Kind)
		}

		if x+rect.W > GridColumns {
			x = 0
		}

		rect.X = x
		x += rect.W
		placed[i] = widget.At(columns.drop(rect))
	}

	return numbered(placed)
}

// RestoreGrid returns stored widgets, in the order of their positions, as they are laid out. Older
// versions know positions and columns but not the grid: where these do not go together, one of them
// has changed the overview since, and what it says counts. If it has only added widgets, the others
// stay where they are.
func RestoreGrid(widgets []Widget) []Widget {
	for i, widget := range widgets {
		inStep := ColSpanOf(widget.GridW) == widget.ColSpan &&
			(i == 0 || compareWidgets(widgets[i-1], widget) < 0) &&
			!slices.ContainsFunc(widgets[:i], func(other Widget) bool { return widget.Rect().Overlaps(other.Rect()) })

		if inStep {
			continue
		}

		if i == 0 || slices.ContainsFunc(widgets[i:], func(widget Widget) bool { return widget.Rect() != unplaced }) {
			return FlowGrid(widgets)
		}

		layout := CompactGrid(widgets[:i])

		for _, added := range widgets[i:] {
			rect := FirstFit(layout, GridWidthOf(added.ColSpan), DefaultGridHeight(added.Kind))
			layout = CompactGrid(append(layout, added.At(rect)))
		}

		return layout
	}

	return CompactGrid(widgets)
}

// FirstFit is the first free place for a widget of a size, from the top and then from the left.
func FirstFit(widgets []Widget, width, height int) GridRect {
	for y := 0; ; y++ {
		for x := 0; x+width <= GridColumns; x++ {
			rect := GridRect{X: x, Y: y, W: width, H: height}

			if !slices.ContainsFunc(widgets, func(widget Widget) bool { return widget.Rect().Overlaps(rect) }) {
				return rect
			}
		}
	}
}

// numbered puts the widgets in the order in which they are read, and their positions with it.
func numbered(widgets []Widget) []Widget {
	slices.SortFunc(widgets, compareWidgets)

	for i := range widgets {
		widgets[i].Position = i
	}

	return widgets
}

func compareWidgets(a, b Widget) int {
	return cmp.Or(cmp.Compare(a.GridY, b.GridY), cmp.Compare(a.GridX, b.GridX), bytes.Compare(a.ID[:], b.ID[:]))
}
