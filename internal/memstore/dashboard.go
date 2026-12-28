package memstore

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

type rollupKey struct {
	kind   domain.SourceKind
	id     uuid.UUID
	metric string
	bucket int64
}

type uptimeKey struct {
	kind domain.SourceKind
	id   uuid.UUID
	day  int64
}

func get[T any](from map[uuid.UUID]T, id uuid.UUID) (T, error) {
	value, ok := from[id]
	if !ok {
		return value, domain.ErrNotFound
	}

	return value, nil
}

func remove[T any](from map[uuid.UUID]T, id uuid.UUID) error {
	if _, ok := from[id]; !ok {
		return domain.ErrNotFound
	}

	delete(from, id)

	return nil
}

func compareIDs(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }

// LockBookmarks has nothing to wait for, as transactions run one after another.
func (m *Store) LockBookmarks(context.Context) error { return nil }

// Bookmarks lists the bookmarks in their order.
func (m *Store) Bookmarks(context.Context) ([]domain.Bookmark, error) {
	defer m.lock()()

	return clones(cloneBookmark, slices.SortedFunc(maps.Values(m.s.bookmarks), func(a, b domain.Bookmark) int {
		return cmp.Or(cmp.Compare(a.Position, b.Position), a.CreatedAt.Compare(b.CreatedAt), compareIDs(a.ID, b.ID))
	})), nil
}

// Bookmark finds a bookmark by its ID.
func (m *Store) Bookmark(_ context.Context, id uuid.UUID) (domain.Bookmark, error) {
	defer m.lock()()

	bookmark, err := get(m.s.bookmarks, id)
	if err != nil {
		return domain.Bookmark{}, err
	}

	return cloneBookmark(bookmark), nil
}

// LockBookmark is Bookmark, as transactions run one after another.
func (m *Store) LockBookmark(ctx context.Context, id uuid.UUID) (domain.Bookmark, error) {
	return m.Bookmark(ctx, id)
}

// CreateBookmark stores a new bookmark.
func (m *Store) CreateBookmark(_ context.Context, bookmark domain.Bookmark) (domain.Bookmark, error) {
	defer m.lock()()

	if _, ok := m.s.bookmarks[bookmark.ID]; ok {
		return domain.Bookmark{}, errDuplicate
	}

	bookmark.CreatedAt = time.Now()
	bookmark.UpdatedAt = bookmark.CreatedAt
	m.s.bookmarks[bookmark.ID] = cloneBookmark(bookmark)

	return cloneBookmark(bookmark), nil
}

// UpdateBookmark replaces everything but the position.
func (m *Store) UpdateBookmark(_ context.Context, bookmark domain.Bookmark) (domain.Bookmark, error) {
	defer m.lock()()

	saved, err := get(m.s.bookmarks, bookmark.ID)
	if err != nil {
		return domain.Bookmark{}, err
	}

	bookmark.Position, bookmark.CreatedAt, bookmark.UpdatedAt = saved.Position, saved.CreatedAt, time.Now()
	m.s.bookmarks[bookmark.ID] = cloneBookmark(bookmark)

	return cloneBookmark(bookmark), nil
}

// PlaceBookmark moves a bookmark.
func (m *Store) PlaceBookmark(_ context.Context, id uuid.UUID, group string, position int) error {
	defer m.lock()()

	bookmark, err := get(m.s.bookmarks, id)
	if err != nil {
		return err
	}

	bookmark.Group, bookmark.Position = group, position
	m.s.bookmarks[id] = bookmark

	return nil
}

// DeleteBookmark removes a bookmark.
func (m *Store) DeleteBookmark(_ context.Context, id uuid.UUID) error {
	defer m.lock()()

	return remove(m.s.bookmarks, id)
}

// LockConnectors has nothing to wait for, as transactions run one after another.
func (m *Store) LockConnectors(context.Context) error { return nil }

// Connectors lists the connectors, the oldest first.
func (m *Store) Connectors(context.Context) ([]domain.Connector, error) {
	defer m.lock()()

	return slices.SortedFunc(maps.Values(m.s.connectors), func(a, b domain.Connector) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), compareIDs(a.ID, b.ID))
	}), nil
}

// Connector finds a connector by its ID.
func (m *Store) Connector(_ context.Context, id uuid.UUID) (domain.Connector, error) {
	defer m.lock()()

	return get(m.s.connectors, id)
}

// LockConnector is Connector, as transactions run one after another.
func (m *Store) LockConnector(ctx context.Context, id uuid.UUID) (domain.Connector, error) {
	return m.Connector(ctx, id)
}

// CreateConnector stores a new connector.
func (m *Store) CreateConnector(_ context.Context, connector domain.Connector) (domain.Connector, error) {
	defer m.lock()()

	if _, ok := m.s.connectors[connector.ID]; ok {
		return domain.Connector{}, errDuplicate
	}

	connector.LastStatus, connector.LastError, connector.LastPolledAt = domain.StatusUnknown, "", nil
	connector.CreatedAt = time.Now()
	connector.UpdatedAt = connector.CreatedAt
	m.s.connectors[connector.ID] = connector

	return connector, nil
}

// UpdateConnector replaces everything but the kind and how the last poll went.
func (m *Store) UpdateConnector(_ context.Context, connector domain.Connector) (domain.Connector, error) {
	defer m.lock()()

	saved, err := get(m.s.connectors, connector.ID)
	if err != nil {
		return domain.Connector{}, err
	}

	saved.Name, saved.Enabled, saved.Config = connector.Name, connector.Enabled, connector.Config
	saved.SealedSecret, saved.PollIntervalSec = connector.SealedSecret, connector.PollIntervalSec
	saved.UpdatedAt = time.Now()
	m.s.connectors[saved.ID] = saved

	return saved, nil
}

// SetConnectorStatus notes how a poll went.
func (m *Store) SetConnectorStatus(
	_ context.Context, id uuid.UUID, status domain.Status, reason string, at time.Time,
) error {
	defer m.lock()()

	connector, err := get(m.s.connectors, id)
	if err != nil {
		return err
	}

	connector.LastStatus, connector.LastError, connector.LastPolledAt = status, reason, &at
	m.s.connectors[id] = connector

	return nil
}

// DeleteConnector removes a connector.
func (m *Store) DeleteConnector(_ context.Context, id uuid.UUID) error {
	defer m.lock()()

	return remove(m.s.connectors, id)
}

// LockWidgets has nothing to wait for, as transactions run one after another.
func (m *Store) LockWidgets(context.Context) error { return nil }

// Widgets lists the widgets in their order.
func (m *Store) Widgets(context.Context) ([]domain.Widget, error) {
	defer m.lock()()

	return slices.SortedFunc(maps.Values(m.s.widgets), func(a, b domain.Widget) int {
		return cmp.Or(cmp.Compare(a.Position, b.Position), a.CreatedAt.Compare(b.CreatedAt), compareIDs(a.ID, b.ID))
	}), nil
}

// CreateWidget stores a new widget.
func (m *Store) CreateWidget(_ context.Context, widget domain.Widget) (domain.Widget, error) {
	defer m.lock()()

	if _, ok := m.s.widgets[widget.ID]; ok {
		return domain.Widget{}, errDuplicate
	}

	if err := checkPlace(widget); err != nil {
		return domain.Widget{}, err
	}

	widget.CreatedAt = time.Now()
	widget.UpdatedAt = widget.CreatedAt
	m.s.widgets[widget.ID] = widget

	return widget, nil
}

// checkPlace does what the constraints of the database do.
func checkPlace(widget domain.Widget) error {
	return errors.Join(widget.Rect().Validate(), domain.ValidateColSpan(widget.ColSpan))
}

// UpdateWidget replaces the title and the config.
func (m *Store) UpdateWidget(_ context.Context, widget domain.Widget) (domain.Widget, error) {
	defer m.lock()()

	saved, err := get(m.s.widgets, widget.ID)
	if err != nil {
		return domain.Widget{}, err
	}

	saved.Title, saved.Config = widget.Title, widget.Config
	saved.UpdatedAt = time.Now()
	m.s.widgets[saved.ID] = saved

	return saved, nil
}

// PlaceWidget moves and resizes a widget.
func (m *Store) PlaceWidget(_ context.Context, widget domain.Widget) error {
	defer m.lock()()

	saved, err := get(m.s.widgets, widget.ID)
	if err != nil {
		return err
	}

	if err := checkPlace(widget); err != nil {
		return err
	}

	saved.GridX, saved.GridY, saved.GridW, saved.GridH = widget.GridX, widget.GridY, widget.GridW, widget.GridH
	saved.ColSpan, saved.Position = widget.ColSpan, widget.Position
	m.s.widgets[saved.ID] = saved

	return nil
}

// DeleteWidget removes a widget.
func (m *Store) DeleteWidget(_ context.Context, id uuid.UUID) error {
	defer m.lock()()

	return remove(m.s.widgets, id)
}
