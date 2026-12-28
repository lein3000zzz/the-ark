package alerts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

func errMuteLength() error {
	return domain.Invalid("something can be muted for up to %d days", int(domain.MaxMute.Hours()/hoursOfDay))
}

// Mutes lists what is muted now, apart from rules and incidents.
func (s *Service) Mutes(ctx context.Context) ([]domain.AlertMute, error) {
	mutes, err := s.store.AlertMutes(ctx, s.now().UTC())
	if err != nil {
		return nil, fmt.Errorf("list mutes: %w", err)
	}

	return mutes, nil
}

// AddMute mutes everything, or everything about a source, for a while. It takes the place of a mute that
// is about the same. entry says who did it.
func (s *Service) AddMute(
	ctx context.Context, entry domain.AuditEntry, mute domain.AlertMute, length time.Duration,
) (domain.AlertMute, error) {
	if length <= 0 || length > domain.MaxMute {
		return domain.AlertMute{}, errMuteLength()
	}

	now := s.now().UTC()
	mute.ID, mute.CreatedAt, mute.Until = uuid.New(), now, now.Add(length)

	details := map[string]any{"scope": string(mute.Scope), "for": length.String()}

	switch mute.Scope {
	case domain.MuteGlobal:
		mute.SourceKind, mute.SourceID = "", uuid.Nil
	case domain.MuteSource:
		from, err := s.source(ctx, mute.SourceKind, mute.SourceID)
		if err != nil {
			return domain.AlertMute{}, err
		}

		details["source"] = from.name
	default:
		return domain.AlertMute{}, domain.Invalid("the scope must be one of global and source")
	}

	err := s.locked(ctx, func(tx ports.Store) error {
		mutes, err := tx.AlertMutes(ctx, now)
		if err != nil {
			return fmt.Errorf("list mutes: %w", err)
		}

		if len(mutes) >= domain.MaxAlertMutes {
			return domain.Invalid("there can be at most %d mutes", domain.MaxAlertMutes)
		}

		if err := dropMutes(ctx, tx, mutes, func(other domain.AlertMute) bool {
			return other.Scope == mute.Scope && other.SourceKind == mute.SourceKind && other.SourceID == mute.SourceID
		}); err != nil {
			return err
		}

		if err := tx.AddAlertMute(ctx, mute); err != nil {
			return fmt.Errorf("store mute: %w", err)
		}

		return addAudit(ctx, tx, entry.With(details))
	})
	if err != nil {
		return domain.AlertMute{}, err
	}

	s.changed()

	return mute, nil
}

func dropMutes(ctx context.Context, tx ports.Store, mutes []domain.AlertMute, which func(domain.AlertMute) bool) error {
	for _, mute := range mutes {
		if !which(mute) {
			continue
		}

		if err := tx.DeleteAlertMute(ctx, mute.ID); err != nil && !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("delete mute: %w", err)
		}
	}

	return nil
}

// EndMute ends a mute early.
func (s *Service) EndMute(ctx context.Context, entry domain.AuditEntry, id uuid.UUID) error {
	return s.endMutes(ctx, entry, func(tx ports.Store) error {
		return wrap("delete mute", tx.DeleteAlertMute(ctx, id))
	})
}

// EndGlobalMute ends the one that is about everything, if there is one.
func (s *Service) EndGlobalMute(ctx context.Context, entry domain.AuditEntry) error {
	return s.endMutes(ctx, entry, func(tx ports.Store) error {
		mutes, err := tx.AlertMutes(ctx, s.now().UTC())
		if err != nil {
			return fmt.Errorf("list mutes: %w", err)
		}

		return dropMutes(ctx, tx, mutes, func(mute domain.AlertMute) bool { return mute.Scope == domain.MuteGlobal })
	})
}

func (s *Service) endMutes(ctx context.Context, entry domain.AuditEntry, end func(tx ports.Store) error) error {
	err := s.locked(ctx, func(tx ports.Store) error {
		if err := end(tx); err != nil {
			return err
		}

		return addAudit(ctx, tx, entry)
	})
	if err != nil {
		return err
	}

	s.changed()

	return nil
}

// source finds a bookmark or a connector.
func (s *Service) source(ctx context.Context, kind domain.SourceKind, id uuid.UUID) (source, error) {
	return findSource(ctx, s.registry, s.store, kind, id)
}

func findSource(
	ctx context.Context, registry *ports.PluginRegistry, store ports.Store, kind domain.SourceKind, id uuid.UUID,
) (source, error) {
	var (
		found source
		err   error
	)

	switch kind {
	case domain.SourceBookmark:
		var bookmark domain.Bookmark

		bookmark, err = store.Bookmark(ctx, id)
		found = bookmarkSource(bookmark)
	case domain.SourceConnector:
		var connector domain.Connector

		connector, err = store.Connector(ctx, id)
		found = connectorSource(registry, connector)
	default:
		return source{}, domain.Invalid("the source must be a bookmark or a connector")
	}

	if errors.Is(err, domain.ErrNotFound) {
		return source{}, domain.Invalid("there is no such %s", kind)
	}

	if err != nil {
		return source{}, fmt.Errorf("read %s: %w", kind, err)
	}

	return found, nil
}
