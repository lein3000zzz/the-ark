package webhook

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestScrub(t *testing.T) {
	t.Parallel()

	given := secret{
		URL:           "https://Hooks.example.com:8443/services/T0%2Fhunter2/B0-token?key=hunter2%2Fkey&b=2",
		SigningSecret: `sign "these" /it`,
	}

	for _, leak := range []string{
		given.URL, url.QueryEscape(given.URL), strings.ToLower(url.PathEscape(given.URL)), strconv.Quote(given.URL),
		"hooks.example.com", "hooks.example.com:8443", "/services/T0/hunter2/B0-token", "/services/T0%2fhunter2/B0-token",
		"key=hunter2%2Fkey&b=2", "hunter2/key", "hunter2%2fkey", "B0-token", "services",
		given.SigningSecret, url.QueryEscape(given.SigningSecret), url.PathEscape(given.SigningSecret), strconv.Quote(given.SigningSecret),
	} {
		text := given.scrub("dial " + leak + ": refused")

		assert.True(t, strings.HasPrefix(text, "dial ") && strings.HasSuffix(text, ": refused"), text)

		for _, part := range []string{"hunter2", "hooks", "example", "token", "services", "these"} {
			assert.NotContains(t, strings.ToLower(text), part, leak)
		}
	}

	assert.Equal(t, "connection refused", secret{URL: "http://a/"}.scrub("connection refused"), "a letter gives nothing away")
	assert.Equal(t, "connection refused", secret{}.scrub("connection refused"))
}
