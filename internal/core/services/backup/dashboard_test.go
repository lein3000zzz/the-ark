package backup_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
)

// fill gives an installation something of everything.
func (f *fixture) fill(t *testing.T) (domain.Bookmark, domain.Connector) {
	t.Helper()

	ctx := t.Context()

	_, err := f.bookmarks.Create(ctx, domain.Client{}, f.user.ID, domain.Bookmark{Title: "Plain", URL: "https://a.example.com"})
	require.NoError(t, err)

	bookmark, err := f.bookmarks.Create(ctx, domain.Client{}, f.user.ID, domain.Bookmark{
		Group: "Media", Title: "Films: 100% #1", URL: "https://films.example.com/?a=1&b=2", Description: "- not a list", Icon: "🎬",
		Probe: domain.Probe{Type: domain.ProbeTCP, Target: "films:443", IntervalSec: 120, TLSSkipVerify: true},
	})
	require.NoError(t, err)

	_, err = f.widgets.List(ctx)
	require.NoError(t, err)

	_, err = f.widgets.Create(ctx, domain.WidgetDraft{Widget: domain.Widget{
		Kind: domain.WidgetBookmarks, Title: "Films", ColSpan: 2,
		Config: json.RawMessage(`{"group":"Media","limit":8006,"ratio":0.5,"flags":[true,null]}`),
	}})
	require.NoError(t, err)

	connector, err := f.connectors.Create(ctx, domain.Client{}, f.user.ID, "proxmox", telemetry.ConnectorInput{
		Name: "Home", Enabled: false, PollIntervalSec: 45,
		Config: json.RawMessage(`{"url":"https://pve.example.com:8006","note":"basement"}`),
		Secret: json.RawMessage(`{"token":"` + connectorToken + `"}`),
	})
	require.NoError(t, err)

	return bookmark.Bookmark, connector
}

func (f *fixture) export(t *testing.T) string {
	t.Helper()

	raw, err := f.Export(t.Context(), f.user)
	require.NoError(t, err)

	return string(raw)
}

// content is a file without what differs between two exports of the same.
func content(t *testing.T, file string) string {
	t.Helper()

	_, sections, found := strings.Cut(file, "\nmail:")
	require.True(t, found)

	return sections
}

func TestExportNeverHoldsConnectorSecrets(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, connector := f.fill(t)

	stored, err := f.store.Connector(t.Context(), connector.ID)
	require.NoError(t, err)
	require.Contains(t, stored.SealedSecret, "v1:")

	file := f.export(t)
	assert.Contains(t, file, "url: https://pve.example.com:8006")
	assert.Contains(t, file, "title: 'Films: 100% #1'")

	for _, secret := range []string{connectorToken, stored.SealedSecret, "v1:", "token", "ciphertext", "secret", mailPassword} {
		assert.NotContains(t, file, secret)
	}
}

func TestDashboardRoundTrip(t *testing.T) {
	t.Parallel()

	from, to := newFixture(t), newFixture(t)
	bookmark, connector := from.fill(t)
	file := from.export(t)

	// What is there already is replaced.
	_, err := to.bookmarks.Create(t.Context(), domain.Client{}, to.user.ID,
		domain.Bookmark{Title: "Old", URL: "https://old.example.com"})
	require.NoError(t, err)
	_, err = to.widgets.List(t.Context())
	require.NoError(t, err)

	queue := to.hub.Subscribe(t.Context())

	result, err := to.apply(t, file)
	require.NoError(t, err)
	assert.Equal(t, []string{"mail", "bookmarks", "connectors", "widgets", "security"}, result.Sections)
	assert.Equal(t, []string{"Home"}, result.IncompleteConnectors)

	for _, kind := range []domain.EventKind{
		domain.EventBookmarkChanged, domain.EventWidgetChanged, domain.EventConnectorChanged,
	} {
		assert.Equal(t, kind, (<-queue).Kind)
	}

	assert.Equal(t, content(t, file), content(t, to.export(t)), "the second export says the same")

	saved, err := to.store.Bookmark(t.Context(), bookmark.ID)
	require.NoError(t, err)
	assert.Equal(t, bookmark.Probe, saved.Probe)
	assert.Equal(t, bookmark.Description, saved.Description)

	list, err := to.widgets.List(t.Context())
	require.NoError(t, err)
	require.Len(t, list, 3)
	assert.JSONEq(t, `{"group":"Media","limit":8006,"ratio":0.5,"flags":[true,null]}`, string(list[2].Config))
	assert.Equal(t, 2, list[2].ColSpan)

	imported, err := to.store.Connector(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.False(t, imported.HasSecret())
	assert.False(t, imported.Enabled)
	assert.Equal(t, 45, imported.PollIntervalSec)

	// Without its credentials it says so, rather than asking the system without them.
	polled, _, err := to.connectors.PollNow(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.Contains(t, polled.LastError, "credentials are missing")

	entries, err := to.store.AuditPage(t.Context(), 0, 1)
	require.NoError(t, err)
	assert.NotContains(t, fmt.Sprintf("%+v", entries), "token")
}

func rectsOf(t *testing.T, f *fixture) (titles []string, rects []domain.GridRect) {
	t.Helper()

	list, err := f.widgets.List(t.Context())
	require.NoError(t, err)

	for _, widget := range list {
		titles, rects = append(titles, widget.Title), append(rects, widget.Rect())
	}

	return titles, rects
}

func TestTheGridIsKept(t *testing.T) {
	t.Parallel()

	from, to := newFixture(t), newFixture(t)
	from.fill(t)

	list, err := from.widgets.List(t.Context())
	require.NoError(t, err)

	places := make([]domain.WidgetPlace, len(list))

	for i, rect := range []domain.GridRect{{X: 5, Y: 0, W: 7, H: 2}, {X: 5, Y: 2, W: 7, H: 5}, {X: 0, Y: 0, W: 5, H: 7}} {
		places[i] = domain.WidgetPlace{ID: list[i].ID, Grid: domain.GridWish{X: &rect.X, Y: &rect.Y, W: &rect.W, H: &rect.H}}
	}

	require.NoError(t, from.widgets.Reorder(t.Context(), places))

	file := from.export(t)
	assert.Contains(t, file, "board_id: default\n    grid_x: 0\n    grid_y: 0\n    grid_w: 5\n    grid_h: 7\n")

	_, err = to.apply(t, file)
	require.NoError(t, err)

	titles, rects := rectsOf(t, to)
	assert.Equal(t, []string{"Films", "System health", "Bookmarks"}, titles)
	assert.Equal(t, []domain.GridRect{{X: 0, Y: 0, W: 5, H: 7}, {X: 5, Y: 0, W: 7, H: 2}, {X: 5, Y: 2, W: 7, H: 5}}, rects)
	assert.Equal(t, content(t, file), content(t, to.export(t)))
}

// Files from before there was a grid say how many of four columns a widget takes, in order.
func TestOlderLayoutsArePutOnTheGrid(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	_, err := f.apply(t, `version: 1
widgets:
  - {kind: system_health, title: Health, col_span: 1}
  - {kind: bookmarks, title: Links, col_span: 3}
  - {kind: proxmox_overview, title: Home, col_span: 2}
  - {kind: bookmarks, title: Wide, col_span: 4}
`)
	require.NoError(t, err)

	titles, rects := rectsOf(t, f)
	assert.Equal(t, []string{"Health", "Links", "Home", "Wide"}, titles)
	assert.Equal(t, []domain.GridRect{
		{X: 0, Y: 0, W: 3, H: 3}, {X: 3, Y: 0, W: 9, H: 4}, {X: 0, Y: 4, W: 6, H: 4}, {X: 0, Y: 8, W: 12, H: 4},
	}, rects)

	// By numbers, and one with a place among others without.
	_, err = f.apply(t, `version: 1
widgets:
  - {kind: bookmarks, title: Second, position: 1, col_span: 2}
  - {kind: bookmarks, title: First, position: 0, col_span: 2}
`)
	require.NoError(t, err)

	titles, _ = rectsOf(t, f)
	assert.Equal(t, []string{"First", "Second"}, titles)

	_, err = f.apply(t, `version: 1
widgets:
  - {kind: bookmarks, title: Free, col_span: 2}
  - {kind: bookmarks, title: Placed, grid_x: 0, grid_y: 5, grid_w: 8, grid_h: 3}
`)
	require.NoError(t, err)

	titles, rects = rectsOf(t, f)
	assert.Equal(t, []string{"Placed", "Free"}, titles)
	assert.Equal(t, []domain.GridRect{{X: 0, Y: 0, W: 8, H: 3}, {X: 0, Y: 3, W: 6, H: 4}}, rects)

	for _, bad := range []string{
		"grid_x: 9, grid_y: 0, grid_w: 6", "grid_w: 1", "grid_h: 13", "grid_x: 3", "grid_x: 0, grid_y: -1", "board_id: other",
	} {
		var invalid *domain.InvalidError

		_, err := f.apply(t, "version: 1\nwidgets:\n  - {kind: bookmarks, title: Bad, "+bad+"}\n")
		require.ErrorAs(t, err, &invalid, bad)
		assert.Contains(t, invalid.Reason, `widget "Bad"`)
	}
}

// How a widget looks is kept, and it stays about the same connector where that has another ID.
func TestWidgetsStayAboutTheirConnector(t *testing.T) {
	t.Parallel()

	from, to := newFixture(t), newFixture(t)
	_, there := from.fill(t)
	_, here := to.fill(t)
	require.NotEqual(t, there.ID, here.ID)

	gone := uuid.NewString()
	config := `{"density":"detailed","guest_filter":"all","max_items":10,"show_nodes":false,"connector_id":%q}`

	for _, id := range []string{there.ID.String(), gone, "odd"} {
		_, err := from.widgets.Create(t.Context(), domain.WidgetDraft{Widget: domain.Widget{
			Kind: "proxmox_overview", Title: "Home", Config: json.RawMessage(fmt.Sprintf(config, id)),
		}})
		require.NoError(t, err)
	}

	_, err := to.apply(t, from.export(t))
	require.NoError(t, err)

	list, err := to.widgets.List(t.Context())
	require.NoError(t, err)
	require.Len(t, list, 6)

	for i, id := range []string{here.ID.String(), gone, "odd"} {
		assert.JSONEq(t, fmt.Sprintf(config, id), string(list[3+i].Config))
	}
}

func TestImportOverItselfKeepsProbesAndSecrets(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	bookmark, connector := f.fill(t)

	_, err := telemetry.Record(t.Context(), f.store, domain.Snapshot{
		SourceKind: domain.SourceBookmark, SourceID: bookmark.ID, Status: domain.StatusOK, RecordedAt: f.user.CreatedAt,
	}, nil)
	require.NoError(t, err)

	file := f.export(t)
	result, err := f.apply(t, file)
	require.NoError(t, err)
	assert.Empty(t, result.IncompleteConnectors)

	latest, err := f.store.LatestSnapshots(t.Context(), domain.SourceBookmark, []uuid.UUID{bookmark.ID})
	require.NoError(t, err)
	assert.Len(t, latest, 1)

	saved, err := f.store.Connector(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.Equal(t, connector.SealedSecret, saved.SealedSecret)

	// A file from elsewhere must not send the saved credentials to a server it names.
	result, err = f.apply(t, strings.ReplaceAll(file, "pve.example.com", "evil.example"))
	require.NoError(t, err)
	assert.Equal(t, []string{"Home"}, result.IncompleteConnectors)

	saved, err = f.store.Connector(t.Context(), connector.ID)
	require.NoError(t, err)
	assert.False(t, saved.HasSecret())
}

func TestConnectorsAreMatchedByName(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, connector := f.fill(t)

	result, err := f.apply(t, `version: 1
connectors:
  - kind: proxmox
    name: Home
    poll_interval_sec: 90
    config: {url: "https://pve.example.com:8006"}
  - kind: proxmox
    name: Lab
    config: {url: "https://lab.example.com:8006"}
`)
	require.NoError(t, err)
	assert.Equal(t, []string{"Lab"}, result.IncompleteConnectors)

	all, err := f.connectors.List(t.Context())
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, connector.ID, all[0].ID)
	assert.Equal(t, 90, all[0].PollIntervalSec)
	assert.True(t, all[0].Enabled, "unless the file says otherwise")
	assert.True(t, all[0].HasSecret())

	// One that a file does not name keeps its credentials, and its place.
	_, err = f.apply(t, "version: 1\nconnectors: []\n")
	require.NoError(t, err)

	all, err = f.connectors.List(t.Context())
	require.NoError(t, err)
	assert.Len(t, all, 2)
}

// Files from before there were bookmarks have no word about them.
func TestOlderFileLeavesTheDashboardAlone(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.fill(t)

	before := f.export(t)

	result, err := f.apply(t, "version: 1\nmetadata:\n  name: The Ark\n  app_version: 0.2.0\n"+
		"  public_url: https://ark.example.com\n  exported_at: 2026-01-01T00:00:00Z\n"+
		"mail:\n  from_name: The Ark\nsecurity:\n  email_2fa_enabled: true\n")
	require.NoError(t, err)
	assert.Equal(t, []string{"mail", "security"}, result.Sections)
	assert.Equal(t, content(t, before), content(t, f.export(t)))

	result, err = f.apply(t, "version: 1\nbookmarks: []\n")
	require.NoError(t, err)
	assert.Equal(t, []string{"bookmarks"}, result.Sections)

	list, err := f.bookmarks.List(t.Context())
	require.NoError(t, err)
	assert.Empty(t, list, "an empty list is a list")
}

func TestImportRefusesTheSameThingTwice(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	bookmark, connector := f.fill(t)
	before := f.export(t)

	for _, file := range []string{
		"version: 1\nbookmarks:\n" + strings.Repeat(
			fmt.Sprintf("  - {id: %s, title: x, url: 'https://x.example'}\n", bookmark.ID), 2),
		"version: 1\nconnectors:\n" + strings.Repeat(
			fmt.Sprintf("  - {id: %s, kind: proxmox, name: x, config: {url: 'https://x.example'}}\n", connector.ID), 2),
		"version: 1\nconnectors:\n" + strings.Repeat(
			fmt.Sprintf("  - {id: %s, kind: proxmox, name: x, config: {url: 'https://x.example'}}\n", uuid.New()), 2),
		"version: 1\nconnectors:\n" + strings.Repeat(
			"  - {kind: proxmox, name: x, config: {url: 'https://x.example'}}\n", 2),
		"version: 1\nbookmarks:\n  - {id: 7, title: x, url: 'https://x.example'}\n",
	} {
		var invalid *domain.InvalidError

		_, err := f.apply(t, file)
		require.ErrorAs(t, err, &invalid, file)
	}

	assert.Equal(t, content(t, before), content(t, f.export(t)))
}

// A small file must not become a large one in memory, or in the answer.
func TestImportRefusesFilesThatGrow(t *testing.T) {
	t.Parallel()

	widget := "version: 1\nwidgets:\n  - kind: bookmarks\n    title: x\n    config:\n"
	keys := make([]string, 2000)

	for i := range keys {
		keys[i] = fmt.Sprintf("      k%d: 1\n", i)
	}

	for name, file := range map[string]string{
		"aliases":       widget + "      a: &a " + strings.Repeat("x", 100_000) + "\n      b: [" + strings.Repeat("*a, ", 50_000) + "]\n",
		"repeated keys": widget + strings.Repeat("      a: 1\n", 20_000),
		"many keys":     widget + strings.Join(keys, ""),
	} {
		var invalid *domain.InvalidError

		_, err := newFixture(t).apply(t, file)
		require.ErrorAs(t, err, &invalid, name)
		assert.Less(t, len(invalid.Reason), 600, name)
	}
}

// The same connector has another ID in another installation.
func TestConnectorsOfAnotherInstallationAreMatchedByName(t *testing.T) {
	t.Parallel()

	from, to := newFixture(t), newFixture(t)
	from.fill(t)
	_, connector := to.fill(t)

	result, err := to.apply(t, from.export(t))
	require.NoError(t, err)
	assert.Empty(t, result.IncompleteConnectors)

	all, err := to.connectors.List(t.Context())
	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, connector.ID, all[0].ID)
	assert.True(t, all[0].HasSecret(), "it leads to the same place")
}
