package embeds

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// refreshInterval is how often an open page is looked after without any event: to see that its
	// embed is still there, and for what no event tells of, such as the health of the database.
	refreshInterval = 30 * time.Second
	// settleTime is how far apart updates are, however much is measured.
	settleTime = 2 * time.Second
)

// View returns what a stranger with a token gets to see. A token that is wrong and an embed that
// is turned off are the same domain.ErrNotFound.
func (s *Service) View(ctx context.Context, token string) (View, error) {
	embed, err := s.find(ctx, token)
	if err != nil {
		return View{}, err
	}

	return s.renderInTurn(ctx, embed)
}

// Badge returns the same as a small picture.
func (s *Service) Badge(ctx context.Context, token string, look BadgeLook) ([]byte, error) {
	embed, err := s.find(ctx, token)
	if err != nil {
		return nil, err
	}

	view, err := s.renderInTurn(ctx, embed)
	if err != nil {
		return nil, err
	}

	if look.Label == "" {
		look.Label = domain.PublicText(embed.Config.BadgeLabel, maxPublicName)
	}

	return drawBadge(view, s.usualLabel(embed), look), nil
}

// usualLabel is the left side of a badge that nobody has set, or empty for the title.
func (s *Service) usualLabel(embed domain.Embed) string {
	spec, _ := s.spec(embed.Kind)

	return spec.DefaultBadgeLabel
}

func (s *Service) find(ctx context.Context, token string) (domain.Embed, error) {
	if !domain.ValidEmbedToken(token) {
		return domain.Embed{}, domain.ErrNotFound
	}

	embed, err := s.store.EmbedByToken(ctx, token)
	if err != nil {
		return domain.Embed{}, fmt.Errorf("find embed: %w", err)
	}

	if !embed.Enabled {
		return domain.Embed{}, domain.ErrNotFound
	}

	return embed, nil
}

// render makes the view of an embed. The sanitizer decides what is on it.
func (s *Service) render(ctx context.Context, embed domain.Embed) (View, error) {
	view := View{
		Kind:           string(embed.Kind),
		Title:          domain.PublicText(embed.Title, maxPublicName),
		Status:         string(domain.StatusUnknown),
		AllowedOrigins: append([]string{}, embed.AllowedOrigins...),
	}

	var err error

	switch embed.Kind {
	case domain.EmbedSystemHealth:
		s.renderHealth(ctx, &view)
	case domain.EmbedBookmarks, domain.EmbedBookmarkStatus:
		err = s.renderBookmarks(ctx, embed, &view)
	default:
		err = s.renderConnector(ctx, embed, &view)
	}

	if err != nil {
		return View{}, err
	}

	return view, nil
}

func (s *Service) renderHealth(ctx context.Context, view *View) {
	health := s.health.Health(ctx)

	view.UpdatedAt = &health.CheckedAt
	view.SystemHealth = &SystemHealthView{Database: string(health.Database.Status)}
	view.Status = string(domain.StatusDegraded)

	if health.Status == domain.HealthOK {
		view.Status = string(domain.StatusOK)
	}
}

// renderConnector shows what the plugin of an embed makes of the last poll. Without the plugin,
// nothing is known.
func (s *Service) renderConnector(ctx context.Context, embed domain.Embed, view *View) error {
	owner, _ := s.registry.OwnerOfEmbed(embed.Kind)
	spec, _ := s.registry.EmbedSpec(embed.Kind)

	sanitizer, ok := ports.Capable[ports.EmbedSanitizer](s.registry, owner, domain.CapabilityEmbeds)
	if !ok {
		return nil
	}

	connector, err := s.store.Connector(ctx, embed.SourceID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("read connector: %w", err)
	}

	// What a connector said before it was paused is not how things are now.
	if string(connector.Kind) != owner || !connector.Enabled {
		return nil
	}

	snapshots, err := s.store.LatestSnapshots(ctx, domain.SourceConnector, []uuid.UUID{connector.ID})
	if err != nil {
		return fmt.Errorf("read latest snapshot: %w", err)
	}

	if len(snapshots) == 0 {
		return nil
	}

	latest := snapshots[0]
	view.Status, view.UpdatedAt = string(latest.Status), &latest.RecordedAt

	if latest.Status == domain.StatusError {
		return nil
	}

	var hour []domain.Snapshot

	if spec.NeedsHistory {
		hour, err = s.store.SnapshotsSince(ctx, domain.SourceConnector, connector.ID, s.now().Add(-time.Hour))
		if err != nil {
			return fmt.Errorf("read snapshots: %w", err)
		}
	}

	var shown domain.EmbedPluginView

	panicked := ports.Guarded(owner, func() {
		shown, err = sanitizer.SanitizeEmbed(embed.Kind, latest, hour, connector.Config, embed.Config)
	})
	if err := errors.Join(panicked, err); err != nil {
		// Strangers get the status alone. Why is for the log.
		s.log.Warn(ctx, "a plugin cannot show an embed", "embed_id", embed.ID.String(), "plugin", owner, logging.Err(err))

		return nil
	}

	manifest, _ := s.registry.Manifest(owner)
	redaction := domain.Redaction{LocalNames: manifest.Source != domain.PluginBuiltin}

	pluginView(view, spec, redaction, shown)
	s.renderBadge(ctx, owner, embed, latest, connector.Config, redaction, view)

	return nil
}

func (s *Service) renderBadge(
	ctx context.Context, owner string, embed domain.Embed, latest domain.Snapshot, config json.RawMessage,
	redaction domain.Redaction, view *View,
) {
	renderer, ok := ports.Capable[ports.BadgeRenderer](s.registry, owner, domain.CapabilityBadges)
	if !ok {
		return
	}

	var (
		label, value, tone string
		something          bool
	)

	if err := ports.Guarded(owner, func() {
		label, value, tone, something = renderer.RenderBadge(embed.Kind, latest, config, embed.Config)
	}); err != nil {
		s.log.Warn(ctx, "a plugin cannot draw a badge", "embed_id", embed.ID.String(), "plugin", owner, logging.Err(err))

		return
	}

	if something {
		view.badge = badge{label: redaction.Text(label), value: redaction.Text(value), tone: tone}
	}
}

func (s *Service) renderBookmarks(ctx context.Context, embed domain.Embed, view *View) error {
	chosen, err := s.chosenBookmarks(ctx, embed)
	if err != nil {
		return err
	}

	// The one it was about is gone.
	if embed.Kind == domain.EmbedBookmarkStatus && len(chosen) == 0 {
		return nil
	}

	var probed []uuid.UUID

	for _, bookmark := range chosen {
		if bookmark.Probe.Type != domain.ProbeNone {
			probed = append(probed, bookmark.ID)
		}
	}

	probes := map[uuid.UUID][]domain.Snapshot{}

	if len(probed) > 0 {
		snapshots, err := s.store.RecentSnapshots(ctx, domain.SourceBookmark, probed, recentProbes)
		if err != nil {
			return fmt.Errorf("read probes: %w", err)
		}

		for _, snapshot := range snapshots {
			probes[snapshot.SourceID] = append(probes[snapshot.SourceID], snapshot)

			if view.UpdatedAt == nil || snapshot.RecordedAt.After(*view.UpdatedAt) {
				view.UpdatedAt = &snapshot.RecordedAt
			}
		}
	}

	shown := &BookmarksView{Items: []BookmarkView{}, Total: len(chosen)}

	var statuses []domain.Status

	for i, bookmark := range chosen {
		if own := probes[bookmark.ID]; len(own) > 0 {
			status := own[len(own)-1].Status
			statuses = append(statuses, status)
			shown.Checked++

			if status == domain.StatusOK {
				shown.Up++
			}
		}

		if i < maxPublicBookmarks {
			shown.Items = append(shown.Items, bookmarkView(bookmark, probes[bookmark.ID], embed.Config))
		}
	}

	view.Bookmarks = shown
	view.Status = string(bookmarksStatus(shown, statuses))

	if embed.Kind == domain.EmbedBookmarkStatus {
		view.Status = shown.Items[0].Status
	}

	return nil
}

func (s *Service) chosenBookmarks(ctx context.Context, embed domain.Embed) ([]domain.Bookmark, error) {
	if embed.Kind == domain.EmbedBookmarkStatus {
		bookmark, err := s.store.Bookmark(ctx, embed.SourceID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil, nil
		}

		if err != nil {
			return nil, fmt.Errorf("read bookmark: %w", err)
		}

		return []domain.Bookmark{bookmark}, nil
	}

	all, err := s.store.Bookmarks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}

	if embed.Config.GroupName == "" {
		return all, nil
	}

	var chosen []domain.Bookmark

	for _, bookmark := range all {
		if bookmark.Group == embed.Config.GroupName {
			chosen = append(chosen, bookmark)
		}
	}

	return chosen, nil
}

// Update is what an open page gets. The last one says that the embed is gone and has no view.
type Update struct {
	View View
	Gone bool
}

// Watch returns the view of an embed now, and again whenever something else is on it. It asks for
// the token again whenever an embed was changed, and regularly. So the channel is closed once that
// is replaced or the embed is turned off or deleted, and also when ctx ends.
func (s *Service) Watch(ctx context.Context, token string) (<-chan Update, error) {
	// Whoever tries out tokens gets no further than this.
	if _, err := s.find(ctx, token); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)

	// Before the first look, so that nothing is missed in between.
	events := s.events.Subscribe(ctx)

	embed, view, err := s.look(ctx, token, time.Now())
	if err != nil {
		cancel()

		return nil, err
	}

	updates := make(chan Update)

	go func() {
		defer cancel()
		defer close(updates)

		s.follow(ctx, token, embed, view, events, updates)
	}()

	return updates, nil
}

// look finds the embed again, and shows it as it was after some time.
func (s *Service) look(ctx context.Context, token string, since time.Time) (domain.Embed, View, error) {
	embed, err := s.find(ctx, token)
	if err != nil {
		return domain.Embed{}, View{}, err
	}

	view, err := s.shared.get(ctx, embed, since, s.renderInTurn)

	return embed, view, err
}

// lookAgain is look for a page that is open already.
func (s *Service) lookAgain(
	ctx context.Context, token string, embed domain.Embed, since time.Time, again bool,
) (domain.Embed, View, error) {
	if !again {
		view, err := s.shared.get(ctx, embed, since, s.renderInTurn)

		return embed, view, err
	}

	next, view, err := s.look(ctx, token, since)

	// That the database is down is just what this one is there to say. Whoever has it open was
	// allowed to a moment ago, and is asked for the token again once it is back.
	if err != nil && !errors.Is(err, domain.ErrNotFound) && embed.Kind == domain.EmbedSystemHealth {
		view, err = s.render(ctx, embed)

		return embed, view, err
	}

	return next, view, err
}

func (s *Service) follow(
	ctx context.Context, token string, embed domain.Embed, view View, events <-chan domain.Event, updates chan<- Update,
) {
	send := func(update Update) bool {
		select {
		case updates <- update:
			return true
		case <-ctx.Done():
			return false
		}
	}

	if !send(Update{View: view}) {
		return
	}

	refresh := time.NewTicker(refreshInterval)
	defer refresh.Stop()

	// Runs while there is something new that has not been looked at.
	settle := time.NewTimer(settleTime)
	settle.Stop()

	defer settle.Stop()

	looked, waiting := time.Now(), false

	// What is shown next must not be older than this.
	var since time.Time

	for {
		// Whether the embed itself has to be looked up again, or only what is on it.
		again := true

		select {
		case <-ctx.Done():
			return
		case event, open := <-events:
			if !open {
				return
			}

			switch {
			case aboutItself(event, embed):
				// At once: it may be gone.
				since = event.At
			case concerns(event, embed):
				since = event.At

				if !waiting {
					waiting = true

					settle.Reset(max(settleTime-time.Since(looked), 0))
				}

				continue
			default:
				continue
			}
		case <-settle.C:
			again = false
		case <-refresh.C:
			// Others who have it open are looked after at about the same time.
			if recent := time.Now().Add(-settleTime); recent.After(since) {
				since = recent
			}
		}

		settle.Stop()

		looked, waiting = time.Now(), false

		next, fresh, err := s.lookAgain(ctx, token, embed, since, again)
		if errors.Is(err, domain.ErrNotFound) {
			s.shared.forget(embed.ID)
			send(Update{Gone: true})

			return
		}

		if err != nil {
			// The page connects again, and shows what it has until then.
			if ctx.Err() == nil {
				s.log.Warn(ctx, "cannot update an embed", "embed_id", embed.ID.String(), logging.Err(err))
			}

			return
		}

		embed = next

		if reflect.DeepEqual(view, fresh) {
			continue
		}

		if view = fresh; !send(Update{View: view}) {
			return
		}
	}
}

// aboutItself says whether an event may have changed or ended the embed. A resync stands for
// events that nobody knows.
func aboutItself(event domain.Event, embed domain.Embed) bool {
	return event.Kind == domain.EventResync ||
		event.Kind == domain.EventEmbedChanged && (event.Change.ID == embed.ID || event.Change.ID == uuid.Nil)
}

// concerns says whether an event may have changed what is on the embed.
func concerns(event domain.Event, embed domain.Embed) bool {
	bookmarks := embed.Kind == domain.EmbedBookmarks || embed.Kind == domain.EmbedBookmarkStatus

	switch event.Kind {
	case domain.EventBookmarkProbe:
		return embed.Kind == domain.EmbedBookmarks || bookmarks && event.Snapshot.SourceID == embed.SourceID
	case domain.EventBookmarkChanged:
		return bookmarks
	case domain.EventConnectorSnapshot:
		return event.Snapshot.SourceID == embed.SourceID
	case domain.EventConnectorChanged:
		return !embed.Kind.Core() && (event.Change.ID == embed.SourceID || event.Change.ID == uuid.Nil)
	default:
		return false
	}
}
