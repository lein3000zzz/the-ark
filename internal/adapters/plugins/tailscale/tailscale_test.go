package tailscale

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/embedtest"
)

const (
	oauthSecret = `{"client_id":"client-1","client_secret":"tskey-client-hunter2"}`
	keySecret   = `{"api_key":"tskey-api-hunter2"}`
)

var now = time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

// control is a control server with one OAuth client, one API key and the devices of a test.
type control struct {
	url string

	mu      sync.Mutex
	devices string
	// lifetime is how long its tokens are said to last, in seconds.
	lifetime int
	issued   int
	revoked  map[string]bool
	paths    []string
}

func newControl(t *testing.T, devices string) *control {
	t.Helper()

	c := &control{devices: devices, lifetime: 3600, revoked: map[string]bool{}}
	server := httptest.NewServer(c)
	t.Cleanup(server.Close)
	c.url = server.URL

	return c
}

func (c *control) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if r.Method == http.MethodPost && r.URL.Path == "/api/v2/oauth/token" {
		if r.PostFormValue("grant_type") != "client_credentials" || r.PostFormValue("client_id") != "client-1" ||
			r.PostFormValue("client_secret") != "tskey-client-hunter2" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"API token invalid"}`))

			return
		}

		c.issued++
		_, _ = fmt.Fprintf(w, `{"access_token":"tskey-token-%d","token_type":"Bearer","expires_in":%d}`, c.issued, c.lifetime)

		return
	}

	bearer := r.Header.Get("Authorization")
	if bearer != "Bearer tskey-api-hunter2" &&
		(bearer != fmt.Sprintf("Bearer tskey-token-%d", c.issued) || c.revoked[bearer]) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"message":"refused Bearer tskey-token-%d"}`, c.issued)

		return
	}

	c.paths = append(c.paths, r.Method+" "+r.URL.RequestURI())
	_, _ = w.Write([]byte(c.devices))
}

func (c *control) change(change func()) {
	c.mu.Lock()
	defer c.mu.Unlock()

	change()
}

func (c *control) tokens() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.issued
}

func (c *control) config(more string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"tailnet":"example.com","base_url":%q%s}`, c.url, more))
}

// newDriver returns a driver with a clock that a test can turn.
func newDriver() (*Driver, *time.Time) {
	driver, clock := New(nil), now
	driver.now = func() time.Time { return clock }

	return driver, &clock
}

func TestSettings(t *testing.T) {
	t.Parallel()

	driver := New(nil)

	for _, good := range []string{
		`{"tailnet":"-"}`, `{"tailnet":"example.com","auth_mode":"oauth"}`, `{"tailnet":"ada@example.com","auth_mode":"api_key"}`,
		`{"tailnet":"ada.github","base_url":"https://control.example.com/","expiry_warn_days":90}`,
	} {
		require.NoError(t, driver.ValidateConfig(json.RawMessage(good)), good)
	}

	for _, bad := range []string{
		`{}`, `{"tailnet":""}`, `{"tailnet":".."}`, `{"tailnet":"a/../b"}`, `{"tailnet":"a b"}`, `{"tailnet":"a?b"}`, `{"tailnet":"a%2f"}`,
		`{"tailnet":"-","auth_mode":"password"}`, `{"tailnet":"-","base_url":"ftp://x"}`, `{"tailnet":"-","expiry_warn_days":0}`,
		`{"tailnet":"-","expiry_warn_days":91}`, `{"tailnet":"-","expiry_warn_days":1.5}`, `{"tailnet":"-","api_key":"hunter2"}`,
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, driver.ValidateConfig(json.RawMessage(bad)), &invalid, bad)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}

	require.NoError(t, driver.ValidateSecret(json.RawMessage(oauthSecret)))
	require.NoError(t, driver.ValidateSecret(json.RawMessage(keySecret)))
	require.NoError(t, driver.ValidateSecret(json.RawMessage(`{"client_id":"","client_secret":"","api_key":"tskey-api-hunter2"}`)))

	for _, bad := range []string{
		`{}`, `{"client_id":"x"}`, `{"client_secret":"hunter2"}`, `{"api_key":"hunter2 "}`, `{"api_key":"hunter2","client_id":"x"}`,
		`{"api_key":"hunter2","token":"hunter2"}`, `{"api_key":["hunter2"]}`,
	} {
		var invalid *domain.InvalidError

		require.ErrorAs(t, driver.ValidateSecret(json.RawMessage(bad)), &invalid, bad)
		assert.NotContains(t, invalid.Reason, "hunter2")
	}
}

func TestEndpoint(t *testing.T) {
	t.Parallel()

	driver := New(nil)
	endpoint := func(raw string) string { return driver.Endpoint(json.RawMessage(raw)) }
	home := endpoint(`{"tailnet":"example.com"}`)

	assert.Equal(t, home, endpoint(`{"tailnet":"example.com","base_url":"https://API.tailscale.com/","auth_mode":"oauth"}`))
	assert.Equal(t, home, endpoint(`{"tailnet":"example.com","expiry_warn_days":30}`))
	assert.NotEqual(t, home, endpoint(`{"tailnet":"example.org"}`))
	assert.NotEqual(t, home, endpoint(`{"tailnet":"example.com","auth_mode":"api_key"}`))
	assert.NotEqual(t, home, endpoint(`{"tailnet":"example.com","base_url":"https://evil.example"}`))
	assert.NotEqual(t, home, endpoint(`{}`))
}

func TestTokensAreReused(t *testing.T) {
	t.Parallel()

	c := newControl(t, `{"devices":[{"id":"1"}]}`)
	driver, clock := newDriver()

	test := func(secret string) error {
		result, err := driver.Test(t.Context(), c.config(""), json.RawMessage(secret))
		if err == nil {
			assert.Equal(t, "Tailnet with 1 device", result.Message)
			assert.Positive(t, *result.LatencyMS)
		}

		return err
	}

	require.NoError(t, test(oauthSecret))
	require.NoError(t, test(oauthSecret))
	assert.Equal(t, 1, c.tokens(), "one token for both")

	*clock = clock.Add(54 * time.Minute)

	require.NoError(t, test(oauthSecret))
	assert.Equal(t, 1, c.tokens())

	*clock = clock.Add(2 * time.Minute)

	require.NoError(t, test(oauthSecret))
	assert.Equal(t, 2, c.tokens(), "replaced before it expires")
	assert.Len(t, driver.tokens.known, 1)

	// The right client with a wrong secret does not get by with what is known of it.
	err := test(`{"client_id":"client-1","client_secret":"tskey-client-wrong"}`)
	require.ErrorContains(t, err, "401 API token invalid")
	assert.Equal(t, 2, c.tokens())

	c.change(func() { c.revoked["Bearer tskey-token-2"] = true })
	require.NoError(t, test(oauthSecret), "a revoked token is replaced at once")
	assert.Equal(t, 3, c.tokens())

	assert.Equal(t, "GET /api/v2/tailnet/example.com/devices?fields=all", c.paths[0])
}

func TestARefusedTokenIsTriedOnceMoreOnly(t *testing.T) {
	t.Parallel()

	c := newControl(t, `{"devices":[]}`)
	driver, _ := newDriver()

	_, err := driver.Test(t.Context(), c.config(""), json.RawMessage(oauthSecret))
	require.NoError(t, err)

	c.change(func() {
		for i := range 10 {
			c.revoked[fmt.Sprintf("Bearer tskey-token-%d", i)] = true
		}
	})

	_, err = driver.Test(t.Context(), c.config(""), json.RawMessage(oauthSecret))
	require.ErrorContains(t, err, "401 refused Bearer [hidden]")
	assert.NotContains(t, err.Error(), "tskey-token")
	assert.Equal(t, 2, c.tokens())
}

func TestShortLivedTokens(t *testing.T) {
	t.Parallel()

	c := newControl(t, `{"devices":[]}`)
	driver, clock := newDriver()

	poll := func() {
		_, err := driver.Poll(t.Context(), c.config(""), json.RawMessage(oauthSecret))
		require.NoError(t, err)
	}

	c.change(func() { c.lifetime = 60 })
	poll()

	*clock = clock.Add(29 * time.Second)

	poll()
	assert.Equal(t, 1, c.tokens())

	*clock = clock.Add(2 * time.Second)

	c.change(func() { c.lifetime = 0 })
	poll()
	poll()
	assert.Equal(t, 3, c.tokens(), "without a lifetime it is not kept")
}

func TestTokensAreSafeToShare(t *testing.T) {
	t.Parallel()

	c := newControl(t, `{"devices":[]}`)
	driver := New(nil)

	_, err := driver.Test(t.Context(), c.config(""), json.RawMessage(oauthSecret))
	require.NoError(t, err)

	var group sync.WaitGroup

	for range 20 {
		group.Go(func() {
			_, err := driver.Test(t.Context(), c.config(""), json.RawMessage(oauthSecret))
			assert.NoError(t, err)
		})
	}

	group.Wait()
	assert.Equal(t, 1, c.tokens())
}

func TestAPIKey(t *testing.T) {
	t.Parallel()

	c := newControl(t, `{"devices":[{"id":"1"},{"id":"2"}]}`)
	driver, _ := newDriver()

	result, err := driver.Test(t.Context(), c.config(`,"auth_mode":"api_key"`), json.RawMessage(keySecret))
	require.NoError(t, err)
	assert.Equal(t, "Tailnet with 2 devices", result.Message)
	assert.Zero(t, c.tokens())

	for secret, mode := range map[string]string{keySecret: "oauth", oauthSecret: "api_key"} {
		_, err = driver.Test(t.Context(), c.config(`,"auth_mode":"`+mode+`"`), json.RawMessage(secret))
		require.ErrorContains(t, err, "enter them again")
	}
}

func TestAnotherServerIsNoTailnet(t *testing.T) {
	t.Parallel()

	c := newControl(t, `{"message":"hello"}`)
	driver, _ := newDriver()

	_, err := driver.Poll(t.Context(), c.config(`,"auth_mode":"api_key"`), json.RawMessage(keySecret))
	require.ErrorContains(t, err, "without a list of devices")
}

type object = map[string]any

func poll(t *testing.T, devices, more string) (ports.PollResult, object) {
	t.Helper()

	c := newControl(t, `{"devices":[`+devices+`]}`)
	driver, _ := newDriver()

	result, err := driver.Poll(t.Context(), c.config(`,"auth_mode":"api_key"`+more), json.RawMessage(keySecret))
	require.NoError(t, err)

	var payload object
	require.NoError(t, json.Unmarshal(result.Payload, &payload))

	return result, payload
}

func TestPoll(t *testing.T) {
	t.Parallel()

	result, payload := poll(t, `
		{"id":"2","nodeId":"nB","name":"nas.tail1.ts.net","hostname":"nas","user":"ada@example.com","os":"linux",
			"clientVersion":"1.80.0-t1","updateAvailable":true,"addresses":["100.64.0.2","fd7a::2"],"connectedToControl":true,
			"lastSeen":"2026-01-15T11:00:00Z","tags":["tag:server"],"authorized":true,"keyExpiryDisabled":true,
			"expires":"2020-01-01T00:00:00Z","advertisedRoutes":["10.0.0.0/24","0.0.0.0/0","::/0"],"enabledRoutes":["0.0.0.0/0","::/0"]},
		{"id":"1","name":"laptop.tail1.ts.net","hostname":"Laptop","authorized":true,"connectedToControl":false,
			"lastSeen":"2026-01-15T11:59:59Z","expires":"2026-06-01T00:00:00Z","advertisedRoutes":["::/0"]}`, "")

	assert.Equal(t, domain.StatusOK, result.Status)
	assert.Empty(t, result.Reason)
	assert.Positive(t, *result.LatencyMS)
	assert.InDelta(t, 14, payload["expiry_warn_days"], 0)

	assert.Equal(t, object{
		"devices_total": 2.0, "devices_online": 1.0, "devices_offline": 1.0, "exit_nodes_total": 2.0, "exit_nodes_online": 1.0,
		"keys_expired": 0.0, "keys_expiring_soon": 0.0, "unauthorized_count": 0.0, "updates_available": 1.0,
	}, payload["summary"])

	devices := payload["devices"].([]any)
	require.Len(t, devices, 2)
	assert.Equal(t, object{
		"id": "2", "name": "nas.tail1.ts.net", "hostname": "nas", "user": "ada@example.com", "os": "linux",
		"client_version": "1.80.0-t1", "update_available": true, "addresses": []any{"100.64.0.2", "fd7a::2"}, "online": true,
		"last_seen": "2026-01-15T11:00:00Z", "tags": []any{"tag:server"}, "authorized": true, "is_exit_node": true,
		"exit_node_enabled": true, "key_expiry_disabled": true, "expires": "2020-01-01T00:00:00Z",
		"key_expired": false, "key_expiring_soon": false,
	}, devices[1])

	laptop := devices[0].(object)
	assert.Equal(t, false, laptop["online"], "what the control server says counts, not when it was seen")
	assert.Equal(t, true, laptop["is_exit_node"])
	assert.Equal(t, false, laptop["exit_node_enabled"])
	assert.Equal(t, []any{}, laptop["tags"])

	values := map[string]float64{}
	for _, sample := range result.Samples {
		values[sample.Key] = sample.Value
	}

	assert.Equal(t, map[string]float64{
		"devices_total": 2, "devices_online": 1, "keys_expiring": 0, "exit_nodes_online": 1,
	}, values)
}

// One that waits for approval is of no use as an exit node yet.
func TestExitNodesOnlineAreThoseThatWork(t *testing.T) {
	t.Parallel()

	_, payload := poll(t, `{"id":"1","authorized":true,"connectedToControl":true,"advertisedRoutes":["0.0.0.0/0"]}`, "")
	assert.InDelta(t, 1, payload["summary"].(object)["exit_nodes_total"], 0)
	assert.InDelta(t, 0, payload["summary"].(object)["exit_nodes_online"], 0)
}

func TestDevicesAreClassified(t *testing.T) {
	t.Parallel()

	for name, test := range map[string]struct {
		device string
		more   string
		want   object
		reason string
	}{
		"seen a moment ago":       {`"lastSeen":"2026-01-15T11:57:00Z"`, "", object{"online": true}, ""},
		"seen too long ago":       {`"lastSeen":"2026-01-15T11:56:59Z"`, "", object{"online": false}, ""},
		"never seen":              {`"lastSeen":""`, "", object{"online": false, "last_seen": nil}, ""},
		"expired":                 {`"expires":"2026-01-15T12:00:00Z"`, "", object{"key_expired": true, "key_expiring_soon": false}, "1 key expired"},
		"expires in a moment":     {`"expires":"2026-01-15T12:00:01Z"`, "", object{"key_expired": false, "key_expiring_soon": true}, "within 14 days"},
		"expires in 14 days":      {`"expires":"2026-01-29T12:00:00Z"`, "", object{"key_expiring_soon": true}, "within 14 days"},
		"expires after 14 days":   {`"expires":"2026-01-29T12:00:01Z"`, "", object{"key_expiring_soon": false}, ""},
		"a longer warning":        {`"expires":"2026-02-10T12:00:00Z"`, `,"expiry_warn_days":30`, object{"key_expiring_soon": true}, "within 30 days"},
		"a shorter warning":       {`"expires":"2026-01-17T12:00:00Z"`, `,"expiry_warn_days":1`, object{"key_expiring_soon": false}, ""},
		"never expires, old date": {`"expires":"2020-01-01T00:00:00Z","keyExpiryDisabled":true`, "", object{"key_expired": false}, ""},
		"never expires, year 1":   {`"expires":"0001-01-01T00:00:00Z"`, "", object{"key_expired": false, "expires": nil}, ""},
		"waits for approval":      {`"authorized":false`, "", object{"authorized": false}, "1 device waiting for approval"},
		"an exit node": {
			`"advertisedRoutes":["0.0.0.0/0"],"enabledRoutes":["0.0.0.0/0"]`, "",
			object{"is_exit_node": true, "exit_node_enabled": true}, "",
		},
		"approved, but no longer offered": {
			`"enabledRoutes":["0.0.0.0/0"]`, "", object{"is_exit_node": true, "exit_node_enabled": false}, "",
		},
		"a subnet router":          {`"enabledRoutes":["10.0.0.0/8"]`, "", object{"is_exit_node": false}, ""},
		"no hostname":              {`"hostname":""`, "", object{"hostname": "nas"}, ""},
		"an identifier of its own": {`"id":"","nodeId":"nB"`, "", object{"id": "nB"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			result, payload := poll(t, `{"id":"1","name":"nas.tail1.ts.net","hostname":"nas","authorized":true,`+test.device+`}`, test.more)
			device := payload["devices"].([]any)[0].(object)

			for field, want := range test.want {
				assert.Equal(t, want, device[field], field)
			}

			if test.reason == "" {
				assert.Equal(t, domain.StatusOK, result.Status)
			} else {
				assert.Equal(t, domain.StatusDegraded, result.Status)
				assert.Contains(t, result.Reason, test.reason)
			}
		})
	}
}

func TestSearchItems(t *testing.T) {
	t.Parallel()

	result, _ := poll(t, `{"id":"12 3&x","name":"nas.tail1.ts.net","hostname":"nas","os":"linux","user":"ada@example.com",
		"addresses":["100.64.0.2"],"tags":["tag:server"],"connectedToControl":true,"authorized":true}`, "")
	connector := domain.Connector{ID: uuid.MustParse("8a8b8c8d-0000-4000-8000-000000000000"), Name: "Home"}

	assert.Equal(t, []domain.SearchItem{{
		Kind: "device", Title: "nas", Subtitle: "nas.tail1.ts.net, online · Home",
		URL:      "/tailscale?connector=8a8b8c8d-0000-4000-8000-000000000000&device=12+3%26x",
		Keywords: []string{"tailscale", "linux", "ada@example.com", "100.64.0.2", "tag:server"},
	}}, New(nil).SearchItems(result.Payload, connector))

	assert.Empty(t, New(nil).SearchItems(json.RawMessage("<"), connector))
}

func TestWhatStrangersSee(t *testing.T) {
	t.Parallel()

	const devices = `
		{"id":"7","name":"laptop.tail1234.ts.net","hostname":"laptop","user":"ada@example.com","os":"linux",
			"addresses":["100.64.0.7","fd7a:115c:a1e0::7"],"connectedToControl":true,"authorized":true,
			"advertisedRoutes":["0.0.0.0/0"],"enabledRoutes":["0.0.0.0/0"],"expires":"2026-01-16T00:00:00Z"},
		{"id":"8","name":"phone.tail1234.ts.net","hostname":"phone","user":"ada@example.com","addresses":["100.64.0.8"],
			"connectedToControl":false,"authorized":true,"keyExpiryDisabled":true}`

	result, _ := poll(t, devices, "")
	view, raw := embedtest.Show(t, New(nil), "tailscale_overview", domain.EmbedConfig{}, json.RawMessage(`{"tailnet":"example.com"}`), result)

	require.NotNil(t, view.Tailscale)
	assert.Equal(t, 1, view.Tailscale.DevicesOnline)
	assert.Equal(t, 2, view.Tailscale.DevicesTotal)
	assert.Equal(t, 1, view.Tailscale.ExitNodesOnline)
	assert.Equal(t, "warning", view.Tailscale.KeyHealth)
	assert.Len(t, view.Tailscale.Online, 1)

	for _, private := range []string{"laptop", "phone", "ts.net", "example.com", "100.64", "fd7a", "linux", "ada"} {
		assert.NotContains(t, raw, private)
	}
}
