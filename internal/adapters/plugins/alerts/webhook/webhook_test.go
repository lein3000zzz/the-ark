package webhook_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/alerts/webhook"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	// path and query are what makes an address a credential.
	path       = "/services/T0hunter2/B0-token"
	query      = "?key=hunter2%2Fkey&b=2"
	signingKey = `hunter2 "signs" /it`
)

var (
	none  = json.RawMessage(`{}`)
	began = time.Date(2026, 5, 6, 7, 8, 9, 123456789, time.UTC)
)

type received struct {
	method string
	uri    string
	header http.Header
	body   []byte
}

// serve returns a server that answers with a status, and what it was sent.
func serve(t *testing.T, status int) (address string, requests chan received) {
	t.Helper()

	requests = make(chan received, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		requests <- received{r.Method, r.RequestURI, r.Header, body}

		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)

	return server.URL, requests
}

func handle(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return server.URL
}

func secretOf(t *testing.T, address, key string) json.RawMessage {
	t.Helper()

	raw, err := json.Marshal(map[string]string{"url": address, "signing_secret": key})
	require.NoError(t, err)

	return raw
}

func message(event domain.AlertEvent, items ...domain.AlertItem) domain.AlertMessage {
	return domain.AlertMessage{
		Event: event, Severity: domain.SeverityCritical, Title: "pve-2 is offline", Text: "all of it", Items: items,
		URL: "https://ark.example.com/alerts", At: began.Add(90 * time.Second),
	}
}

func send(t *testing.T, address string) error {
	t.Helper()

	_, err := webhook.New(nil).Send(t.Context(), none, secretOf(t, address+path+query, signingKey), message(domain.AlertFire))

	return err
}

// tellsNothing fails if an error has any part of the address or the signing secret in it.
func tellsNothing(t *testing.T, err error, address string) {
	t.Helper()

	parsed, parseErr := url.Parse(address)
	require.NoError(t, parseErr)

	for _, part := range []string{parsed.Host, parsed.Hostname(), "hunter2", "services", "B0-token", "signs"} {
		assert.NotContains(t, strings.ToLower(err.Error()), strings.ToLower(part))
	}
}

func isInvalid(err error) bool {
	_, ok := err.(*domain.InvalidError) //nolint:errorlint // It must not be wrapped in something else either.

	return ok
}

func TestManifest(t *testing.T) {
	t.Parallel()

	manifest, err := webhook.New(nil).Manifest().Normalize()
	require.NoError(t, err)
	assert.Equal(t, "webhook", manifest.ID)
	assert.Equal(t, domain.PluginAlertChannel, manifest.Category)
	assert.True(t, manifest.Has(domain.CapabilityAlertSend))
	assert.Nil(t, manifest.NavItem)

	for _, field := range manifest.SecretSchema {
		assert.True(t, field.Secret, field.Key)
	}
}

func TestValidate(t *testing.T) {
	t.Parallel()

	channel := webhook.New(nil)

	for _, good := range []string{`{}`, `{"timeout_sec":1}`, `{"timeout_sec":30,"allow_insecure_tls":true}`} {
		require.NoError(t, channel.ValidateConfig(json.RawMessage(good)), good)
	}

	for _, bad := range []string{
		`{"timeout_sec":0}`, `{"timeout_sec":31}`, `{"timeout_sec":9223372036854775807}`, `{"timeout_sec":"5"}`,
		`{"allow_insecure_tls":1}`, `{"url":"https://example.com/hunter2"}`, `[]`,
	} {
		err := channel.ValidateConfig(json.RawMessage(bad))
		require.Error(t, err, bad)
		assert.True(t, isInvalid(err), bad)
		assert.NotContains(t, err.Error(), "hunter2")
	}

	for _, good := range []string{
		`{"url":"https://example.com/hunter2?a=b"}`, `{"url":"http://192.0.2.1:8080","signing_secret":""}`,
		`{"url":"https://example.com","signing_secret":"12345678"}`,
	} {
		require.NoError(t, channel.ValidateSecret(json.RawMessage(good)), good)
	}

	for _, bad := range []string{
		`{}`, `null`, `{"url":" "}`, `{"url":"example.com/hunter2"}`, `{"url":"ftp://example.com/hunter2"}`,
		`{"url":"https://ada:hunter2@example.com"}`, `{"url":"https://example.com/%zzhunter2"}`,
		`{"url":"https://example.com","signing_secret":"hunter2"}`, `{"url":"https://example.com","signing_secret":"hunter2hünter"}`,
		`{"url":"https://example.com","signing_secret":"hunter2\nhunter2"}`, `{"signing_secret":"hunter2hunter2"}`,
		`{"url":"https://example.com","signing_secret":"` + strings.Repeat("hunter2", 100) + `"}`,
		`{"url":"https://example.com","token":"hunter2"}`,
	} {
		err := channel.ValidateSecret(json.RawMessage(bad))
		require.Error(t, err, bad)
		assert.True(t, isInvalid(err), bad)
		assert.NotContains(t, err.Error(), "hunter2")
	}
}

func TestTheRequestIsSigned(t *testing.T) {
	t.Parallel()

	address, requests := serve(t, http.StatusAccepted)

	refs, err := webhook.New(nil).Send(t.Context(), none, secretOf(t, address+path+query, signingKey), message(domain.AlertFire))
	require.NoError(t, err)
	assert.Empty(t, refs)

	got := <-requests
	mac := hmac.New(sha256.New, []byte(signingKey))
	_, _ = mac.Write(got.body)

	assert.Equal(t, "sha256="+hex.EncodeToString(mac.Sum(nil)), got.header.Get("X-Ark-Signature-256"))
	assert.Equal(t, http.MethodPost, got.method)
	assert.Equal(t, path+query, got.uri)
	assert.Equal(t, "application/json", got.header.Get("Content-Type"))
	assert.Equal(t, "the-ark", got.header.Get("User-Agent"))
	assert.Equal(t, "fire", got.header.Get("X-Ark-Event"))

	_, err = webhook.New(nil).Send(t.Context(), none, secretOf(t, address, ""), message(domain.AlertFire))
	require.NoError(t, err)

	unsigned := <-requests
	assert.NotContains(t, unsigned.header, "X-Ark-Signature-256")
}

func TestTheBody(t *testing.T) {
	t.Parallel()

	address, requests := serve(t, http.StatusOK)
	id, other := uuid.New(), uuid.New()
	ended := began.Add(65 * time.Second)

	_, err := webhook.New(nil).Send(t.Context(), none, secretOf(t, address, ""), message(domain.AlertDigest,
		domain.AlertItem{
			IncidentID: id, Event: domain.AlertResolve, Severity: domain.SeverityCritical, Title: "pve-2 is back",
			Place: "Proxmox · Home", Detail: "after a while", StartedAt: began, ResolvedAt: &ended,
		},
		domain.AlertItem{IncidentID: other, Event: domain.AlertFire, Severity: domain.SeverityWarning, Title: "b", StartedAt: began},
		domain.AlertItem{Event: domain.AlertFire, Severity: domain.SeverityWarning, Title: "c", StartedAt: began, Instant: true},
	))
	require.NoError(t, err)

	var body map[string]any
	require.NoError(t, json.Unmarshal((<-requests).body, &body))

	sentAt, err := time.Parse(time.RFC3339, body["sent_at"].(string))
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), sentAt, time.Minute)
	delete(body, "sent_at")

	want := `{
		"version": 1, "event": "digest", "severity": "critical", "summary": "pve-2 is offline", "detail": "all of it",
		"incident_id": "` + id.String() + `", "started_at": "2026-05-06T07:08:09Z", "resolved_at": "2026-05-06T07:09:14Z",
		"duration_sec": 65, "url": "https://ark.example.com/alerts",
		"items": [
			{"incident_id": "` + id.String() + `", "event": "resolve", "severity": "critical", "summary": "pve-2 is back",
			 "place": "Proxmox · Home", "detail": "after a while", "started_at": "2026-05-06T07:08:09Z",
			 "resolved_at": "2026-05-06T07:09:14Z", "duration_sec": 65},
			{"incident_id": "` + other.String() + `", "event": "fire", "severity": "warning", "summary": "b", "place": "", "detail": "",
			 "started_at": "2026-05-06T07:08:09Z", "resolved_at": null, "duration_sec": 90},
			{"incident_id": null, "event": "fire", "severity": "warning", "summary": "c", "place": "", "detail": "",
			 "started_at": "2026-05-06T07:08:09Z", "resolved_at": null, "duration_sec": 0}
		]
	}`

	got, err := json.Marshal(body)
	require.NoError(t, err)
	assert.JSONEq(t, want, string(got))
}

// Whoever takes the messages finds the incident again by these.
func TestAnIncidentLooksTheSameUntilItIsOver(t *testing.T) {
	t.Parallel()

	address, requests := serve(t, http.StatusOK)
	channel := webhook.New(nil)
	id, ended := uuid.New(), began.Add(time.Hour)

	// The database keeps microseconds, so what comes from there is not quite the same.
	for event, started := range map[domain.AlertEvent]time.Time{
		domain.AlertFire: began, domain.AlertRenotify: began.Truncate(time.Microsecond), domain.AlertResolve: began.Truncate(time.Microsecond),
	} {
		item := domain.AlertItem{IncidentID: id, Event: event, StartedAt: started}
		if event == domain.AlertResolve {
			item.ResolvedAt = &ended
		}

		_, err := channel.Send(t.Context(), none, secretOf(t, address, ""), message(event, item))
		require.NoError(t, err)

		var body struct {
			Event      string  `json:"event"`
			IncidentID string  `json:"incident_id"`
			StartedAt  string  `json:"started_at"`
			ResolvedAt *string `json:"resolved_at"`
			Duration   int     `json:"duration_sec"`
		}

		got := <-requests
		require.NoError(t, json.Unmarshal(got.body, &body))
		assert.Equal(t, string(event), body.Event)
		assert.Equal(t, string(event), got.header.Get("X-Ark-Event"))
		assert.Equal(t, id.String(), body.IncidentID)
		assert.Equal(t, "2026-05-06T07:08:09Z", body.StartedAt)

		if event == domain.AlertResolve {
			require.NotNil(t, body.ResolvedAt)
			assert.Equal(t, 3600, body.Duration)
		} else {
			assert.Nil(t, body.ResolvedAt)
			assert.Equal(t, 90, body.Duration)
		}
	}
}

func TestTestSendsAnEventOfItsOwn(t *testing.T) {
	t.Parallel()

	address, requests := serve(t, http.StatusNoContent)

	result, err := webhook.New(nil).Test(t.Context(), none, secretOf(t, address+path, ""))
	require.NoError(t, err)
	assert.Equal(t, "The webhook took the test alert", result.Message)
	require.NotNil(t, result.LatencyMS)
	assert.Positive(t, *result.LatencyMS)

	got := <-requests
	assert.Equal(t, "test", got.header.Get("X-Ark-Event"))
	assert.Contains(t, string(got.body), `"event":"test"`)
	assert.Contains(t, string(got.body), `"items":[]`)
	assert.Contains(t, string(got.body), `"incident_id":null`)
}

func TestStatuses(t *testing.T) {
	t.Parallel()

	for status, again := range map[int]bool{
		http.StatusBadRequest: false, http.StatusUnauthorized: false, http.StatusNotFound: false, http.StatusGone: false,
		http.StatusRequestTimeout: true, http.StatusTooManyRequests: true, http.StatusInternalServerError: true,
		http.StatusServiceUnavailable: true,
	} {
		// The answer repeats the credentials, which must not get any further.
		address := handle(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, path+query+signingKey)
		})

		err := send(t, address)
		require.EqualError(t, err, "the webhook answered "+strconv.Itoa(status))
		assert.Equal(t, again, !isInvalid(err), status)
		tellsNothing(t, err, "http://nowhere.example.com")
	}
}

func TestRetryAfter(t *testing.T) {
	t.Parallel()

	for header, want := range map[string]time.Duration{
		"7": 7 * time.Second, "999999": time.Hour, "0": 0, "-5": 0, "soon": 0, "99999999999999999999": 0,
		time.Now().Add(-time.Hour).UTC().Format(http.TimeFormat):       0,
		time.Now().Add(10 * time.Minute).UTC().Format(http.TimeFormat): 10 * time.Minute,
	} {
		address := handle(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", header)
			w.WriteHeader(http.StatusTooManyRequests)
		})

		err := send(t, address)

		var limited *domain.RateLimitError
		if want == 0 {
			require.EqualError(t, err, "the webhook answered 429", header)

			continue
		}

		require.ErrorAs(t, err, &limited, header)
		assert.InDelta(t, want.Seconds(), limited.RetryAfter.Seconds(), 5, header)
	}
}

func TestRedirectsAreNotFollowed(t *testing.T) {
	t.Parallel()

	other, requests := serve(t, http.StatusOK)

	for _, to := range []string{other, "http://%zz" + path} {
		address := handle(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", to)
			w.WriteHeader(http.StatusTemporaryRedirect)
		})

		err := send(t, address)
		require.ErrorContains(t, err, "307 and leads elsewhere")
		tellsNothing(t, err, address)
		tellsNothing(t, err, other)
	}

	assert.Empty(t, requests)
}

func TestCertificates(t *testing.T) {
	t.Parallel()

	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)

	channel, secret := webhook.New(nil), secretOf(t, server.URL+path, signingKey)

	_, err := channel.Send(t.Context(), json.RawMessage(`{"allow_insecure_tls":true}`), secret, message(domain.AlertFire))
	require.NoError(t, err)

	// The one that was let through must not be of use to the next.
	_, err = channel.Send(t.Context(), json.RawMessage(`{"allow_insecure_tls":false}`), secret, message(domain.AlertFire))
	require.ErrorIs(t, err, rest.ErrCertificate)
	assert.False(t, isInvalid(err))
	tellsNothing(t, err, server.URL)
}

func TestTimeouts(t *testing.T) {
	t.Parallel()

	address := handle(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	})

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()

	_, err := webhook.New(nil).Send(ctx, none, secretOf(t, address+path, ""), message(domain.AlertFire))
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.False(t, isInvalid(err))
	tellsNothing(t, err, address)

	start := time.Now()
	_, err = webhook.New(nil).Send(t.Context(), json.RawMessage(`{"timeout_sec":1}`), secretOf(t, address+path, ""), message(domain.AlertFire))
	require.EqualError(t, err, "the webhook did not answer in time")
	assert.Less(t, time.Since(start), 5*time.Second)
}

// The rest of a long answer is of no interest, and must not hold the message up.
func TestALongAnswerIsNotReadToTheEnd(t *testing.T) {
	t.Parallel()

	address := handle(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write(make([]byte, 128*1024))
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})

	start := time.Now()

	require.NoError(t, send(t, address))
	assert.Less(t, time.Since(start), 5*time.Second)
}

func TestFailuresOfTheNetworkTellNothing(t *testing.T) {
	t.Parallel()

	// It answers with the address in place of HTTP, in several ways of writing it.
	babble := func(text string) string {
		listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		require.NoError(t, err)
		t.Cleanup(func() { _ = listener.Close() })

		go func() {
			for {
				connection, err := listener.Accept()
				if err != nil {
					return
				}

				_, _ = connection.Read(make([]byte, 4096))
				_, _ = connection.Write([]byte(text + "\r\n\r\n"))
				_ = connection.Close()
			}
		}()

		return "http://" + listener.Addr().String()
	}

	for name, address := range map[string]string{
		"nobody there":    "http://127.0.0.1:1",
		"unknown name":    "http://hooks.invalid",
		"no TLS":          strings.Replace(babble("hunter2 is not TLS"), "http:", "https:", 1),
		"hangs up":        babble(""),
		"the path":        babble(path + query),
		"escaped":         babble(strings.ToLower(url.QueryEscape(path+query)) + " " + url.PathEscape(signingKey)),
		"unescaped":       babble("hunter2/key " + signingKey),
		"one part":        babble("T0HUNTER2 and B0-token"),
		"a line too much": babble("HTTP/1.1 200 OK\r\n" + path + " " + signingKey),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := send(t, address)
			require.ErrorContains(t, err, "the webhook was not reached: ")
			assert.False(t, isInvalid(err), "it may work the next time")
			tellsNothing(t, err, address)
		})
	}
}

func TestProxy(t *testing.T) {
	t.Parallel()

	address, requests := serve(t, http.StatusOK)
	proxy, err := url.Parse(address)
	require.NoError(t, err)

	_, err = webhook.New(proxy).Send(t.Context(), none, secretOf(t, "http://hooks.example.com/ark", ""), message(domain.AlertFire))
	require.NoError(t, err)
	assert.Equal(t, "http://hooks.example.com/ark", (<-requests).uri)
}

func TestAProxyThatIsDownIsNotNamed(t *testing.T) {
	t.Parallel()

	for _, address := range []string{"http://127.0.0.1:1", "socks5://127.0.0.1:1"} {
		proxy, err := url.Parse(address)
		require.NoError(t, err)

		_, err = webhook.New(proxy).Send(t.Context(), none, secretOf(t, "https://hooks.example.com/ark", ""), message(domain.AlertFire))
		require.ErrorContains(t, err, "connection refused")
		assert.NotContains(t, err.Error(), "127.0.0.1")
		assert.NotContains(t, err.Error(), "example")
	}
}
