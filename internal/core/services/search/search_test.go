package search_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/search"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

func newSearch(t *testing.T) *search.Service {
	t.Helper()

	ctx, store := t.Context(), memstore.New()

	for i, title := range []string{"Media backup", "Backup server", "Jellyfin", "Grafana"} {
		_, err := store.CreateBookmark(ctx, domain.Bookmark{
			ID: uuid.New(), Title: title, Group: "Media", URL: "https://example.com", Position: i,
			Description: map[string]string{"Jellyfin": "Films, no backup"}[title],
		})
		require.NoError(t, err)
	}

	_, err := store.CreateWidget(ctx, domain.Widget{
		ID: uuid.New(), Kind: domain.WidgetSystemHealth, Title: "State", BoardID: domain.DefaultBoard, GridW: 3, GridH: 3, ColSpan: 1,
	})
	require.NoError(t, err)

	add := func(name string, enabled bool, payload string) {
		connector, err := store.CreateConnector(ctx, domain.Connector{
			ID: uuid.New(), Kind: "proxmox", Name: name, Enabled: enabled,
		})
		require.NoError(t, err)

		_, err = store.AddSnapshot(ctx, domain.Snapshot{
			SourceKind: domain.SourceConnector, SourceID: connector.ID, Payload: json.RawMessage(payload), RecordedAt: time.Now(),
		})
		require.NoError(t, err)
	}

	add("Home", true, `{"machines":["web-1","db-1"]}`)
	add("Old lab", false, `{"machines":["web-9"]}`)

	registry, err := ports.NewPluginRegistry(memstore.NewDriver("proxmox"))
	require.NoError(t, err)

	return search.New(store, registry)
}

func find(t *testing.T, service *search.Service, query string) []domain.SearchItem {
	t.Helper()

	found, err := service.Find(t.Context(), query)
	require.NoError(t, err)

	return found
}

func titles(items []domain.SearchItem) []string {
	all := make([]string, len(items))
	for i, item := range items {
		all[i] = item.Title
	}

	return all
}

func TestFind(t *testing.T) {
	t.Parallel()

	service := newSearch(t)

	for query, want := range map[string][]string{
		"BACKUP":        {"Backup server", "Media backup", "Jellyfin"},
		"backup media":  {"Media backup", "Backup server", "Jellyfin"},
		"system health": {"State"},
		"proxmox":       {"Home", "Old lab"},
		"web":           {"web-1"},
		"web home":      {"web-1"},
		"nothing here":  {},
		"  ":            {},
	} {
		assert.Equal(t, want, titles(find(t, service, query)), query)
	}

	machine := find(t, service, "db-1")
	require.Len(t, machine, 1)
	assert.Equal(t, domain.SearchItem{Kind: "machine", Title: "db-1", Subtitle: "Home", URL: "/proxmox?q=db-1"}, machine[0])
}

// links is a driver whose system says where things are.
type links struct{ ports.ConnectorPlugin }

func (links) Manifest() domain.PluginManifest { return memstore.BasicManifest("proxmox") }

func (links) SearchItems(json.RawMessage, domain.Connector) []domain.SearchItem {
	return []domain.SearchItem{
		{Title: "a script", URL: "javascript:alert(1)"}, {Title: "a host", URL: "//evil.example"},
		{Title: "a backslash", URL: `/\evil.example`}, {Title: "a page", URL: "/proxmox"},
		{Title: "a site", URL: "https://pve.example.com"},
	}
}

func TestAddressesOfConnectorsAreChecked(t *testing.T) {
	t.Parallel()

	store := memstore.New()
	connector, err := store.CreateConnector(t.Context(), domain.Connector{
		ID: uuid.New(), Kind: "proxmox", Name: "Home", Enabled: true,
	})
	require.NoError(t, err)

	_, err = store.AddSnapshot(t.Context(), domain.Snapshot{SourceKind: domain.SourceConnector, SourceID: connector.ID})
	require.NoError(t, err)

	registry, err := ports.NewPluginRegistry(links{memstore.NewDriver("proxmox")})
	require.NoError(t, err)

	addresses := map[string]string{}
	for _, item := range find(t, search.New(store, registry), "a") {
		addresses[item.Title] = item.URL
	}

	assert.Equal(t, map[string]string{
		"a script": "", "a host": "", "a backslash": "", "a page": "/proxmox", "a site": "https://pve.example.com",
	}, addresses)
}
