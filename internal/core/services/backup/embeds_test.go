package backup_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// share gives an installation that was filled two embeds: of its bookmark and of its connector.
func (f *fixture) share(t *testing.T) (film, cluster domain.Embed) {
	t.Helper()

	bookmark, connector := f.fill(t)

	film, err := f.embeds.Create(t.Context(), domain.Client{}, f.user.ID, domain.Embed{
		Kind: domain.EmbedBookmarkStatus, Title: "Films", SourceID: bookmark.ID, Enabled: true,
		Config: domain.EmbedConfig{BadgeLabel: "Films: up?", ShowLinks: true}, AllowedOrigins: []string{"https://notes.example.com"},
	})
	require.NoError(t, err)

	cluster, err = f.embeds.Create(t.Context(), domain.Client{}, f.user.ID, domain.Embed{
		Kind: domain.EmbedProxmox, Title: "Cluster", SourceID: connector.ID,
	})
	require.NoError(t, err)

	return film, cluster
}

func TestExportNeverHoldsEmbedTokens(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	film, cluster := f.share(t)
	file := f.export(t)

	assert.Contains(t, file, "kind: bookmark_status")
	assert.Contains(t, file, "https://notes.example.com")
	assert.Contains(t, file, "show_links: true")

	for _, secret := range []string{film.Token, cluster.Token, "token"} {
		assert.NotContains(t, file, secret)
	}
}

func TestEmbedsRoundTrip(t *testing.T) {
	t.Parallel()

	from, to := newFixture(t), newFixture(t)
	film, cluster := from.share(t)
	file := from.export(t)

	// The same connector has another ID here.
	_, connector := to.fill(t)

	result, err := to.apply(t, file)
	require.NoError(t, err)
	assert.Contains(t, result.Sections, "embeds")

	first, err := to.store.Embed(t.Context(), film.ID)
	require.NoError(t, err)
	assert.NotEqual(t, film.Token, first.Token, "an address is of one installation")
	assert.Regexp(t, `^[A-Za-z0-9_-]{32}$`, first.Token)
	assert.Equal(t, film.SourceID, first.SourceID)
	assert.Equal(t, film.Config, first.Config)
	assert.Equal(t, film.AllowedOrigins, first.AllowedOrigins)
	assert.True(t, first.Enabled)

	second, err := to.store.Embed(t.Context(), cluster.ID)
	require.NoError(t, err)
	assert.Equal(t, connector.ID, second.SourceID, "it is about the connector that is here")
	assert.False(t, second.Enabled)

	// Another time, everything is there and keeps its address.
	_, err = to.apply(t, strings.ReplaceAll(file, "notes.example.com", "blog.example.com"))
	require.NoError(t, err)

	again, err := to.store.Embed(t.Context(), film.ID)
	require.NoError(t, err)
	assert.Equal(t, first.Token, again.Token)
	assert.Equal(t, []string{"https://blog.example.com"}, again.AllowedOrigins)

	_, err = to.apply(t, "version: 1\nembeds:\n  - {kind: system_health, title: Health}\n  - {kind: bookmark_status, title: Films, source_id: "+
		uuid.NewString()+"}\n")
	require.NoError(t, err)

	all, err := to.embeds.List(t.Context())
	require.NoError(t, err)
	require.Len(t, all, 3, "found by its title, and none is removed")
	assert.Equal(t, first.Token, all[0].Token)
	assert.NotEqual(t, film.SourceID, all[0].SourceID, "what it is about may be missing here")
	assert.Equal(t, second.Token, all[1].Token)
	assert.True(t, all[2].Enabled, "unless the file says otherwise")
}

func TestImportRefusesOddEmbeds(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	film, cluster := f.share(t)
	before := f.export(t)

	for name, entry := range map[string]string{
		"a token":          "{kind: system_health, title: x, token: " + strings.Repeat("a", 32) + "}",
		"unknown option":   "{kind: system_health, title: x, config: {show_everything: true}}",
		"unknown kind":     "{kind: clock, title: x}",
		"another kind":     fmt.Sprintf("{id: %s, kind: system_health, title: x}", film.ID),
		"the wrong source": fmt.Sprintf("{kind: tailscale_overview, title: x, source_id: %s}", cluster.SourceID),
		"no source":        "{kind: proxmox_overview, title: x}",
		"odd source":       "{kind: proxmox_overview, title: x, source_id: 7}",
		"odd ID":           "{id: 7, kind: system_health, title: x}",
		"an injection":     `{kind: system_health, title: x, allowed_origins: ["https://a.example; script-src *"]}`,
		"a wildcard":       `{kind: system_health, title: x, allowed_origins: ["*"]}`,
		"twice":            fmt.Sprintf("{id: %[1]s, kind: system_health, title: x}\n  - {id: %[1]s, kind: system_health, title: x}", uuid.New()),
	} {
		var invalid *domain.InvalidError

		_, err := f.apply(t, "version: 1\nembeds:\n  - "+entry+"\n")
		require.ErrorAs(t, err, &invalid, name)
	}

	assert.Equal(t, content(t, before), content(t, f.export(t)))
}

// Titles are often those that the page suggests, so they are the same more often than not.
func TestEmbedsWithTheSameTitle(t *testing.T) {
	t.Parallel()

	const file = "version: 1\nembeds:\n  - {kind: system_health, title: Health}\n  - {kind: system_health, title: Health}\n"

	from, to := newFixture(t), newFixture(t)

	for range 2 {
		_, err := from.apply(t, file)
		require.NoError(t, err)

		all, err := from.embeds.List(t.Context())
		require.NoError(t, err)
		assert.Len(t, all, 2, "the same two the second time")
	}

	here, err := to.embeds.Create(t.Context(), domain.Client{}, to.user.ID,
		domain.Embed{Kind: domain.EmbedSystemHealth, Title: "Health", Enabled: true})
	require.NoError(t, err)

	_, err = to.apply(t, from.export(t))
	require.NoError(t, err)

	all, err := to.embeds.List(t.Context())
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, here.Token, all[0].Token)
}
