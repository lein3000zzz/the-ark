package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const connectorToken = "pve-token-hunter2"

func signedIn(t *testing.T) (*app, *browser) {
	t.Helper()

	a := localApp(t)
	b := a.public()
	b.setUp(t)

	return a, b
}

// must sends a request that has to be answered with a status, and returns the body.
func (b *browser) must(t *testing.T, status int, method, path string, body any) object {
	t.Helper()

	response := b.do(method, path, body)
	require.Equal(t, status, response.Code, "%s %s: %s", method, path, response.Body.String())

	if response.Body.Len() == 0 {
		return nil
	}

	return decode(t, response)
}

func TestBookmarksOverTheAPI(t *testing.T) {
	t.Parallel()

	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(service.Close)

	_, b := signedIn(t)

	for _, address := range []string{"javascript:alert(document.cookie)", "data:text/html,<script>alert(1)</script>"} {
		response := b.do(http.MethodPost, "/bookmarks", object{"title": "Evil", "url": address})
		assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
		assert.Contains(t, decode(t, response)["detail"], "http://")
	}

	assert.Empty(t, b.must(t, http.StatusOK, http.MethodGet, "/bookmarks", nil)["bookmarks"])

	created := b.must(t, http.StatusCreated, http.MethodPost, "/bookmarks",
		object{"title": "Tea", "url": service.URL, "probe": object{"type": "http"}})
	path := "/bookmarks/" + created["id"].(string)
	assert.Equal(t, "Services", created["group_name"])
	assert.Equal(t, object{"type": "http", "interval_sec": 60.0}, created["probe"])
	assert.NotContains(t, created, "last")
	assert.Equal(t, []any{}, created["recent"])

	probe := b.must(t, http.StatusOK, http.MethodPost, path+"/probe", nil)
	assert.Equal(t, "degraded", probe["status"])
	assert.InDelta(t, http.StatusTeapot, probe["http_status"], 0)
	assert.Positive(t, probe["latency_ms"])

	listed := b.must(t, http.StatusOK, http.MethodGet, "/bookmarks", nil)["bookmarks"].([]any)[0].(object)
	assert.Equal(t, probe, listed["last"])
	assert.Len(t, listed["recent"], 1)
	assert.InDelta(t, 100, listed["uptime_24h_pct"], 0, "it answered")
	assert.NotContains(t, created, "uptime_24h_pct", "nobody knows yet")
	assert.NotContains(t, probe, "tls_expires_at", "it is not encrypted")

	for _, period := range []string{"1h", "24h", "7d", "30d"} {
		history := b.must(t, http.StatusOK, http.MethodGet, path+"/history?range="+period, nil)
		assert.Equal(t, period, history["range"])
		assert.Len(t, history["times"], 1)

		latency := history["series"].([]any)[0].(object)
		assert.Equal(t, "latency_ms", latency["key"])
		assert.Equal(t, []any{probe["latency_ms"]}, latency["avg"])
	}

	b.must(t, http.StatusUnprocessableEntity, http.MethodGet, path+"/history?range=1y", nil)

	second := b.must(t, http.StatusCreated, http.MethodPost, "/bookmarks", object{"title": "Two", "url": "https://two.example"})
	b.must(t, http.StatusNoContent, http.MethodPost, "/bookmarks/reorder",
		object{"items": []object{{"id": second["id"], "group_name": "Media"}, {"id": created["id"]}}})

	first := b.must(t, http.StatusOK, http.MethodGet, "/bookmarks", nil)["bookmarks"].([]any)[0].(object)
	assert.Equal(t, "Two", first["title"])
	assert.Equal(t, "Media", first["group_name"])

	updated := b.must(t, http.StatusOK, http.MethodPut, path, object{"title": "Coffee", "url": service.URL})
	assert.Equal(t, "none", updated["probe"].(object)["type"])
	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, path+"/probe", nil)

	b.must(t, http.StatusNoContent, http.MethodDelete, path, nil)
	b.must(t, http.StatusNotFound, http.MethodDelete, path, nil)
	b.must(t, http.StatusNotFound, http.MethodGet, path+"/history", nil)
	b.must(t, http.StatusNotFound, http.MethodPut, path, object{"title": "x", "url": service.URL})
}

func TestWidgetsOverTheAPI(t *testing.T) {
	t.Parallel()

	_, b := signedIn(t)

	first := b.must(t, http.StatusOK, http.MethodGet, "/widgets", nil)["widgets"].([]any)
	require.Len(t, first, 2)
	assert.Equal(t, "system_health", first[0].(object)["kind"])

	added := b.must(t, http.StatusCreated, http.MethodPost, "/widgets", object{"kind": "connector_summary", "title": "Connectors"})
	assert.InDelta(t, 1, added["col_span"], 0)
	assert.Equal(t, object{}, added["config"])

	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, "/widgets", object{"kind": "clock", "title": "Clock"})
	b.must(t, http.StatusUnprocessableEntity, http.MethodPost, "/widgets/reorder",
		object{"items": []object{{"id": added["id"], "col_span": 5}}})
	b.must(t, http.StatusNoContent, http.MethodPost, "/widgets/reorder",
		object{"items": []object{{"id": added["id"], "col_span": 4}}})

	moved := b.must(t, http.StatusOK, http.MethodGet, "/widgets", nil)["widgets"].([]any)[0].(object)
	assert.Equal(t, added["id"], moved["id"])
	assert.InDelta(t, 4, moved["col_span"], 0)

	path := "/widgets/" + added["id"].(string)
	updated := b.must(t, http.StatusOK, http.MethodPut, path,
		object{"title": "Systems", "col_span": 2, "config": object{"group": "x"}})
	assert.Equal(t, object{"group": "x"}, updated["config"])
	b.must(t, http.StatusNoContent, http.MethodDelete, path, nil)
	b.must(t, http.StatusNotFound, http.MethodDelete, path, nil)
}

func TestGridOverTheAPI(t *testing.T) {
	t.Parallel()

	_, b := signedIn(t)

	list := func() []any {
		return b.must(t, http.StatusOK, http.MethodGet, "/widgets", nil)["widgets"].([]any)
	}
	assertPlace := func(widget any, x, y, w, h, colSpan, position int) {
		t.Helper()

		got := object{}
		for _, field := range []string{"board_id", "grid_x", "grid_y", "grid_w", "grid_h", "col_span", "position"} {
			got[field] = widget.(object)[field]
		}

		assert.Equal(t, object{
			"board_id": "default", "grid_x": float64(x), "grid_y": float64(y), "grid_w": float64(w), "grid_h": float64(h),
			"col_span": float64(colSpan), "position": float64(position),
		}, got)
	}

	first := list()
	assertPlace(first[0], 0, 0, 3, 3, 1, 0)
	assertPlace(first[1], 3, 0, 9, 4, 3, 1)

	added := b.must(t, http.StatusCreated, http.MethodPost, "/widgets", object{
		"kind": "bookmarks", "title": "Tall", "grid_x": 0, "grid_y": 3, "grid_w": 2, "grid_h": 7,
	})
	assertPlace(added, 0, 3, 2, 7, 1, 2)

	b.must(t, http.StatusNoContent, http.MethodPost, "/widgets/reorder", object{"items": []object{
		{"id": added["id"], "grid_x": 0, "grid_y": 0, "grid_w": 2, "grid_h": 6},
		{"id": first[0].(object)["id"], "grid_x": 2, "grid_y": 0, "grid_w": 10, "grid_h": 2},
		{"id": first[1].(object)["id"], "grid_x": 2, "grid_y": 2, "grid_w": 10, "grid_h": 4},
	}})

	saved := list()
	assertPlace(saved[0], 0, 0, 2, 6, 1, 0)
	assertPlace(saved[1], 2, 0, 10, 2, 3, 1)
	assertPlace(saved[2], 2, 2, 10, 4, 3, 2)

	path := "/widgets/" + added["id"].(string)
	assertPlace(b.must(t, http.StatusOK, http.MethodPut, path, object{"title": "Tall"}), 0, 0, 2, 6, 1, 0)
	assertPlace(b.must(t, http.StatusOK, http.MethodPut, path, object{"title": "Tall", "grid_h": 12}), 0, 0, 2, 12, 1, 0)

	for _, bad := range []object{
		{"grid_x": 11}, {"grid_x": 10, "grid_w": 3}, {"grid_y": -1}, {"grid_w": 1}, {"grid_w": 13}, {"grid_h": 1}, {"grid_h": 13},
	} {
		bad["title"] = "Tall"
		b.must(t, http.StatusUnprocessableEntity, http.MethodPut, path, bad)

		delete(bad, "title")
		bad["id"] = added["id"]
		b.must(t, http.StatusUnprocessableEntity, http.MethodPost, "/widgets/reorder", object{"items": []object{bad}})
	}

	// As older pages and scripts do it.
	b.must(t, http.StatusNoContent, http.MethodPost, "/widgets/reorder", object{"items": []object{
		{"id": first[1].(object)["id"], "position": 0, "col_span": 2}, {"id": first[0].(object)["id"], "position": 1, "col_span": 2},
	}})

	saved = list()
	assertPlace(saved[0], 0, 0, 6, 4, 2, 0)
	assertPlace(saved[1], 6, 0, 6, 2, 2, 1)
	assertPlace(saved[2], 0, 4, 2, 12, 1, 2)
}

func TestConnectorSecretsAreNeverShown(t *testing.T) {
	t.Parallel()

	a, b := signedIn(t)
	settings := object{
		"kind": "proxmox", "name": "Home", "config": object{"url": "https://pve.example.com"},
		"secret": object{"token": connectorToken},
	}

	var bodies []string

	send := func(method, path string, body any) object {
		response := b.do(method, path, body)
		require.Less(t, response.Code, http.StatusMultipleChoices, response.Body.String())
		bodies = append(bodies, response.Body.String())

		if !json.Valid(response.Body.Bytes()) {
			return nil
		}

		return decode(t, response)
	}

	created := send(http.MethodPost, "/connectors", settings)
	assert.Equal(t, true, created["has_secret"])
	assert.Equal(t, "unknown", created["last_status"])
	assert.Nil(t, created["last_polled_at"])

	path := "/connectors/" + created["id"].(string)
	assert.NotContains(t, send(http.MethodGet, path, nil), "snapshot")

	a.driver.Answer(func(context.Context) (ports.PollResult, error) {
		return ports.PollResult{Payload: json.RawMessage(`{"machines":["web-1"]}`)}, nil
	})

	polled := send(http.MethodPost, path+"/poll", nil)
	assert.Equal(t, "ok", polled["connector"].(object)["last_status"])
	assert.Equal(t, object{"machines": []any{"web-1"}}, polled["snapshot"].(object)["payload"])
	assert.Equal(t, true, send(http.MethodPost, path+"/test", nil)["ok"])

	hits := send(http.MethodGet, "/search?q=web", nil)["results"].([]any)
	require.Len(t, hits, 1)
	assert.Equal(t, object{"kind": "machine", "title": "web-1", "subtitle": "Home", "url": "/proxmox?q=web-1"}, hits[0])

	a.driver.Answer(func(context.Context) (ports.PollResult, error) {
		return ports.PollResult{}, assertError("401 for " + connectorToken)
	})

	failed := send(http.MethodPost, path+"/test", nil)
	assert.Equal(t, false, failed["ok"])
	assert.Contains(t, failed["error"], "401")
	assert.Equal(t, "error", send(http.MethodPost, path+"/poll", nil)["snapshot"].(object)["status"])

	delete(settings, "kind")
	delete(settings, "secret")
	settings["enabled"] = false
	assert.Equal(t, true, send(http.MethodPut, path, settings)["has_secret"])

	listed := send(http.MethodGet, "/connectors", nil)
	assert.Equal(t, []any{"proxmox"}, listed["available"])
	send(http.MethodGet, path+"/history?range=1h", nil)
	send(http.MethodGet, "/audit", nil)
	send(http.MethodGet, "/settings/export", nil)
	assert.Contains(t, bodies[len(bodies)-1], "https://pve.example.com")

	settings["config"] = object{"url": "https://evil.example"}
	refused := b.do(http.MethodPut, path, settings)
	assert.Equal(t, http.StatusUnprocessableEntity, refused.Code)
	bodies = append(bodies, refused.Body.String())

	for _, body := range bodies {
		assert.NotContains(t, body, connectorToken)
		assert.NotContains(t, body, "v1:")
	}

	b.must(t, http.StatusNoContent, http.MethodDelete, path, nil)
	b.must(t, http.StatusNotFound, http.MethodGet, path, nil)
	b.must(t, http.StatusNotFound, http.MethodPost, path+"/poll", nil)
	b.must(t, http.StatusNotFound, http.MethodPost, path+"/test", nil)
}

type assertError string

func (e assertError) Error() string { return string(e) }

type liveStream struct {
	response *http.Response
	body     *bufio.Scanner
}

// open connects to the live stream over a real connection whose timeouts are those of a
// server for ordinary requests.
func open(t *testing.T, a *app, b *browser) *liveStream {
	t.Helper()

	server := httptest.NewUnstartedServer(a)
	server.Config.WriteTimeout = 200 * time.Millisecond
	server.Start()
	t.Cleanup(server.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/events", http.NoBody)
	require.NoError(t, err)

	for _, cookie := range b.cookies {
		request.AddCookie(cookie)
	}

	response, err := server.Client().Do(request)
	require.NoError(t, err)
	t.Cleanup(func() { _ = response.Body.Close() })

	return &liveStream{response: response, body: bufio.NewScanner(response.Body)}
}

// next returns the name and the data of the next event.
func (s *liveStream) next(t *testing.T) (string, object) {
	t.Helper()

	name := ""

	for s.body.Scan() {
		line := s.body.Text()

		if value, ok := strings.CutPrefix(line, "event: "); ok {
			name = value
		}

		if value, ok := strings.CutPrefix(line, "data: "); ok {
			var data object
			require.NoError(t, json.Unmarshal([]byte(value), &data))

			return name, data
		}
	}

	t.Fatal("the stream has ended")

	return "", nil
}

func TestLiveEvents(t *testing.T) {
	t.Parallel()

	a, b := signedIn(t)
	stream := open(t, a, b)

	assert.Equal(t, http.StatusOK, stream.response.StatusCode)
	assert.Equal(t, "text/event-stream", stream.response.Header.Get("Content-Type"))
	assert.Equal(t, "no-cache, no-transform", stream.response.Header.Get("Cache-Control"))
	assert.Equal(t, "no", stream.response.Header.Get("X-Accel-Buffering"))
	require.True(t, stream.body.Scan())
	assert.Equal(t, ": ping", stream.body.Text(), "something goes out at once")

	require.Eventually(t, func() bool { return a.hub.Subscribers() == 1 }, 5*time.Second, time.Millisecond)

	created := b.must(t, http.StatusCreated, http.MethodPost, "/bookmarks",
		object{"title": "Down", "url": "http://127.0.0.1:1", "probe": object{"type": "tcp"}})
	name, data := stream.next(t)
	assert.Equal(t, "bookmark.changed", name)
	assert.Equal(t, object{"action": "created", "id": created["id"]}, data)

	// Longer than the server gives an ordinary response.
	time.Sleep(300 * time.Millisecond)

	probe := b.must(t, http.StatusOK, http.MethodPost, "/bookmarks/"+created["id"].(string)+"/probe", nil)
	name, data = stream.next(t)
	assert.Equal(t, "bookmark.probe", name)
	assert.Equal(t, object{"bookmark_id": created["id"], "probe": probe, "uptime_24h_pct": 0.0}, data)

	connector := b.must(t, http.StatusCreated, http.MethodPost, "/connectors", object{
		"kind": "proxmox", "name": "Home", "config": object{"url": "https://pve.example.com"},
		"secret": object{"token": connectorToken},
	})
	name, _ = stream.next(t)
	assert.Equal(t, "connector.changed", name)

	b.must(t, http.StatusOK, http.MethodPost, "/connectors/"+connector["id"].(string)+"/poll", nil)
	name, data = stream.next(t)
	assert.Equal(t, "connector.snapshot", name)
	assert.Equal(t, connector["id"], data["connector_id"])
	assert.Equal(t, "ok", data["snapshot"].(object)["status"])

	b.must(t, http.StatusNoContent, http.MethodPost, "/widgets/reorder", object{"items": []object{}})
	name, data = stream.next(t)
	assert.Equal(t, "widget.changed", name)
	assert.Equal(t, object{"action": "reordered"}, data)

	a.streams.Close()

	for stream.body.Scan() {
		continue
	}

	require.NoError(t, stream.body.Err(), "a shutdown ends it properly")
	assert.Eventually(t, func() bool { return a.hub.Subscribers() == 0 }, 5*time.Second, time.Millisecond)
}

func TestLeavingEndsTheSubscription(t *testing.T) {
	t.Parallel()

	a, b := signedIn(t)
	stream := open(t, a, b)
	require.Eventually(t, func() bool { return a.hub.Subscribers() == 1 }, 5*time.Second, time.Millisecond)

	require.NoError(t, stream.response.Body.Close())
	assert.Eventually(t, func() bool { return a.hub.Subscribers() == 0 }, 5*time.Second, time.Millisecond)
}

func TestLiveEventsNeedASession(t *testing.T) {
	t.Parallel()

	a := newApp(t, observability.NoopUtility(), "http://localhost:3000", nil)
	response := a.public().do(http.MethodGet, "/events", nil)

	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Equal(t, "application/problem+json", response.Header().Get("Content-Type"))
	assert.Zero(t, a.hub.Subscribers())
}

func TestImportNamesIncompleteConnectors(t *testing.T) {
	t.Parallel()

	_, b := signedIn(t)
	report := b.must(t, http.StatusOK, http.MethodPost, "/settings/import", object{
		"yaml": "version: 1\nconnectors:\n  - {kind: proxmox, name: Home, config: {url: 'https://pve.example.com'}}\n",
	})
	assert.Equal(t, object{
		"applied": []any{"connectors"}, "mail_password_needed": false, "incomplete_connectors": []any{"Home"},
	}, report)

	body := b.must(t, http.StatusUnprocessableEntity, http.MethodPost, "/settings/import", object{
		"yaml": "version: 1\nconnectors:\n  - {kind: grafana, name: Charts}\n",
	})
	assert.Contains(t, body["detail"], "Charts")
}
