// Package search finds things by name, whatever they are.
package search

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// MaxQuery is the longest search, in characters.
	MaxQuery = 100

	maxResults = 30
	overview   = "/"
)

// Store is what the search looks in.
type Store interface {
	Bookmarks(ctx context.Context) ([]domain.Bookmark, error)
	Widgets(ctx context.Context) ([]domain.Widget, error)
	Connectors(ctx context.Context) ([]domain.Connector, error)
	LatestSnapshots(ctx context.Context, kind domain.SourceKind, ids []uuid.UUID) ([]domain.Snapshot, error)
}

// Service searches.
type Service struct {
	store    Store
	registry *ports.PluginRegistry
}

// New returns a Service.
func New(store Store, registry *ports.PluginRegistry) *Service {
	return &Service{store: store, registry: registry}
}

// Find returns what has every word of the query in it, the best match first.
func (s *Service) Find(ctx context.Context, query string) ([]domain.SearchItem, error) {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return []domain.SearchItem{}, nil
	}

	items, err := s.items(ctx)
	if err != nil {
		return nil, err
	}

	type match struct {
		domain.SearchItem

		rank int
	}

	var matches []match

	for _, item := range items {
		if rank, ok := rate(item, words); ok {
			matches = append(matches, match{SearchItem: item, rank: rank})
		}
	}

	// Stable, so that equals stay in the order they have on their own page.
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(a.rank, b.rank) })

	found := make([]domain.SearchItem, 0, min(len(matches), maxResults))
	for _, match := range matches[:min(len(matches), maxResults)] {
		found = append(found, match.SearchItem)
	}

	return found, nil
}

// rate says how well an item fits, 0 being best, or that it does not have every word.
func rate(item domain.SearchItem, words []string) (int, bool) {
	title := strings.ToLower(item.Title)
	all := strings.ToLower(strings.Join(append([]string{item.Title, item.Subtitle}, item.Keywords...), "\n"))
	inTitle := true

	for _, word := range words {
		if !strings.Contains(all, word) {
			return 0, false
		}

		inTitle = inTitle && strings.Contains(title, word)
	}

	switch {
	case strings.HasPrefix(title, words[0]) && inTitle:
		return 0, true
	case inTitle && slices.ContainsFunc(strings.Fields(title), func(part string) bool {
		return strings.HasPrefix(part, words[0])
	}):
		return 1, true
	case inTitle:
		return 2, true
	default:
		return 3, true
	}
}

func (s *Service) items(ctx context.Context) ([]domain.SearchItem, error) {
	bookmarks, err := s.store.Bookmarks(ctx)
	if err != nil {
		return nil, fmt.Errorf("list bookmarks: %w", err)
	}

	var items []domain.SearchItem

	for _, bookmark := range bookmarks {
		items = append(items, domain.SearchItem{
			Kind:     domain.SearchBookmark,
			Title:    bookmark.Title,
			Subtitle: cmp.Or(bookmark.Description, bookmark.URL),
			URL:      bookmark.URL,
			Keywords: []string{bookmark.Group, bookmark.URL},
		})
	}

	widgets, err := s.store.Widgets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list widgets: %w", err)
	}

	for _, widget := range widgets {
		items = append(items, domain.SearchItem{
			Kind:     domain.SearchWidget,
			Title:    widget.Title,
			Subtitle: "Widget on the overview",
			URL:      overview + "#widget-" + widget.ID.String(),
			Keywords: []string{strings.ReplaceAll(string(widget.Kind), "_", " ")},
		})
	}

	connected, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}

	return append(items, connected...), nil
}

// connected lists the connectors, and what each of them knew of at its last poll.
func (s *Service) connected(ctx context.Context) ([]domain.SearchItem, error) {
	connectors, err := s.store.Connectors(ctx)
	if err != nil {
		return nil, fmt.Errorf("list connectors: %w", err)
	}

	var (
		items []domain.SearchItem
		known = map[uuid.UUID]domain.Connector{}
		ids   []uuid.UUID
	)

	for _, connector := range connectors {
		// Without its plugin, there is still the page that says so.
		manifest, ok := s.registry.Manifest(string(connector.Kind))
		if !ok {
			manifest = domain.PluginManifest{ID: string(connector.Kind)}
		}

		items = append(items, domain.SearchItem{
			Kind:     domain.SearchConnector,
			Title:    connector.Name,
			Subtitle: "Connector for " + string(connector.Kind),
			URL:      manifest.Page(),
			Keywords: []string{string(connector.Kind), manifest.Name},
		})

		if connector.Enabled {
			known[connector.ID] = connector
			ids = append(ids, connector.ID)
		}
	}

	if len(ids) == 0 {
		return items, nil
	}

	snapshots, err := s.store.LatestSnapshots(ctx, domain.SourceConnector, ids)
	if err != nil {
		return nil, fmt.Errorf("read latest snapshots: %w", err)
	}

	// All at once, as an external plugin may take its time over each.
	var (
		asking sync.WaitGroup
		found  = make([][]domain.SearchItem, len(snapshots))
	)

	for i, snapshot := range snapshots {
		connector := known[snapshot.SourceID]

		plugin, ok := ports.Capable[ports.ConnectorPlugin](s.registry, string(connector.Kind), domain.CapabilitySearch)
		if !ok {
			continue
		}

		connector.SealedSecret = ""

		asking.Go(func() {
			// One plugin that cannot make sense of what it read must not cost all other results.
			_ = ports.Guarded(string(connector.Kind), func() { found[i] = plugin.SearchItems(snapshot.Payload, connector) })
		})
	}

	asking.Wait()

	for _, item := range slices.Concat(found...) {
		item.Kind = cmp.Or(item.Kind, domain.SearchResource)
		item.URL = domain.SafeLink(item.URL)
		items = append(items, item)
	}

	return items, nil
}
