package bookmarks_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

// secureServer has a certificate of its own, which ends at a time.
func secureServer(t *testing.T, ends time.Time, handler http.Handler) *httptest.Server {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: ends.Add(-48 * time.Hour), NotAfter: ends,
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	raw, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	require.NoError(t, err)

	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{raw}, PrivateKey: key}}}
	server.StartTLS()
	t.Cleanup(server.Close)

	return server
}

func TestProbeNotesWhenTheCertificateEnds(t *testing.T) {
	t.Parallel()

	soon := time.Now().Add(9 * 24 * time.Hour).UTC().Truncate(time.Second)
	past := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)

	elsewhere := secureServer(t, soon.Add(time.Hour), http.NotFoundHandler())
	service := secureServer(t, soon, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/moved":
			http.Redirect(w, r, elsewhere.URL, http.StatusFound)
		case "/broken":
			panic(http.ErrAbortHandler)
		}
	}))
	expired := secureServer(t, past, http.NotFoundHandler())
	plain := httptest.NewServer(http.RedirectHandler(service.URL, http.StatusFound))
	t.Cleanup(plain.Close)

	for name, test := range map[string]struct {
		address string
		lenient bool
		status  domain.Status
		code    int
		ends    *time.Time
	}{
		"accepted":                       {service.URL, true, domain.StatusOK, 200, &soon},
		"refused, as nobody signed it":   {service.URL, false, domain.StatusError, 0, &soon},
		"refused, as it has expired":     {expired.URL, false, domain.StatusError, 0, &past},
		"expired, and accepted anyway":   {expired.URL, true, domain.StatusDegraded, 404, &past},
		"its own, not of where it leads": {service.URL + "/moved", true, domain.StatusDegraded, 404, &soon},
		"no answer after the handshake":  {service.URL + "/broken", true, domain.StatusError, 0, &soon},
		"only where it leads":            {plain.URL, true, domain.StatusOK, 200, &soon},
		"not encrypted":                  {"http://" + service.Listener.Addr().String(), true, domain.StatusDegraded, 400, nil},
		"nobody there":                   {"https://127.0.0.1:1", true, domain.StatusError, 0, nil},
	} {
		bookmark := probed(test.address)
		bookmark.Probe.TLSSkipVerify = test.lenient

		result := bookmarks.NewProber().Probe(t.Context(), bookmark)
		assert.Equal(t, test.status, result.Status, name)
		assert.Equal(t, test.code, result.HTTPStatus, name)
		assert.Equal(t, test.ends, result.TLSExpiresAt, name)
	}
}

func TestWhatIsStoredOfAProbe(t *testing.T) {
	t.Parallel()

	ends := time.Now().Add(9 * 24 * time.Hour).UTC().Truncate(time.Second)
	server := secureServer(t, ends, http.NotFoundHandler())

	f := newFixture()
	bookmark := probed(server.URL)
	bookmark.Probe.TLSSkipVerify = true
	entry := f.create(t, bookmark)

	snapshot, err := f.ProbeNow(t.Context(), entry.ID)
	require.NoError(t, err)

	var stored map[string]any
	require.NoError(t, json.Unmarshal(snapshot.Payload, &stored))
	assert.Equal(t, map[string]any{
		"status_code": 404.0, "tls_expires_at": ends.Format(time.RFC3339), "reason": "answered 404 Not Found",
	}, stored)
	assert.Equal(t, &ends, bookmarks.ResultOf(snapshot).TLSExpiresAt)

	// As it was stored before there was more to it.
	old := bookmarks.ResultOf(domain.Snapshot{Status: domain.StatusOK, Payload: json.RawMessage(`{"http_status":204}`)})
	assert.Equal(t, bookmarks.Result{Status: domain.StatusOK, HTTPStatus: 204}, old)
}

func TestUptime(t *testing.T) {
	t.Parallel()

	var down atomic.Bool

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if down.Load() {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	t.Cleanup(server.Close)

	clock := time.Date(2026, 1, 2, 12, 30, 0, 0, time.UTC)
	store, hub := memstore.New(), events.New()
	f := &fixture{store: store, hub: hub, Service: bookmarks.New(bookmarks.Options{
		Store: store, Events: hub, Now: func() time.Time { return clock },
	})}
	entry := f.create(t, probed(server.URL))
	f.create(t, link("Unwatched"))

	queue := f.hub.Subscribe(t.Context())
	look := func(at time.Time, isDown bool) *float64 {
		clock = at
		down.Store(isDown)

		_, err := f.ProbeNow(t.Context(), entry.ID)
		require.NoError(t, err)

		return (<-queue).UptimePct
	}
	uptime := func() *float64 {
		entries, err := f.List(t.Context())
		require.NoError(t, err)
		assert.Nil(t, entries[1].UptimePct, "nobody looks after it")

		return entries[0].UptimePct
	}

	assert.Nil(t, uptime())

	start := clock
	assert.InDelta(t, 0, *look(start, true), 0)
	assert.InDelta(t, 50, *look(start.Add(time.Hour), false), 0)
	assert.InDelta(t, 66.6, *look(start.Add(2*time.Hour), false), 0, "not rounded up")
	assert.InDelta(t, 66.6, *uptime(), 0)

	clock = start.Add(24 * time.Hour)
	assert.InDelta(t, 100, *uptime(), 0, "what is over a day ago does not count")

	clock = start.Add(72 * time.Hour)
	assert.Nil(t, uptime(), "nor is it known when nobody has looked for a day")
}

func TestUptimePct(t *testing.T) {
	t.Parallel()

	for share, want := range map[float64]float64{0: 0, 1: 100, 0.9999: 99.9, 0.573: 57.3, 0.29: 29, 1.5: 100, -1: 0} {
		assert.InDelta(t, want, domain.UptimePct(share), 1e-9, share)
	}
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
