package domain

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"

	"github.com/google/uuid"
)

// Limits on the widgets of the overview.
const (
	MaxWidgets = 50
	MinColSpan = 1
	MaxColSpan = 4

	maxConfigSize = 16 * 1024
)

// WidgetKind is what a widget shows.
type WidgetKind string

// What a widget can show without any plugin.
const (
	WidgetSystemHealth     WidgetKind = "system_health"
	WidgetBookmarks        WidgetKind = "bookmarks"
	WidgetConnectorSummary WidgetKind = "connector_summary"
)

// CoreWidgetSpecs describes them.
func CoreWidgetSpecs() []WidgetSpec {
	return []WidgetSpec{
		{
			Kind: WidgetSystemHealth, Title: "System health", Description: "The state of The Ark itself: its database, version and live updates.",
			DefaultColSpan: 1, DefaultW: 3, DefaultH: 3,
		},
		{
			Kind: WidgetBookmarks, Title: "Bookmarks", Description: "Links to your services, and whether each is up.",
			DefaultColSpan: 2, DefaultW: 6, DefaultH: 4,
		},
		{
			Kind: WidgetConnectorSummary, Title: "Connectors", Description: "The systems The Ark reads from, and whether each answers.",
			DefaultColSpan: 1, DefaultW: 3, DefaultH: 3,
		},
	}
}

// Core says whether widgets of the kind need no plugin.
func (k WidgetKind) Core() bool {
	return slices.ContainsFunc(CoreWidgetSpecs(), func(spec WidgetSpec) bool { return spec.Kind == k })
}

// WidgetConnectorKey is where a widget's config has the ID of the only connector it is about.
// Without one it is about all of its kind.
const WidgetConnectorKey = "connector_id"

// Widget is one box of the overview.
type Widget struct {
	ID    uuid.UUID
	Kind  WidgetKind
	Title string
	// Config is what the widget shows, as a JSON object. What is in it is up to the widget.
	Config json.RawMessage
	// BoardID is the board that the widget is on.
	BoardID string
	// GridX, GridY, GridW and GridH are the cells it takes on the grid.
	GridX, GridY, GridW, GridH int
	// ColSpan and Position are what older versions know of the layout: how many of four columns it
	// takes, and its place in the order. They follow from the cells.
	ColSpan   int
	Position  int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// WidgetPlace is where a widget goes when the overview is rearranged.
type WidgetPlace struct {
	ID uuid.UUID
	// Grid is its new place on the grid. If no widget has one, the order of the places counts.
	Grid GridWish
	// Position is its place in the order, or nil for the one it has in the list.
	Position *int
	// ColSpan is its new width in columns, or nil to keep the one it has. The grid goes first.
	ColSpan *int
}

// Normalize returns the widget ready to be stored, or says what is wrong with it. Whether something
// knows how to show its kind is not known here.
func (w Widget) Normalize() (Widget, error) {
	if !ValidSlug(string(w.Kind)) {
		return Widget{}, Invalid("there is no widget of the kind %q", w.Kind)
	}

	var err error

	if w.Title, err = NormalizeName(w.Title); err != nil {
		return Widget{}, Invalid("the title must have 1 to %d characters, on one line", MaxNameLength)
	}

	if w.BoardID == "" {
		w.BoardID = DefaultBoard
	}

	if w.BoardID != DefaultBoard {
		return Widget{}, Invalid("there is no board %q", w.BoardID)
	}

	if w.ColSpan == 0 {
		w.ColSpan = MinColSpan
	}

	if err := ValidateColSpan(w.ColSpan); err != nil {
		return Widget{}, err
	}

	if w.Config, err = normalizeObject(w.Config, "the widget's config"); err != nil {
		return Widget{}, err
	}

	return w, nil
}

// ValidateColSpan says what is wrong with a widget's width, if anything.
func ValidateColSpan(span int) error {
	if span < MinColSpan || span > MaxColSpan {
		return Invalid("a widget is %d to %d columns wide", MinColSpan, MaxColSpan)
	}

	return nil
}

// normalizeObject returns a JSON object without spaces, which is {} for nothing.
func normalizeObject(raw json.RawMessage, name string) (json.RawMessage, error) {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || string(trimmed) == "null" {
		return json.RawMessage("{}"), nil
	}

	clean, err := CleanObject(raw)
	if err != nil {
		return nil, Invalid("%s must be an object", name)
	}

	if len(clean) > maxConfigSize {
		return nil, Invalid("%s must be at most %d KiB", name, maxConfigSize/1024)
	}

	return clean, nil
}
