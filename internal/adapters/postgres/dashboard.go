package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres/sqlcgen"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// Advisory locks for changes to all of something. The numbers only have to differ.
const (
	bookmarksLock  = 0x61726b5f626f6f6b
	connectorsLock = 0x61726b5f636f6e6e
	widgetsLock    = 0x61726b5f77696467
)

// LockBookmarks waits for its turn and keeps it until the transaction ends.
func (s *Store) LockBookmarks(ctx context.Context) error {
	return s.queries.TakeLock(ctx, bookmarksLock)
}

// Bookmarks lists the bookmarks in their order.
func (s *Store) Bookmarks(ctx context.Context) ([]domain.Bookmark, error) {
	return all(toBookmark)(s.queries.ListBookmarks(ctx))
}

// Bookmark finds a bookmark by its ID.
func (s *Store) Bookmark(ctx context.Context, id uuid.UUID) (domain.Bookmark, error) {
	return found(toBookmark)(s.queries.GetBookmark(ctx, id))
}

// LockBookmark finds a bookmark and keeps it from changing until the transaction ends.
func (s *Store) LockBookmark(ctx context.Context, id uuid.UUID) (domain.Bookmark, error) {
	return found(toBookmark)(s.queries.LockBookmark(ctx, id))
}

// CreateBookmark stores a new bookmark.
func (s *Store) CreateBookmark(ctx context.Context, b domain.Bookmark) (domain.Bookmark, error) {
	assertions, err := json.Marshal(b.ProbeAssertions)
	if err != nil {
		return domain.Bookmark{}, fmt.Errorf("encode assertions: %w", err)
	}

	return found(toBookmark)(s.queries.CreateBookmark(ctx, sqlcgen.CreateBookmarkParams{
		ID:                 b.ID,
		GroupName:          b.Group,
		Title:              b.Title,
		Url:                b.URL,
		Description:        b.Description,
		Icon:               b.Icon,
		ProbeType:          string(b.Probe.Type),
		ProbeTarget:        b.Probe.Target,
		ProbeIntervalSec:   int32(b.Probe.IntervalSec), //nolint:gosec // G115: at most a day.
		ProbeTlsSkipVerify: b.Probe.TLSSkipVerify,
		Position:           int32(b.Position), //nolint:gosec // G115: there are at most 500.
		ProbeAssertions:    assertions,
	}))
}

// UpdateBookmark replaces everything but the position.
func (s *Store) UpdateBookmark(ctx context.Context, b domain.Bookmark) (domain.Bookmark, error) {
	assertions, err := json.Marshal(b.ProbeAssertions)
	if err != nil {
		return domain.Bookmark{}, fmt.Errorf("encode assertions: %w", err)
	}

	return found(toBookmark)(s.queries.UpdateBookmark(ctx, sqlcgen.UpdateBookmarkParams{
		ID:                 b.ID,
		GroupName:          b.Group,
		Title:              b.Title,
		Url:                b.URL,
		Description:        b.Description,
		Icon:               b.Icon,
		ProbeType:          string(b.Probe.Type),
		ProbeTarget:        b.Probe.Target,
		ProbeIntervalSec:   int32(b.Probe.IntervalSec), //nolint:gosec // G115: at most a day.
		ProbeTlsSkipVerify: b.Probe.TLSSkipVerify,
		ProbeAssertions:    assertions,
	}))
}

// PlaceBookmark moves a bookmark.
func (s *Store) PlaceBookmark(ctx context.Context, id uuid.UUID, group string, position int) error {
	return changed(s.queries.PlaceBookmark(ctx, sqlcgen.PlaceBookmarkParams{
		ID: id, GroupName: group, Position: int32(position), //nolint:gosec // G115: there are at most 500.
	}))
}

// DeleteBookmark removes a bookmark.
func (s *Store) DeleteBookmark(ctx context.Context, id uuid.UUID) error {
	return changed(s.queries.DeleteBookmark(ctx, id))
}

// LockConnectors waits for its turn and keeps it until the transaction ends.
func (s *Store) LockConnectors(ctx context.Context) error {
	return s.queries.TakeLock(ctx, connectorsLock)
}

// Connectors lists the connectors, the oldest first.
func (s *Store) Connectors(ctx context.Context) ([]domain.Connector, error) {
	return all(toConnector)(s.queries.ListConnectors(ctx))
}

// Connector finds a connector by its ID.
func (s *Store) Connector(ctx context.Context, id uuid.UUID) (domain.Connector, error) {
	return found(toConnector)(s.queries.GetConnector(ctx, id))
}

// LockConnector finds a connector and keeps it from changing until the transaction ends.
func (s *Store) LockConnector(ctx context.Context, id uuid.UUID) (domain.Connector, error) {
	return found(toConnector)(s.queries.LockConnector(ctx, id))
}

// CreateConnector stores a new connector.
func (s *Store) CreateConnector(ctx context.Context, c domain.Connector) (domain.Connector, error) {
	return found(toConnector)(s.queries.CreateConnector(ctx, sqlcgen.CreateConnectorParams{
		ID:               c.ID,
		Kind:             string(c.Kind),
		Name:             c.Name,
		Enabled:          c.Enabled,
		Config:           c.Config,
		SecretCiphertext: c.SealedSecret,
		PollIntervalSec:  int32(c.PollIntervalSec), //nolint:gosec // G115: at most a day.
	}))
}

// UpdateConnector replaces everything but the kind and how the last poll went.
func (s *Store) UpdateConnector(ctx context.Context, c domain.Connector) (domain.Connector, error) {
	return found(toConnector)(s.queries.UpdateConnector(ctx, sqlcgen.UpdateConnectorParams{
		ID:               c.ID,
		Name:             c.Name,
		Enabled:          c.Enabled,
		Config:           c.Config,
		SecretCiphertext: c.SealedSecret,
		PollIntervalSec:  int32(c.PollIntervalSec), //nolint:gosec // G115: at most a day.
	}))
}

// SetConnectorStatus notes how a poll went.
func (s *Store) SetConnectorStatus(
	ctx context.Context, id uuid.UUID, status domain.Status, reason string, at time.Time,
) error {
	return changed(s.queries.SetConnectorStatus(ctx, sqlcgen.SetConnectorStatusParams{
		ID: id, LastStatus: string(status), LastError: reason, PolledAt: at,
	}))
}

// DeleteConnector removes a connector.
func (s *Store) DeleteConnector(ctx context.Context, id uuid.UUID) error {
	return changed(s.queries.DeleteConnector(ctx, id))
}

// LockWidgets waits for its turn and keeps it until the transaction ends.
func (s *Store) LockWidgets(ctx context.Context) error { return s.queries.TakeLock(ctx, widgetsLock) }

// Widgets lists the widgets in their order.
func (s *Store) Widgets(ctx context.Context) ([]domain.Widget, error) {
	return all(toWidget)(s.queries.ListWidgets(ctx))
}

// CreateWidget stores a new widget.
//
//nolint:gosec // G115: the cells and columns are few, and there are at most 50 widgets.
func (s *Store) CreateWidget(ctx context.Context, w domain.Widget) (domain.Widget, error) {
	return found(toWidget)(s.queries.CreateWidget(ctx, sqlcgen.CreateWidgetParams{
		ID:       w.ID,
		Kind:     string(w.Kind),
		Title:    w.Title,
		Config:   w.Config,
		ColSpan:  int32(w.ColSpan),
		Position: int32(w.Position),
		BoardID:  w.BoardID,
		GridX:    int32(w.GridX),
		GridY:    int32(w.GridY),
		GridW:    int32(w.GridW),
		GridH:    int32(w.GridH),
	}))
}

// UpdateWidget replaces the title and the config.
func (s *Store) UpdateWidget(ctx context.Context, w domain.Widget) (domain.Widget, error) {
	return found(toWidget)(s.queries.UpdateWidget(ctx, sqlcgen.UpdateWidgetParams{
		ID: w.ID, Title: w.Title, Config: w.Config,
	}))
}

// PlaceWidget moves and resizes a widget.
//
//nolint:gosec // G115: the cells and columns are few, and there are at most 50 widgets.
func (s *Store) PlaceWidget(ctx context.Context, w domain.Widget) error {
	return changed(s.queries.PlaceWidget(ctx, sqlcgen.PlaceWidgetParams{
		ID:       w.ID,
		ColSpan:  int32(w.ColSpan),
		Position: int32(w.Position),
		GridX:    int32(w.GridX),
		GridY:    int32(w.GridY),
		GridW:    int32(w.GridW),
		GridH:    int32(w.GridH),
	}))
}

// DeleteWidget removes a widget.
func (s *Store) DeleteWidget(ctx context.Context, id uuid.UUID) error {
	return changed(s.queries.DeleteWidget(ctx, id))
}

func toBookmark(row sqlcgen.Bookmark) domain.Bookmark {
	bookmark := domain.Bookmark{
		ID:          row.ID,
		Group:       row.GroupName,
		Title:       row.Title,
		URL:         row.Url,
		Description: row.Description,
		Icon:        row.Icon,
		Probe: domain.Probe{
			Type:          domain.ProbeType(row.ProbeType),
			Target:        row.ProbeTarget,
			IntervalSec:   int(row.ProbeIntervalSec),
			TLSSkipVerify: row.ProbeTlsSkipVerify,
		},
		Position:  int(row.Position),
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}

	// Damaged ones are none at all, as a bookmark is of use without them.
	if err := json.Unmarshal(row.ProbeAssertions, &bookmark.ProbeAssertions); err != nil {
		bookmark.ProbeAssertions = domain.ProbeAssertions{}
	}

	return bookmark
}

func toConnector(row sqlcgen.Connector) domain.Connector {
	return domain.Connector{
		ID:              row.ID,
		Kind:            domain.ConnectorKind(row.Kind),
		Name:            row.Name,
		Enabled:         row.Enabled,
		Config:          row.Config,
		SealedSecret:    row.SecretCiphertext,
		PollIntervalSec: int(row.PollIntervalSec),
		LastStatus:      domain.Status(row.LastStatus),
		LastError:       row.LastError,
		LastPolledAt:    row.LastPolledAt,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

func toWidget(row sqlcgen.DashboardWidget) domain.Widget {
	return domain.Widget{
		ID:        row.ID,
		Kind:      domain.WidgetKind(row.Kind),
		Title:     row.Title,
		Config:    row.Config,
		BoardID:   row.BoardID,
		GridX:     int(row.GridX),
		GridY:     int(row.GridY),
		GridW:     int(row.GridW),
		GridH:     int(row.GridH),
		ColSpan:   int(row.ColSpan),
		Position:  int(row.Position),
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}
}
