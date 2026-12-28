package bookmarks_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const tooLong = "response body exceeded 1 MiB limit"

func serve(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return server.URL
}

func says(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add("X-Role", "standby")
		w.Header().Add("X-Role", "primary, healthy")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func expecting(address string, want domain.ProbeAssertions) domain.Bookmark {
	bookmark := probed(address)
	bookmark.ProbeAssertions = want

	return bookmark
}

// look probes an address once, and checks what always has to fit together.
func look(t *testing.T, address string, want domain.ProbeAssertions) bookmarks.Result {
	t.Helper()

	result := bookmarks.NewProber().Probe(t.Context(), expecting(address, want))

	if want.IsZero() {
		assert.Nil(t, result.AssertionsPassed)
		assert.Empty(t, result.AssertionError)

		return result
	}

	require.NotNil(t, result.AssertionsPassed)
	assert.Equal(t, result.Status == domain.StatusOK, *result.AssertionsPassed)
	assert.Equal(t, result.Reason, result.AssertionError)

	return result
}

func TestExpectedStatuses(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		answered int
		want     domain.ProbeAssertions
		status   domain.Status
		reason   string
	}{
		"nothing expected":          {401, domain.ProbeAssertions{}, domain.StatusDegraded, "answered 401 Unauthorized"},
		"an expected 401":           {401, domain.ProbeAssertions{ExpectedStatuses: []int{200, 401}}, domain.StatusOK, ""},
		"an expected 503":           {503, domain.ProbeAssertions{ExpectedStatuses: []int{503}}, domain.StatusOK, ""},
		"a 200 that is not":         {200, domain.ProbeAssertions{ExpectedStatuses: []int{401, 403}}, domain.StatusDegraded, "answered 200 OK, expected 401, 403"},
		"a 500 that is not":         {500, domain.ProbeAssertions{ExpectedStatuses: []int{503}}, domain.StatusError, "answered 500 Internal Server Error, expected 503"},
		"the usual rules, 404":      {404, domain.ProbeAssertions{BodyContains: "canary"}, domain.StatusDegraded, "answered 404 Not Found"},
		"the usual rules, 502":      {502, domain.ProbeAssertions{BodyContains: "canary"}, domain.StatusError, "answered 502 Bad Gateway"},
		"an expected 503, but else": {503, domain.ProbeAssertions{ExpectedStatuses: []int{503}, BodyContains: "x"}, domain.StatusDegraded, `body does not contain "x"`},
	} {
		result := look(t, serve(t, says(test.answered, "canary")), test.want)
		assert.Equal(t, test.status, result.Status, name)
		assert.Equal(t, test.reason, result.Reason, name)
		assert.Equal(t, test.answered, result.HTTPStatus, name)
		assert.NotNil(t, result.LatencyMS, name)
	}
}

func TestTextAndHeaders(t *testing.T) {
	t.Parallel()

	address := serve(t, says(http.StatusOK, "All systems go"))

	for reason, want := range map[string]domain.ProbeAssertions{
		`body does not contain "all systems"`:           {BodyContains: "all systems"},
		`body contains "systems"`:                       {BodyNotContains: "systems"},
		"header X-Mode is missing":                      {HeaderName: "X-Mode"},
		"header X-Other is missing":                     {HeaderName: "X-Other", HeaderContains: "x"},
		`header x-role does not contain "leader"`:       {HeaderName: "x-role", HeaderContains: "leader"},
		`body does not contain "` + cutTo60("x") + `…"`: {BodyContains: strings.Repeat("x", 61)},
	} {
		result := look(t, address, want)
		assert.Equal(t, domain.StatusDegraded, result.Status, reason)
		assert.Equal(t, reason, result.Reason)
	}

	minute := 10_000

	for name, want := range map[string]domain.ProbeAssertions{
		"text":               {BodyContains: "systems go"},
		"no such text":       {BodyNotContains: "maintenance"},
		"header":             {HeaderName: "x-ROLE"},
		"value of a header":  {HeaderName: "x-role", HeaderContains: "standby"},
		"another value":      {HeaderName: "X-Role", HeaderContains: "healthy"},
		"latency":            {MaxLatencyMS: &minute},
		"several, all there": {BodyContains: "All", BodyNotContains: "None", HeaderName: "X-Role", MaxLatencyMS: &minute},
	} {
		assert.Equal(t, domain.StatusOK, look(t, address, want).Status, name)
	}
}

func cutTo60(letter string) string { return strings.Repeat(letter, 60) }

func TestJSONValues(t *testing.T) {
	t.Parallel()

	address := serve(t, says(http.StatusOK, `{
		"db":{"healthy":true,"replicas":3,"lag":1.0,"name":"main","version":"1.10","owner":null},
		"checks":[{"status":"pass"},{"status":"fail","codes":[[1,2],[30,40]]}],
		"big":9007199254740993,"tiny":1e-3,"0":"zero","long":"`+strings.Repeat("ä", 61)+`","lines":"a\nb"}`))

	type assertion struct {
		path  string
		op    domain.JSONOp
		value string
	}

	for _, holds := range []assertion{
		{"db.healthy", "", ""},
		{"db", "exists", ""},
		{"checks", "exists", ""},
		{"db.healthy", "eq", "true"},
		{"db.healthy", "neq", "false"},
		{"db.owner", "eq", "null"},
		{"db.name", "eq", "main"},
		{"db.name", "neq", "Main"},
		{"db.lag", "eq", "1"},
		{"db.lag", "eq", " 1.00 "},
		{"db.replicas", "eq", "3.0"},
		{"db.replicas", "neq", "4"},
		{"db.replicas", "neq", "three"},
		{"db.version", "neq", "1.1"},
		{"db.replicas", "gt", "2.5"},
		{"db.replicas", "gte", "3"},
		{"db.replicas", "lt", "10"},
		{"db.replicas", "lte", "3"},
		{"tiny", "lt", "0.01"},
		{"big", "neq", "9007199254740992"},
		{"big", "gt", "9007199254740992"},
		{"checks.0.status", "eq", "pass"},
		{"checks.1.codes.1.0", "eq", "30"},
		{"0", "eq", "zero"},
	} {
		result := look(t, address, domain.ProbeAssertions{JSONPath: holds.path, JSONOp: holds.op, JSONValue: holds.value})
		assert.Equal(t, domain.StatusOK, result.Status, "%v: %s", holds, result.Reason)
	}

	for _, fails := range []struct {
		assertion
		reason string
	}{
		{assertion{"db.owner", "exists", ""}, "JSON value db.owner is null"},
		{assertion{"db.gone", "exists", ""}, "JSON value db.gone is missing"},
		{assertion{"db.gone", "neq", "x"}, "JSON value db.gone is missing"},
		{assertion{"db.name.first", "exists", ""}, "JSON value db.name.first is missing"},
		{assertion{"checks.2", "exists", ""}, "JSON value checks.2 is missing"},
		{assertion{"checks.-1", "exists", ""}, "JSON value checks.-1 is missing"},
		{assertion{"checks.first", "exists", ""}, "JSON value checks.first is missing"},
		{assertion{"checks.99999999999999999999", "exists", ""}, "JSON value checks.99999999999999999999 is missing"},
		{assertion{"db", "eq", "x"}, "JSON value db is an object or an array, which cannot be compared"},
		{assertion{"checks", "neq", "x"}, "JSON value checks is an object or an array, which cannot be compared"},
		{assertion{"db.healthy", "eq", "1"}, `JSON value db.healthy is "true", expected "1"`},
		{assertion{"db.name", "neq", "main"}, `JSON value db.name is "main", expected anything but "main"`},
		{assertion{"db.lag", "neq", "1"}, `JSON value db.lag is "1.0", expected anything but "1"`},
		{assertion{"big", "eq", "9007199254740992"}, `JSON value big is "9007199254740993", expected "9007199254740992"`},
		{assertion{"db.replicas", "gt", "3"}, `JSON value db.replicas is "3", expected more than "3"`},
		{assertion{"db.replicas", "gte", "3.5"}, `JSON value db.replicas is "3", expected at least "3.5"`},
		{assertion{"db.replicas", "lt", "3"}, `JSON value db.replicas is "3", expected less than "3"`},
		{assertion{"db.replicas", "lte", "2"}, `JSON value db.replicas is "3", expected at most "2"`},
		{assertion{"db.name", "gt", "1"}, `JSON value db.name is the text "main", which is not a number`},
		{assertion{"db.owner", "lt", "1"}, `JSON value db.owner is null, which is not a number`},
		{assertion{"lines", "eq", "a"}, `JSON value lines is "a\nb", expected "a"`},
		{assertion{"long", "eq", "a"}, `JSON value long is "` + cutTo60("ä") + `…", expected "a"`},
	} {
		result := look(t, address, domain.ProbeAssertions{JSONPath: fails.path, JSONOp: fails.op, JSONValue: fails.value})
		assert.Equal(t, domain.StatusDegraded, result.Status, fails.reason)
		assert.Equal(t, fails.reason, result.Reason)
	}

	for _, body := range []string{"", "<html>", `{"a":1`, `{"a":1} {"a":2}`, `{"a":1}]`} {
		assert.Equal(t, "body is not JSON", look(t, serve(t, says(http.StatusOK, body)), domain.ProbeAssertions{JSONPath: "a"}).Reason, body)
	}

	assert.Equal(t, domain.StatusOK, look(t, serve(t, says(http.StatusOK, `[[1,[2,"x"]]]`)),
		domain.ProbeAssertions{JSONPath: "0.1.1", JSONOp: domain.JSONEq, JSONValue: "x"}).Status, "an array at the top")
}

func TestEverythingThatIsWrongIsSaid(t *testing.T) {
	t.Parallel()

	address := serve(t, says(http.StatusBadGateway, `{"state":"down for maintenance"}`))
	want := domain.ProbeAssertions{
		ExpectedStatuses: []int{200}, BodyContains: "ready", BodyNotContains: "maintenance",
		JSONPath: "state", JSONOp: domain.JSONEq, JSONValue: "up", HeaderName: "X-Role", HeaderContains: "leader",
	}

	for range 3 {
		result := look(t, address, want)
		assert.Equal(t, domain.StatusError, result.Status)
		assert.Equal(t, `answered 502 Bad Gateway, expected 200; header X-Role does not contain "leader"; `+
			`body does not contain "ready"; body contains "maintenance"; `+
			`JSON value state is "down for maintenance", expected "up"`, result.Reason)
	}
}

func TestTheLimitOnABody(t *testing.T) {
	t.Parallel()

	write := func(size int, compressed bool) http.HandlerFunc {
		body := append([]byte("canary"), bytes.Repeat([]byte("x"), size-len("canary"))...)

		return func(w http.ResponseWriter, r *http.Request) {
			if !compressed {
				_, _ = w.Write(body)

				return
			}

			assert.Equal(t, "gzip", r.Header.Get("Accept-Encoding"))
			w.Header().Set("Content-Encoding", "gzip")

			packed := gzip.NewWriter(w)
			_, _ = packed.Write(body)
			_ = packed.Close()
		}
	}
	endless := func(w http.ResponseWriter, _ *http.Request) {
		for chunk := bytes.Repeat([]byte("canary"), 1024); ; {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}

	for name, test := range map[string]struct {
		handler http.HandlerFunc
		reason  string
	}{
		"exactly as long as it may be": {write(domain.MaxAssertedBody, false), ""},
		"one byte more":                {write(domain.MaxAssertedBody+1, false), tooLong},
		"packed":                       {write(domain.MaxAssertedBody, true), ""},
		"packed, one byte more":        {write(domain.MaxAssertedBody+1, true), tooLong},
		"endless":                      {endless, tooLong},
	} {
		address := serve(t, test.handler)

		// The text is right at the beginning, which does not help a body that is too long.
		result := look(t, address, domain.ProbeAssertions{BodyContains: "canary"})
		assert.Equal(t, test.reason, result.Reason, name)

		if test.reason == "" {
			assert.Equal(t, domain.StatusOK, result.Status, name)

			continue
		}

		assert.Equal(t, domain.StatusDegraded, result.Status, name)
		assert.Equal(t, tooLong, look(t, address, domain.ProbeAssertions{BodyNotContains: "canary", JSONPath: "a"}).Reason, name)
		assert.Equal(t, domain.StatusOK, look(t, address, domain.ProbeAssertions{HeaderName: "Date"}).Status, "nobody asked for the body")
	}
}

func TestAnswersThatAreNone(t *testing.T) {
	t.Parallel()

	want := domain.ProbeAssertions{BodyContains: "canary"}

	result := look(t, "http://127.0.0.1:1", want)
	assert.Equal(t, domain.StatusError, result.Status)
	assert.Contains(t, result.Reason, "refused")
	assert.Nil(t, result.LatencyMS)

	half := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("canary"))
	})
	result = look(t, half, want)
	assert.Equal(t, domain.StatusError, result.Status)
	assert.Equal(t, "the answer broke off: unexpected EOF", result.Reason)
	assert.Equal(t, http.StatusOK, result.HTTPStatus)

	assert.Equal(t, domain.StatusOK, look(t, half, domain.ProbeAssertions{}).Status, "nobody looks into it")
}

func TestOnlyHTTPProbesExpectSomething(t *testing.T) {
	t.Parallel()

	bookmark := expecting(serve(t, says(http.StatusOK, "")), domain.ProbeAssertions{ExpectedStatuses: []int{503}})
	bookmark.Probe.Type = domain.ProbeTCP

	result := bookmarks.NewProber().Probe(t.Context(), bookmark)
	assert.Equal(t, domain.StatusOK, result.Status)
	assert.Nil(t, result.AssertionsPassed)
}

func TestSignals(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	soon, past, latency := now.Add(36*time.Hour), now.Add(-12*time.Hour), 23

	up := domain.Signal{Key: "up", Label: "Service is up", Kind: domain.SignalState, Value: 1}
	down := up
	down.Value = 0
	took := domain.Signal{Key: "latency_ms", Label: "Response time", Unit: "ms", Kind: domain.SignalNumeric, Value: 23}
	expected := domain.Signal{Key: "assertion.passed", Label: "Answer is as expected", Kind: domain.SignalState, Value: 1}
	other := expected
	other.Value = 0
	ends := func(at time.Time, days float64) domain.Signal {
		return domain.Signal{
			Key: "tls_expires_at", Label: "Certificate expires", Unit: "days", Kind: domain.SignalExpiry, Timestamp: &at, Value: days,
		}
	}

	for name, test := range map[string]struct {
		status  domain.Status
		latency *int
		payload string
		want    []domain.Signal
	}{
		"plain":       {domain.StatusOK, &latency, `{"status_code":200}`, []domain.Signal{up, took}},
		"no answer":   {domain.StatusError, nil, `{"reason":"refused"}`, []domain.Signal{down}},
		"no payload":  {domain.StatusOK, nil, ``, []domain.Signal{up}},
		"as expected": {domain.StatusOK, &latency, `{"assertions_passed":true}`, []domain.Signal{up, took, expected}},
		"not as expected": {
			domain.StatusDegraded, &latency, `{"assertions_passed":false,"assertion_error":"x"}`, []domain.Signal{up, took, other},
		},
		"ends soon": {
			domain.StatusOK, nil, `{"tls_expires_at":"` + soon.Format(time.RFC3339) + `"}`, []domain.Signal{up, ends(soon, 1.5)},
		},
		"has ended": {
			domain.StatusError, nil, `{"assertions_passed":false,"tls_expires_at":"` + past.Format(time.RFC3339) + `"}`,
			[]domain.Signal{down, other, ends(past, -0.5)},
		},
	} {
		signals := bookmarks.SignalsOf(domain.Snapshot{
			SourceKind: domain.SourceBookmark, Status: test.status, LatencyMS: test.latency,
			Payload: json.RawMessage(test.payload), RecordedAt: now,
		})
		assert.Equal(t, test.want, signals, name)

		for _, signal := range signals {
			assert.True(t, signal.Valid(), name)
		}
	}
}

func TestWhatIsStoredOfAssertions(t *testing.T) {
	t.Parallel()

	f := newFixture()
	address := serve(t, says(http.StatusOK, "canary"))

	stored := func(want domain.ProbeAssertions) map[string]any {
		snapshot, err := f.ProbeNow(t.Context(), f.create(t, expecting(address, want)).ID)
		require.NoError(t, err)

		var payload map[string]any
		require.NoError(t, json.Unmarshal(snapshot.Payload, &payload))

		return payload
	}

	assert.Equal(t, map[string]any{"status_code": 200.0}, stored(domain.ProbeAssertions{}))
	assert.Equal(t, map[string]any{"status_code": 200.0, "assertions_passed": true}, stored(domain.ProbeAssertions{BodyContains: "canary"}))
	assert.Equal(t, map[string]any{
		"status_code": 200.0, "assertions_passed": false,
		"reason": `body contains "canary"`, "assertion_error": `body contains "canary"`,
	}, stored(domain.ProbeAssertions{BodyNotContains: "canary"}))
}

func TestAChangeOfTheAssertionsDuringAProbeDropsTheResult(t *testing.T) {
	t.Parallel()

	f := newFixture()

	var entry bookmarks.Entry

	entry = f.create(t, probed(serve(t, func(_ http.ResponseWriter, r *http.Request) {
		changed := entry.Bookmark
		changed.ProbeAssertions.BodyContains = "ready"

		_, err := f.Update(r.Context(), domain.Client{}, uuid.New(), changed)
		assert.NoError(t, err)
	})))

	_, err := f.ProbeNow(t.Context(), entry.ID)
	require.ErrorIs(t, err, domain.ErrChanged)
}

func TestAChangeOfTheAssertionsProbesAnew(t *testing.T) {
	t.Parallel()

	f := newFixture()
	limit := func(ms int) domain.ProbeAssertions { return domain.ProbeAssertions{MaxLatencyMS: &ms} }
	entry := f.create(t, expecting("https://nas.example.com", limit(100)))

	version := func(want domain.ProbeAssertions) string {
		changed := entry.Bookmark
		changed.ProbeAssertions = want

		_, err := f.Update(t.Context(), domain.Client{}, uuid.New(), changed)
		require.NoError(t, err)

		targets, err := f.Targets(t.Context())
		require.NoError(t, err)
		require.Len(t, targets, 1)

		return targets[0].Version
	}

	first := version(limit(100))
	assert.Equal(t, first, version(limit(100)), "the same limit somewhere else in memory")
	assert.NotEqual(t, first, version(limit(200)))
	assert.NotEqual(t, first, version(domain.ProbeAssertions{}))
}

func TestAssertionsAreKeptForWhoeverDoesNotSayThem(t *testing.T) {
	t.Parallel()

	f := newFixture()
	want := domain.ProbeAssertions{BodyContains: "ready"}
	entry := f.create(t, expecting("https://nas.example.com", want))

	changed := entry.Bookmark
	changed.Title, changed.ProbeAssertions = "NAS", domain.ProbeAssertions{BodyContains: "ignored"}

	kept, err := f.UpdateKeepingAssertions(t.Context(), domain.Client{}, uuid.New(), changed)
	require.NoError(t, err)
	assert.Equal(t, "NAS", kept.Title)
	assert.Equal(t, want, kept.ProbeAssertions)

	changed.ProbeAssertions = domain.ProbeAssertions{}

	cleared, err := f.Update(t.Context(), domain.Client{}, uuid.New(), changed)
	require.NoError(t, err)
	assert.True(t, cleared.ProbeAssertions.IsZero())

	changed.ID = uuid.New()
	_, err = f.UpdateKeepingAssertions(t.Context(), domain.Client{}, uuid.New(), changed)
	require.ErrorIs(t, err, domain.ErrNotFound)
}

// watcher notes what it hears of. It calls after once a transaction is committed.
type watcher struct {
	seen   []domain.Observation
	forgot []uuid.UUID
	after  func()
	err    error
}

func (w *watcher) Observe(_ context.Context, _ ports.Store, seen domain.Observation) (func(), error) {
	w.seen = append(w.seen, seen)

	return w.after, w.err
}

func (w *watcher) Forget(ctx context.Context, tx ports.Store, kind domain.SourceKind, id uuid.UUID) (func(), error) {
	if _, err := tx.Bookmark(ctx, id); err != nil || kind != domain.SourceBookmark {
		return nil, errors.New("it is gone already")
	}

	w.forgot = append(w.forgot, id)

	return w.after, w.err
}

func watchedBy(w *watcher) *fixture {
	store, hub := memstore.New(), events.New()

	return &fixture{store: store, hub: hub, Service: bookmarks.New(bookmarks.Options{Store: store, Events: hub, Watcher: w})}
}

func TestTheWatcherSeesEveryProbe(t *testing.T) {
	t.Parallel()

	w := &watcher{}
	f := watchedBy(w)
	entry := f.create(t, expecting(serve(t, says(http.StatusOK, "")), domain.ProbeAssertions{BodyContains: "ready"}))

	stored := func() int {
		snapshots, err := f.store.SnapshotsSince(t.Context(), domain.SourceBookmark, entry.ID, time.Time{})
		require.NoError(t, err)

		return len(snapshots)
	}

	// Without anything to do afterwards.
	snapshot, err := f.ProbeNow(t.Context(), entry.ID)
	require.NoError(t, err)
	require.Len(t, w.seen, 1)
	assert.Equal(t, snapshot, w.seen[0].Snapshot)
	assert.Equal(t, `body does not contain "ready"`, w.seen[0].Reason)
	assert.Equal(t, entry.Title, w.seen[0].Bookmark.Title)
	assert.Nil(t, w.seen[0].Connector)

	called := 0
	w.after = func() {
		called++

		assert.Equal(t, 2, stored(), "it is committed by then")
	}

	_, err = f.ProbeNow(t.Context(), entry.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, called)

	w.err = errors.New("no")
	_, err = f.ProbeNow(t.Context(), entry.ID)
	require.ErrorIs(t, err, w.err)
	assert.Equal(t, 1, called)
	assert.Equal(t, 2, stored(), "nothing is stored that was not looked at")
}

func TestTheWatcherForgetsWhatIsRemoved(t *testing.T) {
	t.Parallel()

	w := &watcher{err: errors.New("no")}
	f := watchedBy(w)
	a, b, c := f.create(t, link("A")), f.create(t, link("B")), f.create(t, link("C"))

	require.ErrorIs(t, f.Delete(t.Context(), domain.Client{}, uuid.New(), a.ID), w.err)
	assert.Len(t, f.titles(t), 3)

	called := 0
	w.err, w.forgot = nil, nil
	w.after = func() {
		called++

		_, err := f.store.Bookmark(t.Context(), a.ID)
		assert.ErrorIs(t, err, domain.ErrNotFound, "it is committed by then")
	}

	require.NoError(t, f.Delete(t.Context(), domain.Client{}, uuid.New(), a.ID))
	assert.Equal(t, []uuid.UUID{a.ID}, w.forgot)
	assert.Equal(t, 1, called)

	d := f.create(t, link("D"))
	w.forgot = nil

	require.NoError(t, f.store.InTx(t.Context(), func(tx ports.Store) error {
		return f.Replace(t.Context(), tx, []domain.Bookmark{b.Bookmark, link("New")})
	}))
	assert.ElementsMatch(t, []uuid.UUID{c.ID, d.ID}, w.forgot, "and not the one that stays")
	assert.Equal(t, 1, called, "the import tells everyone itself")
	assert.Equal(t, []string{"Services/B", "Services/New"}, f.titles(t))
}

// Where an answer leads is looked at only if someone asks for that.
func TestAnswersThatLeadElsewhere(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/login", http.StatusFound)
		}
	}))
	t.Cleanup(server.Close)

	for name, test := range map[string]struct {
		want   domain.ProbeAssertions
		status domain.Status
		code   int
	}{
		"nothing asked":    {domain.ProbeAssertions{}, domain.StatusOK, http.StatusOK},
		"the page itself":  {domain.ProbeAssertions{ExpectedStatuses: []int{200}}, domain.StatusOK, http.StatusOK},
		"the redirect":     {domain.ProbeAssertions{ExpectedStatuses: []int{302}}, domain.StatusOK, http.StatusFound},
		"another redirect": {domain.ProbeAssertions{ExpectedStatuses: []int{301}}, domain.StatusDegraded, http.StatusFound},
		"where it leads":   {domain.ProbeAssertions{HeaderName: "location", HeaderContains: "/login"}, domain.StatusOK, http.StatusFound},
	} {
		result := bookmarks.NewProber().Probe(t.Context(), domain.Bookmark{
			URL: server.URL, Probe: domain.Probe{Type: domain.ProbeHTTP}, ProbeAssertions: test.want,
		})
		assert.Equal(t, test.status, result.Status, name)
		assert.Equal(t, test.code, result.HTTPStatus, name)
	}
}
