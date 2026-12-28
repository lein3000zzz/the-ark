package domain_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// Kinds as plugins bring them: one with names to show, one with one of several metrics, and one with
// nothing to choose.
const (
	embedNodes   domain.EmbedKind = "nodes"
	embedMetric  domain.EmbedKind = "metric"
	embedDevices domain.EmbedKind = "devices"
)

func normalize(embed domain.Embed) (domain.Embed, error) {
	spec, _ := domain.CoreEmbedSpec(embed.Kind)

	switch embed.Kind {
	case embedNodes:
		spec = domain.EmbedSpec{Kind: embed.Kind, NeedsSource: true, ConfigFields: []domain.PluginField{
			{Key: domain.EmbedFieldShowNames, Type: domain.FieldBoolean},
			{Key: "limit", Type: domain.FieldNumber}, {Key: "zone", Type: domain.FieldString, Required: true},
		}}
	case embedMetric:
		spec = domain.EmbedSpec{Kind: embed.Kind, NeedsSource: true, ConfigFields: []domain.PluginField{
			{Key: domain.EmbedFieldQueryID, Type: domain.FieldString, Required: true},
		}}
	case embedDevices:
		spec = domain.EmbedSpec{Kind: embed.Kind, NeedsSource: true}
	}

	return embed.Normalize(spec)
}

func TestNormalizeOrigin(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]string{
		"https://example.com":           "https://example.com",
		"HTTPS://Notes.Example.com":     "https://notes.example.com",
		"http://10.0.0.5:8080":          "http://10.0.0.5:8080",
		"http://localhost:3000":         "http://localhost:3000",
		"https://xn--bcher-kva.example": "https://xn--bcher-kva.example",
	} {
		origin, err := domain.NormalizeOrigin(raw)
		require.NoError(t, err, raw)
		assert.Equal(t, want, origin)
	}

	// Each of these would say something else in the header than the name of a site.
	for _, raw := range []string{
		"", "*", "https://*", "https://*.example.com", "'self'", "'none'", "https:", "https://", "example.com",
		"https://example.com; script-src *", "https://example.com;script-src", "https://example.com https://evil.example",
		"https://example.com\nX-Evil: 1", "https://example.com\r\nSet-Cookie: a=b", "https://example.com\n", " https://example.com",
		"https://example.com ", "https://example.com\t", "https://example.com\x00", "https://example.com,https://evil.example",
		"https://example.com/", "https://example.com/path", "https://example.com?a=b", "https://example.com?", "https://example.com#a",
		"https://example.com#", "https://user@example.com", "https://user:pass@example.com", "https://@example.com",
		"https://example.com:*", "https://example.com:", "https://example.com:0", "https://example.com:65536", "https://example.com:x",
		"javascript:alert(1)", "data:text/html,x", "ftp://example.com", "//example.com", "https:example.com", "https:///example.com",
		"https://[::1]", "https://[::1]:8080", "https://bücher.example", "https://example.com%0a", "https://exa'mple.com",
		`https://example.com"`, "https://example.com\\@evil.example", "https://" + strings.Repeat("a", 300) + ".example",
	} {
		var invalid *domain.InvalidError

		_, err := domain.NormalizeOrigin(raw)
		require.ErrorAs(t, err, &invalid, "%q", raw)
	}
}

func TestEmbedNormalize(t *testing.T) {
	t.Parallel()

	source := uuid.New()

	embed, err := normalize(domain.Embed{
		Kind: domain.EmbedBookmarks, Title: " Films ", Config: domain.EmbedConfig{BadgeLabel: " Up? ", GroupName: " Media "},
		AllowedOrigins: []string{"https://b.example", "https://a.example", "https://B.example"},
	})
	require.NoError(t, err)
	assert.Equal(t, "Films", embed.Title)
	assert.Equal(t, domain.EmbedConfig{BadgeLabel: "Up?", GroupName: "Media"}, embed.Config)
	assert.Equal(t, []string{"https://b.example", "https://a.example"}, embed.AllowedOrigins)

	many := make([]string, domain.MaxEmbedOrigins+1)
	for i := range many {
		many[i] = "https://" + strings.Repeat("a", i+1) + ".example"
	}

	for name, bad := range map[string]domain.Embed{
		"unknown kind":           {Kind: "clock", Title: "x"},
		"no kind":                {Title: "x"},
		"no title":               {Kind: domain.EmbedSystemHealth, Title: " "},
		"title of two lines":     {Kind: domain.EmbedSystemHealth, Title: "a\nb"},
		"source for health":      {Kind: domain.EmbedSystemHealth, Title: "x", SourceID: source},
		"source for bookmarks":   {Kind: domain.EmbedBookmarks, Title: "x", SourceID: source},
		"bookmark without one":   {Kind: domain.EmbedBookmarkStatus, Title: "x"},
		"connector without one":  {Kind: embedNodes, Title: "x"},
		"metric without a query": {Kind: embedMetric, Title: "x", SourceID: source},
		"odd query": {
			Kind: embedMetric, Title: "x", SourceID: source, Config: domain.EmbedConfig{QueryID: "sum(up)"},
		},
		"names of a tailnet": {
			Kind: embedDevices, Title: "x", SourceID: source, Config: domain.EmbedConfig{ShowNames: true},
		},
		"links of a cluster": {
			Kind: embedNodes, Title: "x", SourceID: source, Config: domain.EmbedConfig{ShowLinks: true},
		},
		"alert names of a metric": {
			Kind: embedMetric, Title: "x", SourceID: source,
			Config: domain.EmbedConfig{QueryID: "cpu", ShowAlertNames: true},
		},
		"group of a bookmark": {
			Kind: domain.EmbedBookmarkStatus, Title: "x", SourceID: source, Config: domain.EmbedConfig{GroupName: "Media"},
		},
		"label of two lines": {Kind: domain.EmbedSystemHealth, Title: "x", Config: domain.EmbedConfig{BadgeLabel: "a\nb"}},
		"long label": {
			Kind: domain.EmbedSystemHealth, Title: "x",
			Config: domain.EmbedConfig{BadgeLabel: strings.Repeat("x", domain.MaxBadgeLabel+1)},
		},
		"injected origin": {
			Kind: domain.EmbedSystemHealth, Title: "x", AllowedOrigins: []string{"https://a.example; script-src *"},
		},
		"many origins": {Kind: domain.EmbedSystemHealth, Title: "x", AllowedOrigins: many},
	} {
		var invalid *domain.InvalidError

		_, err := normalize(bad)
		require.ErrorAs(t, err, &invalid, name)
	}
}

func TestEmbedFieldsOfPlugins(t *testing.T) {
	t.Parallel()

	with := func(fields map[string]any) domain.Embed {
		return domain.Embed{Kind: embedNodes, Title: "x", SourceID: uuid.New(), Config: domain.EmbedConfig{ShowNames: true, Fields: fields}}
	}

	embed, err := normalize(with(map[string]any{"zone": "north", "limit": 3.0}))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"zone": "north", "limit": 3.0}, embed.Config.Fields)
	assert.False(t, embed.Config.IsZero())
	assert.False(t, embed.Config.SameSource(domain.EmbedConfig{ShowNames: true}))

	odd, err := normalize(with(map[string]any{"zone": "north\x00", "limit": 3}))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"zone": "north", "limit": 3.0}, odd.Config.Fields, "as the database gives it back")
	assert.True(t, odd.Config.Equal(embed.Config))
	assert.False(t, odd.Config.Equal(domain.EmbedConfig{Fields: odd.Config.Fields}))

	grouped := domain.EmbedSpec{Kind: "grouped", NeedsSource: true, ConfigFields: []domain.PluginField{{
		Key: domain.EmbedFieldGroupName, Type: domain.FieldSelect, Required: true, Options: []domain.FieldOption{{Value: "a", Label: "A"}},
	}}}

	for group, fits := range map[string]bool{"a": true, "b": false, "": false} {
		_, err := domain.Embed{
			Kind: "grouped", Title: "x", SourceID: uuid.New(), Config: domain.EmbedConfig{GroupName: group},
		}.Normalize(grouped)
		assert.Equal(t, fits, err == nil, group)
	}

	for name, fields := range map[string]map[string]any{
		"none":                    nil,
		"an empty one":            {"zone": ""},
		"of the wrong type":       {"zone": 7.0},
		"of two lines":            {"zone": "a\nb"},
		"another of a wrong type": {"zone": "north", "limit": "3"},
		"unknown":                 {"zone": "north", "secret": "x"},
		"one with its own place":  {"zone": "north", "show_names": true},
	} {
		var invalid *domain.InvalidError

		_, err := normalize(with(fields))
		require.ErrorAs(t, err, &invalid, name)
	}
}
