package domain_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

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

	embed, err := domain.Embed{
		Kind: domain.EmbedBookmarks, Title: " Films ", Config: domain.EmbedConfig{BadgeLabel: " Up? ", GroupName: " Media "},
		AllowedOrigins: []string{"https://b.example", "https://a.example", "https://B.example"},
	}.Normalize()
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
		"connector without one":  {Kind: domain.EmbedProxmox, Title: "x"},
		"metric without a query": {Kind: domain.EmbedGrafanaMetric, Title: "x", SourceID: source},
		"odd query": {
			Kind: domain.EmbedGrafanaMetric, Title: "x", SourceID: source, Config: domain.EmbedConfig{QueryID: "sum(up)"},
		},
		"names of a tailnet": {
			Kind: domain.EmbedTailscale, Title: "x", SourceID: source, Config: domain.EmbedConfig{ShowNames: true},
		},
		"links of a cluster": {
			Kind: domain.EmbedProxmox, Title: "x", SourceID: source, Config: domain.EmbedConfig{ShowLinks: true},
		},
		"alert names of a metric": {
			Kind: domain.EmbedGrafanaMetric, Title: "x", SourceID: source,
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

		_, err := bad.Normalize()
		require.ErrorAs(t, err, &invalid, name)
	}
}
