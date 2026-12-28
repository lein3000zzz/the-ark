package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging/slogging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// outside sends a request to an address outside of the API's own.
func (b *browser) outside(address string) *httptest.ResponseRecorder {
	return b.do(http.MethodGet, "", nil, func(r *http.Request) {
		moved := httptest.NewRequestWithContext(r.Context(), http.MethodGet, address, http.NoBody)
		r.URL, r.RequestURI = moved.URL, moved.RequestURI
	})
}

func addEmbed(t *testing.T, b *browser, settings object) (path, token string) {
	t.Helper()

	created := b.must(t, http.StatusCreated, http.MethodPost, "/embeds", settings)

	return "/embeds/" + created["id"].(string), created["token"].(string)
}

func TestEmbedsOverTheAPI(t *testing.T) {
	t.Parallel()

	_, b := signedIn(t)
	created := b.must(t, http.StatusCreated, http.MethodPost, "/embeds", object{
		"kind": "bookmarks", "title": "Films", "config": object{"group_name": "Media", "show_links": true},
		"allowed_origins": []string{"https://Notes.example.com"},
	})
	assert.Equal(t, object{"group_name": "Media", "show_links": true}, created["config"])
	assert.Equal(t, []any{"https://notes.example.com"}, created["allowed_origins"])
	assert.Equal(t, true, created["enabled"], "unless the request says otherwise")
	assert.Nil(t, created["source_id"])
	assert.Regexp(t, `^[A-Za-z0-9_-]{32}$`, created["token"])

	path := "/embeds/" + created["id"].(string)
	assert.Equal(t, created, b.must(t, http.StatusOK, http.MethodGet, path, nil))
	assert.Equal(t, []any{created}, b.must(t, http.StatusOK, http.MethodGet, "/embeds", nil)["embeds"])

	updated := b.must(t, http.StatusOK, http.MethodPut, path, object{"title": "All", "enabled": false})
	assert.Equal(t, "bookmarks", updated["kind"])
	assert.Equal(t, object{}, updated["config"])
	assert.Equal(t, []any{}, updated["allowed_origins"])
	assert.Equal(t, false, updated["enabled"])
	assert.Equal(t, created["token"], updated["token"])

	rotated := b.must(t, http.StatusOK, http.MethodPost, path+"/rotate", nil)
	assert.NotEqual(t, created["token"], rotated["token"])

	for name, bad := range map[string]object{
		"unknown kind":      {"kind": "clock", "title": "x"},
		"unknown option":    {"kind": "system_health", "title": "x", "config": object{"show_everything": true}},
		"option of another": {"kind": "system_health", "title": "x", "config": object{"show_names": true}},
		"a token":           {"kind": "system_health", "title": "x", "token": strings.Repeat("a", 32)},
		"no source":         {"kind": "proxmox_overview", "title": "x"},
	} {
		assert.Equal(t, http.StatusUnprocessableEntity, b.do(http.MethodPost, "/embeds", bad).Code, name)
	}

	for _, origin := range []string{
		"*", "https://*.example.com", "https://a.example; script-src *", "https://a.example https://b.example",
		"https://a.example\r\nX-Evil: 1", "https://a.example/path", "javascript:alert(1)", "'none'",
	} {
		for method, address := range map[string]string{http.MethodPost: "/embeds", http.MethodPut: path} {
			body := object{"title": "x", "allowed_origins": []string{origin}}
			if method == http.MethodPost {
				body["kind"] = "system_health"
			}

			response := b.do(method, address, body)
			assert.Equal(t, http.StatusUnprocessableEntity, response.Code, "%s %q", method, origin)
			assert.Contains(t, decode(t, response)["detail"], "allowed origin")
		}
	}

	b.must(t, http.StatusNoContent, http.MethodDelete, path, nil)

	for method, address := range map[string]string{
		http.MethodGet: path, http.MethodDelete: path, http.MethodPost: path + "/rotate",
	} {
		b.must(t, http.StatusNotFound, method, address, nil)
	}

	b.must(t, http.StatusNotFound, http.MethodPut, path, object{"title": "x"})
}

// The list in TestEverythingElseNeedsASession comes from the document. This one is written down.
func TestManagingEmbedsNeedsASession(t *testing.T) {
	t.Parallel()

	a, owner := signedIn(t)
	path, token := addEmbed(t, owner, object{"kind": "system_health", "title": "Health"})

	for _, operation := range [][2]string{
		{http.MethodGet, "/embeds"},
		{http.MethodPost, "/embeds"},
		{http.MethodGet, path},
		{http.MethodPut, path},
		{http.MethodDelete, path},
		{http.MethodPost, path + "/rotate"},
	} {
		for _, session := range []string{"", token, "made up"} {
			stranger := a.public()
			stranger.header.Set("Cookie", "ark_session="+session)

			response := stranger.do(operation[0], operation[1], object{"kind": "system_health", "title": "x"})
			assert.Equal(t, http.StatusUnauthorized, response.Code, operation)
			assert.NotContains(t, response.Body.String(), token)
		}
	}

	assert.Equal(t, http.StatusOK, a.public().do(http.MethodGet, "/public/embeds/"+token, nil).Code, "it is still there")
}

func TestStrangersSeeAnEmbed(t *testing.T) {
	t.Parallel()

	a, owner := signedIn(t)
	_, token := addEmbed(t, owner, object{
		"kind": "system_health", "title": "Health", "allowed_origins": []string{"https://notes.example.com"},
	})
	stranger := a.public()

	response := stranger.do(http.MethodGet, "/public/embeds/"+token, nil)
	require.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, "no-store", response.Header().Get("Cache-Control"))
	assert.Empty(t, response.Header().Values("Set-Cookie"))

	view := decode(t, response)
	assert.NotEmpty(t, view["updated_at"])
	delete(view, "updated_at")
	assert.Equal(t, object{
		"kind": "system_health", "title": "Health", "status": "ok", "system_health": object{"database": "up"},
		"allowed_origins": []any{"https://notes.example.com"},
	}, view)

	for _, address := range []string{"/badge/", "/api/v1/public/badges/"} {
		badge := stranger.outside(address + token + ".svg?style=soft&theme=light&label=%3Cscript%3E%22%26")
		require.Equal(t, http.StatusOK, badge.Code, badge.Body.String())
		assert.Equal(t, "image/svg+xml; charset=utf-8", badge.Header().Get("Content-Type"))
		assert.Equal(t, "public, max-age=30", badge.Header().Get("Cache-Control"))
		assert.Equal(t, "nosniff", badge.Header().Get("X-Content-Type-Options"))
		assert.Equal(t, "default-src 'none'; style-src 'unsafe-inline'", badge.Header().Get("Content-Security-Policy"))
		assert.NotContains(t, badge.Body.String(), "<script")
		assert.Contains(t, badge.Body.String(), "&lt;script&gt;&#34;&amp;")
		require.NoError(t, xml.Unmarshal(badge.Body.Bytes(), new(struct{})))
	}

	for _, wrong := range []string{token, token + ".png", token + ".svg.svg", ".svg", "x.svg"} {
		assert.Equal(t, http.StatusNotFound, stranger.outside("/badge/"+wrong).Code, wrong)
	}
}

// openPublic connects to the stream of an embed as a stranger does.
func openPublic(t *testing.T, server *httptest.Server, token string) (*liveStream, context.CancelFunc) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)

	request, err := http.NewRequestWithContext(
		ctx, http.MethodGet, server.URL+"/api/v1/public/embeds/"+token+"/events", http.NoBody)
	require.NoError(t, err)

	response, err := server.Client().Do(request)
	require.NoError(t, err)
	t.Cleanup(func() { _ = response.Body.Close() })

	return &liveStream{response: response, body: bufio.NewScanner(response.Body)}, cancel
}

func TestEmbedStream(t *testing.T) {
	t.Parallel()

	a, owner := signedIn(t)
	server := httptest.NewServer(a)
	t.Cleanup(server.Close)

	connector := owner.must(t, http.StatusCreated, http.MethodPost, "/connectors", object{
		"kind": "proxmox", "name": "Home", "config": object{"url": "https://pve.example.com"},
		"secret": object{"token": connectorToken},
	})
	_, token := addEmbed(t, owner, object{"kind": "proxmox_overview", "title": "Cluster", "source_id": connector["id"]})

	stream, _ := openPublic(t, server, token)
	assert.Equal(t, http.StatusOK, stream.response.StatusCode)
	assert.Equal(t, "text/event-stream", stream.response.Header.Get("Content-Type"))
	assert.Equal(t, "no-cache, no-transform", stream.response.Header.Get("Cache-Control"))
	assert.Equal(t, "no", stream.response.Header.Get("X-Accel-Buffering"))
	require.True(t, stream.body.Scan())
	assert.Equal(t, ": ping", stream.body.Text())

	name, view := stream.next(t)
	assert.Equal(t, "embed", name)
	assert.Equal(t, "unknown", view["status"])
	assert.NotContains(t, view, "proxmox")

	a.driver.Answer(func(context.Context) (ports.PollResult, error) {
		return ports.PollResult{Payload: json.RawMessage(`{"summary":{"nodes_online":4,"nodes_total":4},"guests":[{"name":"web-1"}]}`)}, nil
	})
	owner.must(t, http.StatusOK, http.MethodPost, "/connectors/"+connector["id"].(string)+"/poll", nil)

	name, view = stream.next(t)
	assert.Equal(t, "embed", name)
	assert.Equal(t, "ok", view["status"])
	assert.InDelta(t, 4, view["proxmox"].(object)["nodes_online"], 0)

	raw, err := json.Marshal(view)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "web-1")

	a.driver.Answer(func(context.Context) (ports.PollResult, error) {
		return ports.PollResult{}, assertError("dial tcp 10.0.0.5:8006: refused " + connectorToken)
	})
	owner.must(t, http.StatusOK, http.MethodPost, "/connectors/"+connector["id"].(string)+"/poll", nil)

	_, view = stream.next(t)
	assert.Equal(t, "error", view["status"])
	delete(view, "updated_at")
	assert.Equal(t, object{"kind": "proxmox_overview", "title": "Cluster", "status": "error", "allowed_origins": []any{}}, view)
}

// Whatever ends an address ends it everywhere, also for those who have it open.
func TestAddressesEndAtOnce(t *testing.T) {
	t.Parallel()

	for name, end := range map[string]func(*testing.T, *browser, string){
		"rotated": func(t *testing.T, b *browser, path string) {
			t.Helper()
			b.must(t, http.StatusOK, http.MethodPost, path+"/rotate", nil)
		},
		"turned off": func(t *testing.T, b *browser, path string) {
			t.Helper()
			b.must(t, http.StatusOK, http.MethodPut, path, object{"title": "Health", "enabled": false})
		},
		"deleted": func(t *testing.T, b *browser, path string) {
			t.Helper()
			b.must(t, http.StatusNoContent, http.MethodDelete, path, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a, owner := signedIn(t)
			server := httptest.NewServer(a)
			t.Cleanup(server.Close)

			path, token := addEmbed(t, owner, object{"kind": "system_health", "title": "Health"})
			_, other := addEmbed(t, owner, object{"kind": "system_health", "title": "Other"})
			stranger := a.public()

			stream, _ := openPublic(t, server, token)
			event, _ := stream.next(t)
			require.Equal(t, "embed", event)

			end(t, owner, path)

			event, data := stream.next(t)
			assert.Equal(t, "gone", event)
			assert.Empty(t, data)

			for stream.body.Scan() {
				assert.Empty(t, stream.body.Text(), "nothing comes after that")
			}

			require.NoError(t, stream.body.Err(), "it is closed properly")

			// The answers are the same as for a token that never was.
			never := strings.Repeat("a", 32)

			for _, address := range []string{
				"/api/v1/public/embeds/{}", "/api/v1/public/embeds/{}/events", "/api/v1/public/badges/{}.svg", "/badge/{}.svg",
			} {
				ended := stranger.outside(strings.Replace(address, "{}", token, 1))
				unknown := stranger.outside(strings.Replace(address, "{}", never, 1))

				assert.Equal(t, http.StatusNotFound, ended.Code, address)
				assert.Equal(t, unknown.Code, ended.Code, address)
				assert.Equal(t, unknown.Body.String(), ended.Body.String(), address)
				assert.Equal(t, unknown.Header(), ended.Header(), address)
				assert.Equal(t, "no-store", ended.Header().Get("Cache-Control"), address)
				assert.NotContains(t, ended.Body.String(), token)

				assert.NotEqual(t, http.StatusNotFound,
					stranger.do(http.MethodGet, "/public/embeds/"+other, nil).Code, "the others go on")
			}

			assert.Eventually(t, func() bool { return a.hub.Subscribers() == 0 }, 5*time.Second, time.Millisecond)
		})
	}
}

// Nothing that is sent in answer to a HEAD goes out, so a stream would never notice that nobody
// listens.
func TestStreamsDoNotAnswerHead(t *testing.T) {
	t.Parallel()

	a, owner := signedIn(t)
	server := httptest.NewServer(a)
	t.Cleanup(server.Close)

	_, token := addEmbed(t, owner, object{"kind": "system_health", "title": "Health"})

	for _, path := range []string{"/public/embeds/" + token + "/events", "/events"} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		request, err := http.NewRequestWithContext(ctx, http.MethodHead, server.URL+"/api/v1"+path, http.NoBody)
		require.NoError(t, err)

		for _, cookie := range owner.cookies {
			request.AddCookie(cookie)
		}

		response, err := server.Client().Do(request)
		require.NoError(t, err)
		require.NoError(t, response.Body.Close())
		assert.Equal(t, http.StatusOK, response.StatusCode)
		assert.Equal(t, "text/event-stream", response.Header.Get("Content-Type"))
		assert.Eventually(t, func() bool { return a.hub.Subscribers() == 0 }, 5*time.Second, time.Millisecond, path)
		cancel()
	}
}

func TestStrangersAreLimited(t *testing.T) {
	t.Parallel()

	a, owner := signedIn(t)
	_, token := addEmbed(t, owner, object{"kind": "system_health", "title": "Health"})
	greedy := a.public()

	var last *httptest.ResponseRecorder

	for i := range 301 {
		address := []string{"/badge/" + token + ".svg", "/api/v1/public/embeds/" + token, "/badge/x.svg"}[i%3]
		last = greedy.outside(address)

		if i < 300 {
			require.NotEqual(t, http.StatusTooManyRequests, last.Code, i)
		}
	}

	assert.Equal(t, http.StatusTooManyRequests, last.Code)
	assert.Regexp(t, `^[1-9]\d*$`, last.Header().Get("Retry-After"))
	assert.Equal(t, "no-store", last.Header().Get("Cache-Control"))
	assert.Equal(t, http.StatusTooManyRequests, greedy.do(http.MethodGet, "/public/embeds/"+token+"/events", nil).Code)

	assert.Equal(t, http.StatusOK, a.tailnet().do(http.MethodGet, "/public/embeds/"+token, nil).Code, "someone else")
	assert.Equal(t, http.StatusOK, greedy.do(http.MethodGet, "/health", nil).Code)
}

func TestStreamsAreLimited(t *testing.T) {
	t.Parallel()

	a, owner := signedIn(t)
	server := httptest.NewServer(a)
	t.Cleanup(server.Close)

	_, token := addEmbed(t, owner, object{"kind": "system_health", "title": "Health"})

	var leave context.CancelFunc

	for range 40 {
		stream, cancel := openPublic(t, server, token)
		require.Equal(t, http.StatusOK, stream.response.StatusCode)

		leave = cancel
	}

	refused, _ := openPublic(t, server, token)
	assert.Equal(t, http.StatusTooManyRequests, refused.response.StatusCode)

	leave()

	assert.Eventually(t, func() bool {
		stream, cancel := openPublic(t, server, token)
		defer cancel()

		return stream.response.StatusCode == http.StatusOK
	}, 5*time.Second, 20*time.Millisecond, "one that leaves makes room")

	// Trying out tokens takes no place away.
	for range 50 {
		wrong, _ := openPublic(t, server, strings.Repeat("a", 32))
		require.Equal(t, http.StatusNotFound, wrong.response.StatusCode)
	}
}

func TestTokensAreNotLogged(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "log")

	logger, err := slogging.NewSlogLoggerWithConfig(slogging.Config{
		Level: logging.LevelTrace, Format: logging.FormatJSON, FilePath: path,
	})
	require.NoError(t, err)

	util := observability.NoopUtility()
	util.Logger = logger

	a := newApp(t, util, "http://localhost:3000", nil)
	owner := a.public()
	owner.setUp(t)
	_, token := addEmbed(t, owner, object{"kind": "system_health", "title": "Health"})

	for _, address := range []string{
		"/api/v1/public/embeds/" + token, "/api/v1/public/badges/" + token + ".svg", "/badge/" + token + ".svg",
		"/badge/" + token, "/badge/" + token + ".svg/more", "/x/badge/" + token, "/api/v1/public/embeds/" + token + "/other",
	} {
		a.public().outside(address)
	}

	audit := owner.do(http.MethodGet, "/audit", nil).Body.String()
	assert.Contains(t, audit, "embed.create")
	assert.NotContains(t, audit, token)

	export := owner.do(http.MethodGet, "/settings/export", nil).Body.String()
	assert.Contains(t, export, "kind: system_health")
	assert.NotContains(t, export, token)

	require.NoError(t, logger.Close())

	logged, err := os.ReadFile(path)
	require.NoError(t, err)

	text := string(logged)
	assert.Contains(t, text, "/badge/…")
	assert.Contains(t, text, "/api/v1/public/embeds/…")
	assert.NotContains(t, text, token)
}
