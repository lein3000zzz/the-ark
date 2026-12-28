package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAssertionsOverTheAPI(t *testing.T) {
	t.Parallel()

	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"db":{"healthy":false}}`))
	}))
	t.Cleanup(service.Close)

	_, b := signedIn(t)

	plain := b.must(t, http.StatusCreated, http.MethodPost, "/bookmarks",
		object{"title": "Plain", "url": service.URL, "probe": object{"type": "http"}})
	assert.Equal(t, object{}, plain["probe_assertions"])

	probe := b.must(t, http.StatusOK, http.MethodPost, "/bookmarks/"+plain["id"].(string)+"/probe", nil)
	assert.NotContains(t, probe, "assertions_passed")
	assert.NotContains(t, probe, "assertion_error")

	all := object{
		"expected_statuses": []any{200.0, 401.0}, "body_contains": "healthy", "body_not_contains": "maintenance",
		"json_path": "db.healthy", "json_op": "eq", "json_value": "true", "header_name": "Date", "header_contains": "GMT",
		"max_latency_ms": 10000.0,
	}
	bookmark := func(assertions any) object {
		body := object{"title": "NAS", "url": service.URL, "probe": object{"type": "http"}}
		if assertions != nil {
			body["probe_assertions"] = assertions
		}

		return body
	}

	created := b.must(t, http.StatusCreated, http.MethodPost, "/bookmarks", bookmark(all))
	path := "/bookmarks/" + created["id"].(string)
	assert.Equal(t, all, created["probe_assertions"])

	probe = b.must(t, http.StatusOK, http.MethodPost, path+"/probe", nil)
	assert.Equal(t, "degraded", probe["status"])
	assert.Equal(t, false, probe["assertions_passed"])
	assert.Equal(t, `JSON value db.healthy is "false", expected "true"`, probe["assertion_error"])
	assert.Equal(t, probe["assertion_error"], probe["reason"])

	updated := b.must(t, http.StatusOK, http.MethodPut, path, bookmark(nil))
	assert.Equal(t, all, updated["probe_assertions"], "whoever does not know of them does not clear them")
	assert.Equal(t, probe, updated["last"])

	some := object{"expected_statuses": []any{401.0}}
	updated = b.must(t, http.StatusOK, http.MethodPut, path, bookmark(some))
	assert.Equal(t, some, updated["probe_assertions"], "all of them are replaced")

	probe = b.must(t, http.StatusOK, http.MethodPost, path+"/probe", nil)
	assert.Equal(t, "ok", probe["status"])
	assert.Equal(t, true, probe["assertions_passed"])
	assert.NotContains(t, probe, "assertion_error")

	updated = b.must(t, http.StatusOK, http.MethodPut, path, bookmark(object{}))
	assert.Equal(t, object{}, updated["probe_assertions"])

	for name, bad := range map[string]object{
		"status":        {"expected_statuses": []int{99}},
		"many statuses": {"expected_statuses": make([]int, 21)},
		"long text":     {"body_contains": strings.Repeat("x", 501)},
		"way":           {"json_path": "a", "json_op": "matches"},
		"no number":     {"json_path": "a", "json_op": "gt", "json_value": "x"},
		"latency":       {"max_latency_ms": 0},
		"long latency":  {"max_latency_ms": 10001},
		"unknown":       {"body_matches": "x"},
	} {
		assert.Equal(t, http.StatusUnprocessableEntity, b.do(http.MethodPost, "/bookmarks", bookmark(bad)).Code, name)
		assert.Equal(t, http.StatusUnprocessableEntity, b.do(http.MethodPut, path, bookmark(bad)).Code, name)
	}
}

// What a service said, and what was expected of it, is only for those who are signed in, and there only
// where the bookmark itself is.
func TestAssertionsAreNotPublic(t *testing.T) {
	t.Parallel()

	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"state":"found-canary"}`))
	}))
	t.Cleanup(service.Close)

	a, owner := signedIn(t)
	server := httptest.NewServer(a)
	t.Cleanup(server.Close)

	bookmark := owner.must(t, http.StatusCreated, http.MethodPost, "/bookmarks", object{
		"title": "Films", "url": service.URL, "probe": object{"type": "http"},
		"probe_assertions": object{
			"body_contains": "wanted-canary", "json_path": "state", "json_op": "eq", "json_value": "wanted-canary",
			"header_name": "X-Canary",
		},
	})
	id := bookmark["id"].(string)

	var shown []string

	private := func(text string) {
		for _, hidden := range []string{"canary", "Canary", "assertion", "JSON value", "body does not"} {
			assert.NotContains(t, text, hidden)
		}

		shown = append(shown, text)
	}

	_, all := addEmbed(t, owner, object{"kind": "bookmarks", "title": "All", "config": object{"show_links": true}})
	_, one := addEmbed(t, owner, object{
		"kind": "bookmark_status", "title": "One", "source_id": id, "config": object{"show_links": true},
	})
	streams := map[string]*liveStream{}

	for _, token := range []string{all, one} {
		streams[token], _ = openPublic(t, server, token)
		_, before := streams[token].next(t)
		assert.Equal(t, "unknown", before["status"])
	}

	probe := owner.must(t, http.StatusOK, http.MethodPost, "/bookmarks/"+id+"/probe", nil)
	require.Contains(t, probe["assertion_error"], "found-canary", "there is something to hide")

	for token, stream := range streams {
		name, view := stream.next(t)
		assert.Equal(t, "embed", name)

		raw, err := json.Marshal(view)
		require.NoError(t, err)
		private(string(raw))
		assert.Contains(t, string(raw), service.URL, "the link was asked for")

		stranger := a.public()

		for _, address := range []string{
			"/api/v1/public/embeds/" + token, "/api/v1/public/badges/" + token + ".svg", "/badge/" + token + ".svg",
		} {
			response := stranger.outside(address)
			require.Equal(t, http.StatusOK, response.Code, address)
			private(response.Body.String())
		}
	}

	found := owner.do(http.MethodGet, "/search?q=films", nil)
	require.Equal(t, http.StatusOK, found.Code)
	assert.Contains(t, found.Body.String(), "Films")
	private(found.Body.String())

	for _, words := range []string{"canary", "wanted-canary", "found-canary", "JSON value"} {
		results := owner.must(t, http.StatusOK, http.MethodGet, "/search?q="+url.QueryEscape(words), nil)["results"]
		assert.Empty(t, results, words)
	}

	assert.Len(t, shown, 9)
}
