// Package widgets keeps what the overview shows and how it is laid out.
package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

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

// normalize returns a new widget ready to be stored, or says what is wrong with it.
func (s *Service) normalize(widget domain.Widget) (domain.Widget, error) {
	if !widget.Kind.Core() {
		spec, ok := s.registry.WidgetSpec(widget.Kind)
		if !ok {
			return domain.Widget{}, domain.Invalid("there is no widget of the kind %q", widget.Kind)
		}

		if widget.ColSpan == 0 {
			widget.ColSpan = spec.DefaultColSpan
		}
	}

	return widget.Normalize()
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

	return widgets, nil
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

	for position, widget := range firstWidgets() {
		widget, err := widget.Normalize()
		if err != nil {
			return err
		}

		widget.ID, widget.Position = uuid.New(), position

		if _, err := tx.CreateWidget(ctx, widget); err != nil {
			return fmt.Errorf("store widget: %w", err)
		}
	}

	return markSeeded(ctx, tx)
}

// Create stores a new widget, after the others.
func (s *Service) Create(ctx context.Context, widget domain.Widget) (domain.Widget, error) {
	widget, err := s.normalize(widget)
	if err != nil {
		return domain.Widget{}, err
	}

	widget.ID = uuid.New()

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		all, err := locked(ctx, tx)
		if err != nil {
			return err
		}

		if len(all) >= domain.MaxWidgets {
			return domain.Invalid("there can be at most %d widgets", domain.MaxWidgets)
		}

		if len(all) > 0 {
			widget.Position = all[len(all)-1].Position + 1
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

// Update replaces a widget's title, config and width.
func (s *Service) Update(ctx context.Context, widget domain.Widget) (domain.Widget, error) {
	err := s.store.InTx(ctx, func(tx ports.Store) error {
		all, err := locked(ctx, tx)
		if err != nil {
			return err
		}

		for _, saved := range all {
			if saved.ID == widget.ID {
				widget.Kind = saved.Kind
			}
		}

		if widget.Kind == "" {
			return domain.ErrNotFound
		}

		// Its kind was checked when it was made, and its plugin may not be there at the moment.
		if widget, err = widget.Normalize(); err != nil {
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

// Delete removes a widget.
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error {
	err := s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockWidgets(ctx); err != nil {
			return fmt.Errorf("lock widgets: %w", err)
		}

		if err := tx.DeleteWidget(ctx, id); err != nil {
			return fmt.Errorf("delete widget: %w", err)
		}

		return nil
	})
	if err != nil {
		return err
	}

	s.changed(domain.ActionDeleted, id)

	return nil
}

// Reorder moves and resizes the widgets, all of them or none.
func (s *Service) Reorder(ctx context.Context, places []domain.WidgetPlace) error {
	wanted := make([]uuid.UUID, len(places))
	spans := map[uuid.UUID]int{}

	for i, place := range places {
		wanted[i] = place.ID

		if place.ColSpan != nil {
			if err := domain.ValidateColSpan(*place.ColSpan); err != nil {
				return err
			}

			spans[place.ID] = *place.ColSpan
		}
	}

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		all, err := locked(ctx, tx)
		if err != nil {
			return err
		}

		current := make([]uuid.UUID, len(all))

		for i, widget := range all {
			current[i] = widget.ID

			if _, resized := spans[widget.ID]; !resized {
				spans[widget.ID] = widget.ColSpan
			}
		}

		order, err := domain.Arrange(current, wanted)
		if err != nil {
			return fmt.Errorf("order widgets: %w", err)
		}

		for position, id := range order {
			if err := tx.PlaceWidget(ctx, id, spans[id], position); err != nil {
				return fmt.Errorf("move widget: %w", err)
			}
		}

		return nil
	})
	if err != nil {
		return err
	}

	s.changed(domain.ActionReordered, uuid.Nil)

	return nil
}

// Replace stores the widgets of a file in place of those there are, within a transaction.
func (s *Service) Replace(ctx context.Context, tx ports.Store, widgets []domain.Widget) error {
	if len(widgets) > domain.MaxWidgets {
		return domain.Invalid("there can be at most %d widgets", domain.MaxWidgets)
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

	for position, widget := range widgets {
		title := widget.Title

		if widget, err = s.normalize(widget); err != nil {
			return domain.InvalidIn(fmt.Sprintf("widget %q", title), err)
		}

		widget.ID, widget.Position = uuid.New(), position

		if _, err := tx.CreateWidget(ctx, widget); err != nil {
			return fmt.Errorf("store widget: %w", err)
		}
	}

	return markSeeded(ctx, tx)
}

// Imported says that Replace was committed.
func (s *Service) Imported() { s.changed(domain.ActionImported, uuid.Nil) }

func (s *Service) changed(action domain.ChangeAction, id uuid.UUID) {
	s.events.Publish(domain.Event{Kind: domain.EventWidgetChanged, Change: &domain.Change{Action: action, ID: id}})
}
