// Package embeds keeps the widgets that other pages may show, and says what is on them. What it
// gives out goes to strangers, so everything passes through sanitize.go.
package embeds

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// tokenSize is 192 bits, which become 32 letters without padding.
const tokenSize = 24

// Health says how the installation is doing.
type Health interface {
	Health(ctx context.Context) domain.Health
}

// Events tells the open pages what was changed here, and this package what is measured.
type Events interface {
	ports.EventPublisher
	Subscribe(ctx context.Context) <-chan domain.Event
}

// Options is what the service needs.
type Options struct {
	Store  ports.Store
	Events Events
	Health Health
	Log    logging.Logger
	// Now is time.Now unless set.
	Now func() time.Time
}

// Service looks after the embeds.
type Service struct {
	store  ports.Store
	events Events
	health Health
	log    logging.Logger
	now    func() time.Time
	shared sharedViews
}

// New returns a Service.
func New(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	return &Service{
		store:  opts.Store,
		events: opts.Events,
		health: opts.Health,
		log:    opts.Log.With("component", "embeds"),
		now:    opts.Now,
		shared: newSharedViews(),
	}
}

// List returns the embeds, the oldest first.
func (s *Service) List(ctx context.Context) ([]domain.Embed, error) {
	embeds, err := s.store.Embeds(ctx)
	if err != nil {
		return nil, fmt.Errorf("list embeds: %w", err)
	}

	return embeds, nil
}

// Get returns one embed.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (domain.Embed, error) {
	embed, err := s.store.Embed(ctx, id)
	if err != nil {
		return domain.Embed{}, fmt.Errorf("read embed: %w", err)
	}

	return embed, nil
}

// Create stores a new embed under a token of its own.
func (s *Service) Create(
	ctx context.Context, client domain.Client, actor uuid.UUID, embed domain.Embed,
) (domain.Embed, error) {
	embed, err := embed.Normalize()
	if err != nil {
		return domain.Embed{}, err
	}

	embed.ID, embed.Token = uuid.New(), newToken()

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		all, err := locked(ctx, tx)
		if err != nil {
			return err
		}

		if len(all) >= domain.MaxEmbeds {
			return domain.Invalid("there can be at most %d embeds", domain.MaxEmbeds)
		}

		if err := checkSource(ctx, tx, embed, false); err != nil {
			return err
		}

		if embed, err = tx.CreateEmbed(ctx, embed); err != nil {
			return fmt.Errorf("store embed: %w", err)
		}

		return audit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditEmbedCreated), embed)
	})
	if err != nil {
		return domain.Embed{}, err
	}

	s.changed(domain.ActionCreated, embed.ID)

	return embed, nil
}

// Update replaces what an embed shows and who may frame it. Its kind and its token stay.
func (s *Service) Update(
	ctx context.Context, client domain.Client, actor uuid.UUID, embed domain.Embed,
) (domain.Embed, error) {
	err := s.store.InTx(ctx, func(tx ports.Store) error {
		all, err := locked(ctx, tx)
		if err != nil {
			return err
		}

		at := indexOf(all, embed.ID)
		if at < 0 {
			return fmt.Errorf("read embed: %w", domain.ErrNotFound)
		}

		before := all[at]
		embed.Kind = before.Kind

		if embed, err = embed.Normalize(); err != nil {
			return err
		}

		// What it is about may have been deleted since. That must not keep anyone from turning
		// the embed off.
		if embed.SourceID != before.SourceID || embed.Config.QueryID != before.Config.QueryID {
			if err := checkSource(ctx, tx, embed, false); err != nil {
				return err
			}
		}

		if embed, err = tx.UpdateEmbed(ctx, embed); err != nil {
			return fmt.Errorf("store embed: %w", err)
		}

		return audit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditEmbedUpdated), embed)
	})
	if err != nil {
		return domain.Embed{}, err
	}

	s.changed(domain.ActionUpdated, embed.ID)

	return embed, nil
}

// RotateToken gives an embed another address. The old one is of no use from then on.
func (s *Service) RotateToken(
	ctx context.Context, client domain.Client, actor, id uuid.UUID,
) (domain.Embed, error) {
	var embed domain.Embed

	err := s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockEmbeds(ctx); err != nil {
			return fmt.Errorf("lock embeds: %w", err)
		}

		var err error
		if embed, err = tx.SetEmbedToken(ctx, id, newToken()); err != nil {
			return fmt.Errorf("store token: %w", err)
		}

		return audit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditEmbedRotated), embed)
	})
	if err != nil {
		return domain.Embed{}, err
	}

	s.changed(domain.ActionUpdated, id)

	return embed, nil
}

// Delete removes an embed.
func (s *Service) Delete(ctx context.Context, client domain.Client, actor, id uuid.UUID) error {
	err := s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockEmbeds(ctx); err != nil {
			return fmt.Errorf("lock embeds: %w", err)
		}

		embed, err := tx.Embed(ctx, id)
		if err != nil {
			return fmt.Errorf("read embed: %w", err)
		}

		if err := tx.DeleteEmbed(ctx, id); err != nil {
			return fmt.Errorf("delete embed: %w", err)
		}

		return audit(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditEmbedDeleted), embed)
	})
	if err != nil {
		return err
	}

	s.changed(domain.ActionDeleted, id)

	return nil
}

// Merge stores embeds that come from a file, within a transaction. One that is here already, by
// its ID or else by its kind and title, is updated and keeps its token; a new one gets a token of
// its own. The others here stay: deleting them would end addresses that are in use.
func (s *Service) Merge(ctx context.Context, tx ports.Store, embeds []domain.Embed) error {
	here, err := locked(ctx, tx)
	if err != nil {
		return err
	}

	// The IDs in the file. What has one of them is not looked for by title.
	claimed, done := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	for _, embed := range embeds {
		claimed[embed.ID] = true
	}

	total := len(here)

	for _, embed := range embeds {
		what := fmt.Sprintf("embed %q", embed.Title)

		next, err := embed.Normalize()
		if err != nil {
			return domain.InvalidIn(what, err)
		}

		if err := checkSource(ctx, tx, next, true); err != nil {
			return domain.InvalidIn(what, err)
		}

		known, isKnown := match(here, next, claimed, done)

		switch {
		case isKnown && known.Kind != next.Kind:
			return domain.Invalid("the %s is of another kind here", what)
		case isKnown:
			next.ID = known.ID
		case next.ID == uuid.Nil:
			next.ID = uuid.New()
		}

		if done[next.ID] {
			return domain.Invalid("the file names the %s twice", what)
		}

		done[next.ID] = true

		if isKnown {
			_, err = tx.UpdateEmbed(ctx, next)
		} else {
			if total++; total > domain.MaxEmbeds {
				return domain.Invalid("there can be at most %d embeds", domain.MaxEmbeds)
			}

			next.Token = newToken()
			_, err = tx.CreateEmbed(ctx, next)
		}

		if err != nil {
			return fmt.Errorf("store embed: %w", err)
		}
	}

	return nil
}

// match finds the embed that one from a file stands for. Titles may be the same, so each embed that
// is here stands for one in the file at most.
func match(here []domain.Embed, wanted domain.Embed, claimed, done map[uuid.UUID]bool) (domain.Embed, bool) {
	if at := indexOf(here, wanted.ID); at >= 0 {
		return here[at], true
	}

	for _, embed := range here {
		if embed.Kind == wanted.Kind && embed.Title == wanted.Title && !claimed[embed.ID] && !done[embed.ID] {
			return embed, true
		}
	}

	return domain.Embed{}, false
}

// Imported says that Merge was committed.
func (s *Service) Imported() { s.changed(domain.ActionImported, uuid.Nil) }

func locked(ctx context.Context, tx ports.Store) ([]domain.Embed, error) {
	if err := tx.LockEmbeds(ctx); err != nil {
		return nil, fmt.Errorf("lock embeds: %w", err)
	}

	all, err := tx.Embeds(ctx)
	if err != nil {
		return nil, fmt.Errorf("list embeds: %w", err)
	}

	return all, nil
}

func indexOf(embeds []domain.Embed, id uuid.UUID) int {
	return slices.IndexFunc(embeds, func(embed domain.Embed) bool { return embed.ID == id })
}

// checkSource says whether an embed can be about what it names. One from a file may name
// something that is not here: it shows nothing until it is given something else.
func checkSource(ctx context.Context, tx ports.Store, embed domain.Embed, mayBeGone bool) error {
	wanted := embed.Kind.Connector()

	if embed.Kind == domain.EmbedBookmarkStatus {
		_, err := tx.Bookmark(ctx, embed.SourceID)

		return sourceError(err, mayBeGone, "there is no such bookmark")
	}

	if wanted == "" {
		return nil
	}

	connector, err := tx.Connector(ctx, embed.SourceID)
	if err != nil {
		return sourceError(err, mayBeGone, "there is no such connector")
	}

	if connector.Kind != wanted {
		return domain.Invalid("an embed of the kind %s needs a connector of the kind %s", embed.Kind, wanted)
	}

	if embed.Kind == domain.EmbedGrafanaMetric && !mayBeGone && !hasQuery(connector.Config, embed.Config.QueryID) {
		return domain.Invalid("the connector has no metric with the id %q", embed.Config.QueryID)
	}

	return nil
}

func sourceError(err error, mayBeGone bool, reason string) error {
	switch {
	case errors.Is(err, domain.ErrNotFound) && mayBeGone:
		return nil
	case errors.Is(err, domain.ErrNotFound):
		return domain.Invalid("%s", reason)
	case err != nil:
		return fmt.Errorf("read source: %w", err)
	default:
		return nil
	}
}

func hasQuery(config json.RawMessage, id string) bool {
	var known struct {
		Queries []struct {
			ID string `json:"id"`
		} `json:"queries"`
	}

	if err := json.Unmarshal(config, &known); err != nil {
		return false
	}

	for _, query := range known.Queries {
		if query.ID == id {
			return true
		}
	}

	return false
}

func newToken() string {
	raw := make([]byte, tokenSize)
	// It never fails: the program ends if the system has no random numbers.
	_, _ = rand.Read(raw)

	return base64.RawURLEncoding.EncodeToString(raw)
}

func (s *Service) changed(action domain.ChangeAction, id uuid.UUID) {
	s.events.Publish(domain.Event{Kind: domain.EventEmbedChanged, Change: &domain.Change{Action: action, ID: id}})
}

// audit leaves the token out: whoever reads the log must not get the address from it.
func audit(ctx context.Context, tx ports.AuditStore, entry domain.AuditEntry, embed domain.Embed) error {
	metadata := map[string]any{
		"kind":    string(embed.Kind),
		"title":   embed.Title,
		"enabled": embed.Enabled,
	}

	if len(embed.AllowedOrigins) > 0 {
		metadata["allowed_origins"] = embed.AllowedOrigins
	}

	for name, shown := range map[string]bool{
		"show_names":       embed.Config.ShowNames,
		"show_links":       embed.Config.ShowLinks,
		"show_alert_names": embed.Config.ShowAlertNames,
	} {
		if shown {
			metadata[name] = true
		}
	}

	if err := tx.AddAudit(ctx, entry.On(domain.TargetEmbed, embed.ID.String()).With(metadata)); err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}

	return nil
}
