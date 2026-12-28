// Package widgets keeps what the overview shows and how it is laid out.
package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// seededKey is the setting that says the first widgets were made. Someone who removes all of
// them wants an empty overview, not the first ones again.
const seededKey = "widgets.seeded"

// firstWidgets is what a new installation shows.
func firstWidgets() []domain.Widget {
	return []domain.Widget{
		{Kind: domain.WidgetSystemHealth, Title: "System health", ColSpan: 1},
		{Kind: domain.WidgetBookmarks, Title: "Bookmarks", ColSpan: 3},
	}
}

// Service looks after the widgets.
type Service struct {
	store    ports.Store
	registry *ports.PluginRegistry
	events   ports.EventPublisher
}

// New returns a Service. The registry has the plugins that bring the other kinds of widgets.
func New(store ports.Store, registry *ports.PluginRegistry, events ports.EventPublisher) *Service {
	return &Service{store: store, registry: registry, events: events}
}

// spec describes a kind of widget, or says that there is none such.
func (s *Service) spec(kind domain.WidgetKind) (domain.WidgetSpec, error) {
	for _, spec := range domain.CoreWidgetSpecs() {
		if spec.Kind == kind {
			return spec, nil
		}
	}

	spec, ok := s.registry.WidgetSpec(kind)
	if !ok {
		return domain.WidgetSpec{}, domain.Invalid("there is no widget of the kind %q", kind)
	}

	return spec, nil
}

// normalize returns a new widget ready to be stored, with its size, or says what is wrong with it.
// If the wish names a cell, it is there.
func (s *Service) normalize(draft domain.WidgetDraft) (domain.Widget, error) {
	spec, err := s.spec(draft.Kind)
	if err != nil {
		return domain.Widget{}, err
	}

	if (draft.Grid.X == nil) != (draft.Grid.Y == nil) {
		return domain.Widget{}, domain.Invalid("a place on the grid has both a column and a row")
	}

	var rect domain.GridRect

	rect.W, rect.H = spec.GridSize()
	if draft.ColSpan != 0 {
		rect.W = domain.GridWidthOf(draft.ColSpan)
	}

	widget, err := draft.Normalize()
	if err != nil {
		return domain.Widget{}, err
	}

	rect = draft.Grid.Over(rect)
	if err := rect.Validate(); err != nil {
		return domain.Widget{}, err
	}

	return widget.At(rect), nil
}

// List returns the widgets in their order. The first time, it makes some.
func (s *Service) List(ctx context.Context) ([]domain.Widget, error) {
	// Before the widgets are read: they may be made by someone else in between.
	seeded, err := isSeeded(ctx, s.store)
	if err != nil {
		return nil, err
	}

	if !seeded {
		if err := s.store.InTx(ctx, func(tx ports.Store) error { return seed(ctx, tx) }); err != nil {
			return nil, err
		}
	}

	widgets, err := s.store.Widgets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list widgets: %w", err)
	}

	return domain.RestoreGrid(widgets), nil
}

func isSeeded(ctx context.Context, store ports.SettingStore) (bool, error) {
	_, err := store.Setting(ctx, seededKey)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}

	if err != nil {
		return false, fmt.Errorf("read whether there were widgets: %w", err)
	}

	return true, nil
}

// markSeeded is for everything that makes widgets.
func markSeeded(ctx context.Context, tx ports.SettingStore) error {
	if err := tx.PutSetting(ctx, seededKey, json.RawMessage("true")); err != nil {
		return fmt.Errorf("note that there were widgets: %w", err)
	}

	return nil
}

func seed(ctx context.Context, tx ports.Store) error {
	if err := tx.LockWidgets(ctx); err != nil {
		return fmt.Errorf("lock widgets: %w", err)
	}

	// Two pages may be opened at the same time.
	if seeded, err := isSeeded(ctx, tx); err != nil || seeded {
		return err
	}

	first := firstWidgets()

	for i, widget := range first {
		widget, err := widget.Normalize()
		if err != nil {
			return err
		}

		widget.ID = uuid.New()
		first[i] = widget
	}

	return createAll(ctx, tx, domain.FlowGrid(first))
}

// createAll stores the widgets where they are.
func createAll(ctx context.Context, tx ports.Store, widgets []domain.Widget) error {
	for _, widget := range widgets {
		if _, err := tx.CreateWidget(ctx, widget); err != nil {
			return fmt.Errorf("store widget: %w", err)
		}
	}

	return markSeeded(ctx, tx)
}

// Create stores a new widget, where it is wanted or in the first place that has room for it.
func (s *Service) Create(ctx context.Context, draft domain.WidgetDraft) (domain.Widget, error) {
	widget, err := s.normalize(draft)
	if err != nil {
		return domain.Widget{}, err
	}

	widget.ID = uuid.New()

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		stored, err := locked(ctx, tx)
		if err != nil {
			return err
		}

		if len(stored) >= domain.MaxWidgets {
			return domain.Invalid("there can be at most %d widgets", domain.MaxWidgets)
		}

		others := domain.RestoreGrid(stored)
		if !draft.Grid.Placed() {
			widget = widget.At(domain.FirstFit(others, widget.GridW, widget.GridH))
		}

		layout := domain.CompactGrid(append(others, widget), widget.ID)
		widget = find(layout, widget.ID)

		if err := place(ctx, tx, stored, layout); err != nil {
			return err
		}

		if widget, err = tx.CreateWidget(ctx, widget); err != nil {
			return fmt.Errorf("store widget: %w", err)
		}

		return markSeeded(ctx, tx)
	})
	if err != nil {
		return domain.Widget{}, err
	}

	s.changed(domain.ActionCreated, widget.ID)

	return widget, nil
}

// locked returns the widgets as they are stored, in the order of their positions, and keeps them
// from changing until the transaction ends.
func locked(ctx context.Context, tx ports.Store) ([]domain.Widget, error) {
	if err := tx.LockWidgets(ctx); err != nil {
		return nil, fmt.Errorf("lock widgets: %w", err)
	}

	all, err := tx.Widgets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list widgets: %w", err)
	}

	return all, nil
}

// place stores a layout, as far as it differs from what is stored.
func place(ctx context.Context, tx ports.Store, stored, layout []domain.Widget) error {
	for _, saved := range stored {
		widget := find(layout, saved.ID)
		if widget.ID == uuid.Nil ||
			widget.Rect() == saved.Rect() && widget.ColSpan == saved.ColSpan && widget.Position == saved.Position {
			continue
		}

		if err := tx.PlaceWidget(ctx, widget); err != nil {
			return fmt.Errorf("move widget: %w", err)
		}
	}

	return nil
}

// find returns the widget with the ID, or one without any.
func find(widgets []domain.Widget, id uuid.UUID) domain.Widget {
	for _, widget := range widgets {
		if widget.ID == id {
			return widget
		}
	}

	return domain.Widget{}
}

// Update replaces a widget's title and config, and its place as far as the draft has one. No width
// in columns, or the one it has, keeps its width on the grid.
func (s *Service) Update(ctx context.Context, draft domain.WidgetDraft) (domain.Widget, error) {
	var widget domain.Widget

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		stored, err := locked(ctx, tx)
		if err != nil {
			return err
		}

		layout := domain.RestoreGrid(stored)

		current := find(layout, draft.ID)
		if current.ID == uuid.Nil {
			return domain.ErrNotFound
		}

		// Its kind was checked when it was made, and its plugin may not be there at the moment.
		draft.Kind = current.Kind
		wish := domain.WidgetPlace{ID: draft.ID, Grid: draft.Grid}

		if draft.ColSpan != 0 {
			wish.ColSpan = &draft.ColSpan
		}

		if widget, err = draft.Normalize(); err != nil {
			return err
		}

		if layout, err = moved(layout, []domain.WidgetPlace{wish}); err != nil {
			return err
		}

		if err := place(ctx, tx, stored, layout); err != nil {
			return err
		}

		if widget, err = tx.UpdateWidget(ctx, widget); err != nil {
			return fmt.Errorf("store widget: %w", err)
		}

		return nil
	})
	if err != nil {
		return domain.Widget{}, err
	}

	s.changed(domain.ActionUpdated, widget.ID)

	return widget, nil
}

// Delete removes a widget and closes the gap.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	err := s.store.InTx(ctx, func(tx ports.Store) error {
		stored, err := locked(ctx, tx)
		if err != nil {
			return err
		}

		if err := tx.DeleteWidget(ctx, id); err != nil {
			return fmt.Errorf("delete widget: %w", err)
		}

		// Those below it move up.
		layout := slices.DeleteFunc(domain.RestoreGrid(stored), func(widget domain.Widget) bool { return widget.ID == id })

		return place(ctx, tx, stored, domain.CompactGrid(layout))
	})
	if err != nil {
		return err
	}

	s.changed(domain.ActionDeleted, id)

	return nil
}

// Reorder moves and resizes the widgets, all of them or none.
func (s *Service) Reorder(ctx context.Context, places []domain.WidgetPlace) error {
	err := s.store.InTx(ctx, func(tx ports.Store) error {
		stored, err := locked(ctx, tx)
		if err != nil {
			return err
		}

		layout := domain.RestoreGrid(stored)

		if slices.ContainsFunc(places, func(place domain.WidgetPlace) bool { return !place.Grid.IsZero() }) {
			layout, err = moved(layout, places)
		} else {
			layout, err = ordered(layout, places)
		}

		if err != nil {
			return err
		}

		return place(ctx, tx, stored, layout)
	})
	if err != nil {
		return err
	}

	s.changed(domain.ActionReordered, uuid.Nil)

	return nil
}

// moved puts widgets into other cells. The others make room for them.
func moved(layout []domain.Widget, places []domain.WidgetPlace) ([]domain.Widget, error) {
	var wanted []uuid.UUID

	layout = slices.Clone(layout)

	for _, place := range places {
		i := slices.IndexFunc(layout, func(widget domain.Widget) bool { return widget.ID == place.ID })
		if i < 0 {
			return nil, domain.ErrNotFound
		}

		if slices.Contains(wanted, place.ID) {
			return nil, domain.Invalid("the layout names something twice")
		}

		rect, err := resized(layout[i], place.ColSpan)
		if err != nil {
			return nil, err
		}

		rect = place.Grid.Over(rect)
		if err := rect.Validate(); err != nil {
			return nil, domain.InvalidIn(fmt.Sprintf("widget %q", layout[i].Title), err)
		}

		layout[i] = layout[i].At(rect)
		wanted = append(wanted, place.ID)
	}

	return domain.CompactGrid(layout, wanted...), nil
}

// resized is the place of a widget once it has a width in columns, or the one it has for nil. The
// width on the grid is finer, so it stays if it is that of the columns already.
func resized(widget domain.Widget, colSpan *int) (domain.GridRect, error) {
	rect := widget.Rect()

	if colSpan == nil || *colSpan == widget.ColSpan {
		return rect, nil
	}

	if err := domain.ValidateColSpan(*colSpan); err != nil {
		return rect, err
	}

	rect.W = domain.GridWidthOf(*colSpan)
	rect.X = min(rect.X, domain.GridColumns-rect.W)

	return rect, nil
}

// ordered lays the widgets out in another order, for callers that know nothing of the grid.
func ordered(layout []domain.Widget, places []domain.WidgetPlace) ([]domain.Widget, error) {
	widgets := make(map[uuid.UUID]domain.Widget, len(layout))
	current := make([]uuid.UUID, len(layout))

	for i, widget := range layout {
		widgets[widget.ID], current[i] = widget, widget.ID
	}

	wanted := make([]uuid.UUID, len(places))
	changed := false

	for i, place := range domain.ByPosition(places, func(place domain.WidgetPlace) *int { return place.Position }) {
		wanted[i] = place.ID

		widget, ok := widgets[place.ID]
		if !ok {
			return nil, domain.ErrNotFound
		}

		rect, err := resized(widget, place.ColSpan)
		if err != nil {
			return nil, err
		}

		changed = changed || rect != widget.Rect()
		widgets[place.ID] = widget.At(rect)
	}

	order, err := domain.Arrange(current, wanted)
	if err != nil {
		return nil, fmt.Errorf("order widgets: %w", err)
	}

	if slices.ContainsFunc(places, func(place domain.WidgetPlace) bool { return place.Position != nil }) {
		// Those that are not named keep their order, around the places that are taken.
		order = order[len(wanted):]

		for i, place := range domain.ByPosition(places, func(place domain.WidgetPlace) *int { return place.Position }) {
			at := i
			if place.Position != nil {
				at = *place.Position
			}

			order = slices.Insert(order, min(max(at, i), len(order)), place.ID)
		}
	}

	// Whoever changes nothing must not lose what the order does not say.
	if !changed && slices.Equal(order, current) {
		return layout, nil
	}

	for i, id := range order {
		layout[i] = widgets[id]
	}

	return domain.FlowGrid(layout), nil
}

// Replace stores the widgets of a file in place of those there are, within a transaction. Those of
// a file from before there was a grid are laid out in their order.
func (s *Service) Replace(ctx context.Context, tx ports.Store, drafts []domain.WidgetDraft) error {
	if len(drafts) > domain.MaxWidgets {
		return domain.Invalid("there can be at most %d widgets", domain.MaxWidgets)
	}

	var placed, others []domain.Widget

	for _, draft := range drafts {
		widget, err := s.normalize(draft)
		if err != nil {
			return domain.InvalidIn(fmt.Sprintf("widget %q", draft.Title), err)
		}

		widget.ID = uuid.New()

		switch {
		case draft.Grid.Placed():
			placed = append(placed, widget)
		case draft.Grid.IsZero():
			widget.GridH = domain.DefaultGridHeight(widget.Kind)
			others = append(others, widget)
		default:
			others = append(others, widget)
		}
	}

	layout := domain.CompactGrid(placed)

	if len(placed) == 0 {
		layout = domain.FlowGrid(others)
	} else {
		for _, widget := range others {
			layout = domain.CompactGrid(append(layout, widget.At(domain.FirstFit(layout, widget.GridW, widget.GridH))))
		}
	}

	all, err := locked(ctx, tx)
	if err != nil {
		return err
	}

	for _, widget := range all {
		if err := tx.DeleteWidget(ctx, widget.ID); err != nil {
			return fmt.Errorf("delete widget: %w", err)
		}
	}

	return createAll(ctx, tx, layout)
}

// Imported says that Replace was committed.
func (s *Service) Imported() { s.changed(domain.ActionImported, uuid.Nil) }

func (s *Service) changed(action domain.ChangeAction, id uuid.UUID) {
	s.events.Publish(domain.Event{Kind: domain.EventWidgetChanged, Change: &domain.Change{Action: action, ID: id}})
}
