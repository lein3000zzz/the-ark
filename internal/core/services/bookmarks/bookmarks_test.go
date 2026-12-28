package bookmarks_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

type fixture struct {
	*bookmarks.Service

	store *memstore.Store
	hub   *events.Hub
}

func newFixture() *fixture {
	store, hub := memstore.New(), events.New()

	return &fixture{Service: bookmarks.New(bookmarks.Options{Store: store, Events: hub}), store: store, hub: hub}
}

func (f *fixture) create(t *testing.T, bookmark domain.Bookmark) bookmarks.Entry {
	t.Helper()

	entry, err := f.Create(t.Context(), domain.Client{}, uuid.New(), bookmark)
	require.NoError(t, err)

	return entry
}

func (f *fixture) titles(t *testing.T) []string {
	t.Helper()

	entries, err := f.List(t.Context())
	require.NoError(t, err)

	titles := make([]string, len(entries))
	for i, entry := range entries {
		titles[i] = entry.Group + "/" + entry.Title
	}

	return titles
}

func link(title string) domain.Bookmark {
	return domain.Bookmark{Title: title, URL: "https://" + strings.ToLower(title) + ".example.com"}
}

// A link that is not to a web page could run a script with the rights of whoever clicks it.
func TestOnlyWebAddresses(t *testing.T) {
	t.Parallel()

	for _, address := range []string{
		"javascript:alert(1)", "JavaScript:alert(1)", " javascript:alert(1)", "java\nscript:alert(1)",
		"\x01javascript:alert(1)", "javascript://example.com/%0aalert(1)",
		"data:text/html,<script>alert(1)</script>", "DATA:text/html;base64,PHNjcmlwdD4=",
		"vbscript:msgbox(1)", "file:///etc/passwd", "blob:https://example.com/x", "ftp://example.com",
		"//example.com", "/path", "example.com", "http://", "https:example.com", "http:///path", "",
		"https://user:hunter2@example.com", "https://example.com/" + strings.Repeat("x", domain.MaxURLLength),
	} {
		for field, bookmark := range map[string]domain.Bookmark{
			"url":  {Title: "x", URL: address},
			"icon": {Title: "x", URL: "https://example.com", Icon: address},
			"probe": {
				Title: "x", URL: "https://example.com", Probe: domain.Probe{Type: domain.ProbeHTTP, Target: address},
			},
		} {
			// Empty means none here, and letters without a colon or a slash are an icon.
			if (field == "icon" && !strings.ContainsAny(address, ":/")) || (field == "probe" && address == "") {
				continue
			}

			f := newFixture()

			var invalid *domain.InvalidError

			_, err := f.Create(t.Context(), domain.Client{}, uuid.New(), bookmark)
			require.ErrorAs(t, err, &invalid, "%s %q", field, address)
			assert.NotContains(t, invalid.Reason, "hunter2")
			assert.Empty(t, f.titles(t))

			saved := f.create(t, link("Good"))
			bookmark.ID = saved.ID

			_, err = f.Update(t.Context(), domain.Client{}, uuid.New(), bookmark)
			require.ErrorAs(t, err, &invalid, "%s %q", field, address)
		}
	}
}

func TestNormalize(t *testing.T) {
	t.Parallel()

	entry := newFixture().create(t, domain.Bookmark{Title: " NAS ", URL: " HTTPS://nas.example.com/a?b=c#d ", Icon: "🗄️"})
	assert.Equal(t, "NAS", entry.Title)
	assert.Equal(t, "https://nas.example.com/a?b=c#d", entry.URL)
	assert.Equal(t, domain.DefaultGroup, entry.Group)
	assert.Equal(t, domain.Probe{Type: domain.ProbeNone, IntervalSec: 60}, entry.Probe)

	for name, change := range map[string]func(*domain.Bookmark){
		"no title":           func(b *domain.Bookmark) { b.Title = "" },
		"title on two lines": func(b *domain.Bookmark) { b.Title = "a\nb" },
		"long description":   func(b *domain.Bookmark) { b.Description = strings.Repeat("x", 501) },
		"long icon":          func(b *domain.Bookmark) { b.Icon = strings.Repeat("x", 17) },
		"unknown probe":      func(b *domain.Bookmark) { b.Probe.Type = "icmp" },
		"probed too often":   func(b *domain.Bookmark) { b.Probe.IntervalSec = 9 },
		"no port":            func(b *domain.Bookmark) { b.Probe = domain.Probe{Type: domain.ProbeTCP, Target: "nas"} },
		"port 0":             func(b *domain.Bookmark) { b.Probe = domain.Probe{Type: domain.ProbeTCP, Target: "nas:0"} },
		"no host":            func(b *domain.Bookmark) { b.Probe = domain.Probe{Type: domain.ProbeTCP, Target: ":22"} },
	} {
		bookmark := link("NAS")
		change(&bookmark)

		_, err := bookmark.Normalize()
		require.Error(t, err, name)
	}
}

func TestProbeAddress(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		kind               domain.ProbeType
		target, link, want string
	}{
		{domain.ProbeHTTP, "", "https://nas.example.com/x", "https://nas.example.com/x"},
		{domain.ProbeHTTP, "http://10.0.0.2/health", "https://nas.example.com", "http://10.0.0.2/health"},
		{domain.ProbeTCP, "nas:22", "https://nas.example.com", "nas:22"},
		{domain.ProbeTCP, "[fd00::1]:22", "https://nas.example.com", "[fd00::1]:22"},
		{domain.ProbeTCP, "", "https://nas.example.com", "nas.example.com:443"},
		{domain.ProbeTCP, "", "http://nas.example.com", "nas.example.com:80"},
		{domain.ProbeTCP, "", "http://[fd00::1]:8080/x", "[fd00::1]:8080"},
	} {
		got, err := domain.Probe{Type: test.kind, Target: test.target}.Address(test.link)
		require.NoError(t, err)
		assert.Equal(t, test.want, got)
	}
}

func probed(address string) domain.Bookmark {
	return domain.Bookmark{Title: "x", URL: address, Probe: domain.Probe{Type: domain.ProbeHTTP}}
}

func TestHTTPProbe(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/status/{code}", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		w.WriteHeader(map[string]int{
			"204": 204, "304": 304, "401": 401, "404": 404, "500": 500, "503": 503,
		}[r.PathValue("code")])
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/status/204", http.StatusFound)
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	mux.HandleFunc("/script", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "javascript:alert(1)")
		w.WriteHeader(http.StatusFound)
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	for path, want := range map[string]struct {
		status domain.Status
		code   int
		reason string
	}{
		"/status/204": {domain.StatusOK, 204, ""},
		"/status/304": {domain.StatusOK, 304, ""},
		"/moved":      {domain.StatusOK, 204, ""},
		"/status/401": {domain.StatusDegraded, 401, "answered 401 Unauthorized"},
		"/status/404": {domain.StatusDegraded, 404, "answered 404 Not Found"},
		"/status/500": {domain.StatusError, 500, "answered 500 Internal Server Error"},
		"/status/503": {domain.StatusError, 503, "answered 503 Service Unavailable"},
		"/loop":       {domain.StatusError, 0, "redirects"},
		"/script":     {domain.StatusError, 0, "unsupported protocol scheme"},
	} {
		result := bookmarks.NewProber().Probe(t.Context(), probed(server.URL+path))
		assert.Equal(t, want.status, result.Status, path)
		assert.Equal(t, want.code, result.HTTPStatus, path)
		assert.Contains(t, result.Reason, want.reason, path)

		if want.code == 0 {
			assert.Nil(t, result.LatencyMS, path)
		} else {
			require.NotNil(t, result.LatencyMS, path)
			assert.Positive(t, *result.LatencyMS, path)
		}
	}
}

func TestProbeVerifiesCertificatesUnlessTold(t *testing.T) {
	t.Parallel()

	server := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(server.Close)

	bookmark := probed(server.URL)
	result := bookmarks.NewProber().Probe(t.Context(), bookmark)
	assert.Equal(t, domain.StatusError, result.Status)
	assert.Contains(t, result.Reason, "certificate")

	bookmark.Probe.TLSSkipVerify = true
	assert.Equal(t, http.StatusNotFound, bookmarks.NewProber().Probe(t.Context(), bookmark).HTTPStatus)
}

// A page that goes on for ever, such as a camera's picture, still counts as an answer.
func TestProbeOfAnEndlessAnswer(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = http.NewResponseController(w).Flush()

		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)

	began := time.Now()
	result := bookmarks.NewProber().Probe(t.Context(), probed(server.URL))
	assert.Equal(t, domain.StatusOK, result.Status)
	assert.Less(t, time.Since(began), 5*time.Second)
}

func TestTCPProbe(t *testing.T) {
	t.Parallel()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)

	bookmark := link("x")
	bookmark.Probe = domain.Probe{Type: domain.ProbeTCP, Target: listener.Addr().String()}

	result := bookmarks.NewProber().Probe(t.Context(), bookmark)
	assert.Equal(t, domain.StatusOK, result.Status)
	assert.NotNil(t, result.LatencyMS)

	require.NoError(t, listener.Close())

	result = bookmarks.NewProber().Probe(t.Context(), bookmark)
	assert.Equal(t, domain.StatusError, result.Status)
	assert.Contains(t, result.Reason, "refused")
	assert.Nil(t, result.LatencyMS)
}

func TestProbeNowStoresAndTells(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)

	f := newFixture()
	entry := f.create(t, probed(server.URL))
	queue := f.hub.Subscribe(t.Context())

	// Leaving the page does not make the service one that is down.
	gone, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := f.ProbeNow(gone, entry.ID)
	require.NoError(t, err)

	event := <-queue
	assert.Equal(t, domain.EventBookmarkProbe, event.Kind)
	assert.Equal(t, entry.ID, event.Snapshot.SourceID)

	entries, err := f.List(t.Context())
	require.NoError(t, err)
	require.NotNil(t, entries[0].Last)
	assert.Equal(t, http.StatusNotFound, bookmarks.ResultOf(*entries[0].Last).HTTPStatus)
	assert.Len(t, entries[0].Recent, 1)

	history, err := f.History(t.Context(), entry.ID, domain.RangeWeek)
	require.NoError(t, err)
	assert.Len(t, history.Times, 1)
	assert.Len(t, history.Series, 2)

	// The scheduler's own end is no result.
	_, err = f.Poll(gone, entry.ID)
	require.ErrorIs(t, err, context.Canceled)

	// Without a probe there is nothing to show, even though there was once.
	without := entry.Bookmark
	without.Probe.Type = domain.ProbeNone
	updated, err := f.Update(t.Context(), domain.Client{}, uuid.New(), without)
	require.NoError(t, err)
	assert.Nil(t, updated.Last)

	var invalid *domain.InvalidError

	_, err = f.ProbeNow(t.Context(), entry.ID)
	require.ErrorAs(t, err, &invalid)

	targets, err := f.Targets(t.Context())
	require.NoError(t, err)
	assert.Empty(t, targets)

	require.NoError(t, f.Delete(t.Context(), domain.Client{}, uuid.New(), entry.ID))

	left, err := f.store.SnapshotsSince(t.Context(), domain.SourceBookmark, entry.ID, time.Time{})
	require.NoError(t, err)
	assert.Empty(t, left)

	_, err = f.ProbeNow(t.Context(), entry.ID)
	require.ErrorIs(t, err, domain.ErrNotFound)
	_, err = f.History(t.Context(), entry.ID, domain.RangeDay)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

func TestReorder(t *testing.T) {
	t.Parallel()

	f := newFixture()
	a, b, c := f.create(t, link("A")), f.create(t, link("B")), f.create(t, link("C"))
	assert.Equal(t, []string{"Services/A", "Services/B", "Services/C"}, f.titles(t))

	media := " Media "

	// B is not named, as if it had been added since.
	require.NoError(t, f.Reorder(t.Context(), []domain.BookmarkPlace{{ID: c.ID, Group: &media}, {ID: a.ID}}))
	assert.Equal(t, []string{"Media/C", "Services/A", "Services/B"}, f.titles(t))

	require.ErrorIs(t, f.Reorder(t.Context(), []domain.BookmarkPlace{{ID: b.ID}, {ID: uuid.New()}}), domain.ErrNotFound)
	require.Error(t, f.Reorder(t.Context(), []domain.BookmarkPlace{{ID: b.ID}, {ID: b.ID}}))
	assert.Equal(t, []string{"Media/C", "Services/A", "Services/B"}, f.titles(t), "all of it or nothing")

	f.create(t, link("D"))
	assert.Equal(t, []string{"Media/C", "Services/A", "Services/B", "Services/D"}, f.titles(t))
}

func TestLimit(t *testing.T) {
	t.Parallel()

	f := newFixture()
	for range domain.MaxBookmarks {
		f.create(t, link("A"))
	}

	var invalid *domain.InvalidError

	_, err := f.Create(t.Context(), domain.Client{}, uuid.New(), link("A"))
	require.ErrorAs(t, err, &invalid)
}

// What the old address said is no news of the new one.
func TestAnUpdateDuringAProbeDropsTheResult(t *testing.T) {
	t.Parallel()

	f := newFixture()

	var entry bookmarks.Entry

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		changed := entry.Bookmark
		changed.URL += "/new"

		_, err := f.Update(r.Context(), domain.Client{}, uuid.New(), changed)
		assert.NoError(t, err)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)

	entry = f.create(t, probed(server.URL))

	_, err := f.ProbeNow(t.Context(), entry.ID)
	require.ErrorIs(t, err, domain.ErrChanged)

	entries, err := f.List(t.Context())
	require.NoError(t, err)
	assert.Nil(t, entries[0].Last)
}
