package github_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/github"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

type object = map[string]any

func serve(t *testing.T, handler http.HandlerFunc) github.Options {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return github.Options{APIURL: server.URL, Repo: "ada/ark"}
}

func releases(entries ...object) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(entries) }
}

func published(tag string, more ...object) object {
	entry := object{
		"tag_name": tag, "name": "The Ark " + tag, "body": "## New\r\n* things", "draft": false, "prerelease": false,
		"html_url": "https://github.com/ada/ark/releases/tag/" + tag, "published_at": "2026-05-06T07:08:09Z",
	}

	for _, change := range more {
		for key, value := range change {
			entry[key] = value
		}
	}

	return entry
}

func TestLatest(t *testing.T) {
	t.Parallel()

	opts := serve(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/repos/ada/ark/releases", r.URL.Path)
		assert.Equal(t, "Bearer github-secret", r.Header.Get("Authorization"))

		releases(
			published("v3.0.0", object{"draft": true, "published_at": nil}),
			published("v2.1.0", object{"prerelease": true}),
			published("v2.0.0-rc.1"),
			published("nightly"),
			published("9.9.9"),
			// A fix for an older version, published last.
			published("v1.9.1"),
			published("v1.10.0"),
			published("v1.9.0"),
		)(w, r)
	})
	opts.Token = "github-secret"

	release, err := github.New(opts).Latest(t.Context())
	require.NoError(t, err)
	assert.Equal(t, domain.Release{
		Version: "1.10.0", Tag: "v1.10.0", Title: "The Ark v1.10.0", Notes: "## New\n* things",
		URL:         "https://github.com/ada/ark/releases/tag/v1.10.0",
		PublishedAt: time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC),
	}, release)
}

func TestLatestTidiesUp(t *testing.T) {
	t.Parallel()

	release, err := github.New(serve(t, releases(published("v1.0.0", object{
		"name": nil, "body": strings.Repeat("ä", 30_000), "html_url": "javascript:alert(1)",
	})))).Latest(t.Context())
	require.NoError(t, err)

	assert.Equal(t, "v1.0.0", release.Title)
	assert.Empty(t, release.URL)
	assert.Len(t, []rune(release.Notes), 20_001)
}

func TestNoRelease(t *testing.T) {
	t.Parallel()

	for _, entries := range [][]object{{}, {published("v1.0.0-beta.1")}, {published("v1.0.0", object{"draft": true})}} {
		_, err := github.New(serve(t, releases(entries...))).Latest(t.Context())
		require.ErrorIs(t, err, domain.ErrNoRelease)
	}
}

func TestFailuresSayWhatToDo(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		status  int
		token   string
		header  string
		message string
	}{
		"private":          {http.StatusNotFound, "", "", "a private one needs ARK_GITHUB_TOKEN"},
		"token may not":    {http.StatusNotFound, "github-secret", "", "it may not read its contents"},
		"wrong token":      {http.StatusUnauthorized, "github-secret", "", "refuses ARK_GITHUB_TOKEN"},
		"limit reached":    {http.StatusForbidden, "", "0", "too many requests"},
		"too many":         {http.StatusTooManyRequests, "", "", "too many requests"},
		"other forbidden":  {http.StatusForbidden, "github-secret", "9", "answered 403"},
		"GitHub is broken": {http.StatusBadGateway, "github-secret", "", "answered 502"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			opts := serve(t, func(w http.ResponseWriter, r *http.Request) {
				if test.header != "" {
					w.Header().Set("X-RateLimit-Remaining", test.header)
				}

				w.WriteHeader(test.status)
				_ = json.NewEncoder(w).Encode(object{"message": "no: " + r.Header.Get("Authorization")})
			})
			opts.Token = test.token

			_, err := github.New(opts).Latest(t.Context())
			require.ErrorContains(t, err, test.message)
			assert.NotContains(t, err.Error(), "github-secret")
		})
	}
}

func TestGitHubDoesNotAnswer(t *testing.T) {
	t.Parallel()

	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()

	_, err := github.New(github.Options{APIURL: gone.URL, Repo: "ada/ark"}).Latest(t.Context())
	require.ErrorContains(t, err, "GitHub cannot be asked")
	require.NotErrorIs(t, err, domain.ErrNoRelease)
}
