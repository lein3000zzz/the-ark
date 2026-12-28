package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/httpapi"
	"github.com/lein3000zzz/the-ark/internal/adapters/pluginhost"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/proxmox"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/alerts"
	"github.com/lein3000zzz/the-ark/internal/core/services/auth"
	"github.com/lein3000zzz/the-ark/internal/core/services/backup"
	"github.com/lein3000zzz/the-ark/internal/core/services/bookmarks"
	"github.com/lein3000zzz/the-ark/internal/core/services/embeds"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/mail"
	"github.com/lein3000zzz/the-ark/internal/core/services/plugins"
	"github.com/lein3000zzz/the-ark/internal/core/services/search"
	"github.com/lein3000zzz/the-ark/internal/core/services/system"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/core/services/updates"
	"github.com/lein3000zzz/the-ark/internal/core/services/widgets"
	"github.com/lein3000zzz/the-ark/internal/crypto/vault"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const (
	testEmail    = "ada@example.com"
	testPassword = "correct horse battery"
	mailPassword = "smtp-hunter2"
	secretKey    = "0123456789abcdef0123456789abcdef"

	proxyIP  = "172.20.0.2" // Caddy
	tunnelIP = "100.100.0.5"
	deviceIP = "100.64.0.7"
	publicIP = "203.0.113.9"
)

type app struct {
	http.Handler

	mail    *memstore.Mailbox
	store   *memstore.Store
	hub     *events.Hub
	streams *httpapi.EventStreams
	driver  *memstore.Driver
	// connectors has work in the background, which a test can end.
	connectors *telemetry.Connectors
	// releases and updater are what updates are about.
	releases *releases
	updater  *sidecar
	alerts   *alerts.Service
}

// rehearsed is a plugin that reads what a test tells it to, and shows it to strangers as the real one
// would.
type rehearsed struct {
	*memstore.Driver

	shows *proxmox.Driver
}

func (r rehearsed) Manifest() domain.PluginManifest {
	manifest := r.Driver.Manifest()
	manifest.EmbedSpecs = r.shows.Manifest().EmbedSpecs

	return manifest
}

func (r rehearsed) SanitizeEmbed(
	kind domain.EmbedKind, latest domain.Snapshot, hour []domain.Snapshot, connector json.RawMessage, config domain.EmbedConfig,
) (domain.EmbedPluginView, error) {
	return r.shows.SanitizeEmbed(kind, latest, hour, connector, config)
}

func newApp(t *testing.T, util *observability.Utility, publicURL string, pingErr error) *app {
	t.Helper()

	driver := memstore.NewDriver("proxmox")
	a := newAppWith(t, util, publicURL, pingErr, rehearsed{Driver: driver, shows: proxmox.New(nil)})
	a.driver = driver

	return a
}

// newAppWith is newApp with the connector drivers of a test.
func newAppWith(
	t *testing.T, util *observability.Utility, publicURL string, pingErr error, drivers ...ports.Plugin,
) *app {
	t.Helper()

	store, mailbox := memstore.New(), &memstore.Mailbox{}

	secrets, err := vault.New(secretKey)
	require.NoError(t, err)

	authService, err := auth.New(auth.Options{
		Store: store, Mailer: mailbox, Log: util.Logger, CodeKey: []byte("a key for tests"),
		HashCost: auth.HashCost{MemoryKiB: 8, Passes: 1, Threads: 1},
	})
	require.NoError(t, err)

	installation := domain.Installation{Name: "The Ark", Version: "1.2.3", Commit: "abc123", PublicURL: publicURL}
	settings := mail.NewSettings(store, secrets)

	registry, err := ports.NewPluginRegistry(drivers...)
	require.NoError(t, err)

	hub, streams := events.New(), httpapi.NewEventStreams()
	alertService := alerts.New(alerts.Options{
		Store: store, Vault: secrets, Registry: registry, Events: hub, DB: pinger{err: pingErr}, Log: util.Logger, PublicURL: publicURL,
	})
	t.Cleanup(alertService.Close)

	bookmarkService := bookmarks.New(bookmarks.Options{Store: store, Events: hub, Watcher: alertService})
	widgetService := widgets.New(store, registry, hub)
	connectors := telemetry.NewConnectors(telemetry.Options{
		Store: store, Vault: secrets, Registry: registry, Events: hub, Watcher: alertService, Ark: alertService, Log: util.Logger,
	})

	t.Cleanup(connectors.Close)

	health := system.New(pinger{err: pingErr}, store, mailbox, installation, util.Logger)
	embedService := embeds.New(embeds.Options{Store: store, Events: hub, Health: health, Registry: registry, Log: util.Logger})

	source, updater := &releases{}, &sidecar{}
	updateService := updates.New(updates.Options{
		Store: store, Releases: source, Updater: updater, Mailer: mailbox, Events: hub, Log: util.Logger, Installation: installation,
	})

	// Without a directory, so nothing runs.
	host, err := pluginhost.New(t.Context(), pluginhost.Options{Log: util.Logger})
	require.NoError(t, err)

	external := plugins.New(plugins.Options{
		Store: store, Host: host, Registry: registry, Events: hub, Log: util.Logger, Version: installation.Version,
	})
	t.Cleanup(external.Close)

	router, err := httpapi.NewRouter(httpapi.Options{
		System: health,
		Auth:   authService,
		Mail:   mail.New(store, settings, mailbox, publicURL),
		Backup: backup.New(backup.Options{
			Store: store, Mail: settings, Bookmarks: bookmarkService, Widgets: widgetService, Connectors: connectors,
			Embeds: embedService, Alerts: alertService, Installation: installation,
		}),
		Bookmarks:      bookmarkService,
		Widgets:        widgetService,
		Embeds:         embedService,
		Connectors:     connectors,
		Search:         search.New(store, registry),
		Updates:        updateService,
		Alerts:         alertService,
		Plugins:        external,
		Events:         hub,
		Streams:        streams,
		PublicURL:      publicURL,
		Observability:  util,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12")},
		TunnelProxies:  []netip.Prefix{netip.MustParsePrefix(tunnelIP + "/32")},
	})
	require.NoError(t, err)

	return &app{
		Handler: router, mail: mailbox, store: store, hub: hub, streams: streams, connectors: connectors,
		releases: source, updater: updater, alerts: alertService,
	}
}

// browser keeps cookies as a browser does. Where it connects from is up to the test.
type browser struct {
	app     *app
	remote  string
	header  http.Header
	cookies map[string]*http.Cookie
}

func (a *app) browser(remote string, header http.Header) *browser {
	return &browser{app: a, remote: remote, header: header, cookies: map[string]*http.Cookie{}}
}

// tailnet is a device that connects through Caddy, straight from the tailnet.
func (a *app) tailnet() *browser {
	return a.browser(proxyIP, http.Header{"X-Forwarded-For": {deviceIP}})
}

// public is a visitor who comes through Cloudflare's tunnel.
func (a *app) public() *browser {
	return a.browser(proxyIP, http.Header{
		"X-Forwarded-For": {publicIP + ", " + tunnelIP}, "Cf-Connecting-Ip": {publicIP}, "Cf-Ray": {"abc"},
	})
}

func (b *browser) do(method, path string, body any, change ...func(*http.Request)) *httptest.ResponseRecorder {
	var reader io.Reader = http.NoBody

	if body != nil {
		raw, _ := json.Marshal(body) //nolint:errchkjson // Test data.
		reader = bytes.NewReader(raw)
	}

	request := httptest.NewRequestWithContext(context.Background(), method, "/api/v1"+path, reader)
	request.RemoteAddr = b.remote + ":4711"

	for name, values := range b.header {
		request.Header[name] = values
	}

	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	for _, cookie := range b.cookies {
		request.AddCookie(cookie)
	}

	for _, apply := range change {
		apply(request)
	}

	response := httptest.NewRecorder()
	b.app.ServeHTTP(response, request)

	result := response.Result()
	defer func() { _ = result.Body.Close() }()

	for _, cookie := range result.Cookies() {
		if cookie.MaxAge < 0 {
			delete(b.cookies, cookie.Name)
		} else {
			b.cookies[cookie.Name] = cookie
		}
	}

	return response
}

type object = map[string]any

func decode(t *testing.T, response *httptest.ResponseRecorder) object {
	t.Helper()

	var body object
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body), response.Body.String())

	return body
}

var credentials = object{"email": testEmail, "password": testPassword}

// setUp creates the account through b and returns the recovery codes.
func (b *browser) setUp(t *testing.T) []string {
	t.Helper()

	response := b.do(http.MethodPost, "/auth/setup",
		object{"email": testEmail, "display_name": "Ada", "password": testPassword})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	var body httpapi.RecoveryCodes
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))

	return body.Codes
}

func (b *browser) login(t *testing.T) object {
	t.Helper()

	response := b.do(http.MethodPost, "/auth/login", credentials)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())

	return decode(t, response)
}

func localApp(t *testing.T) *app {
	t.Helper()

	return newApp(t, observability.NoopUtility(), "http://localhost:3000", nil)
}

func TestSetupThroughTheAPI(t *testing.T) {
	t.Parallel()

	a := localApp(t)
	b := a.public()

	meta := decode(t, b.do(http.MethodGet, "/meta", nil))
	assert.Equal(t, true, meta["setup_required"])
	assert.Equal(t, false, meta["mail_configured"])

	assert.Len(t, b.setUp(t), 10)

	me := decode(t, b.do(http.MethodGet, "/auth/me", nil))
	assert.Equal(t, testEmail, me["user"].(object)["email"])
	assert.Equal(t, object{
		"email_2fa_enabled": true, "tailnet_fast_path_enabled": false, "trusted_device_days": 30.0,
	}, me["security"])
	assert.InDelta(t, 10, me["recovery_codes_left"], 0)
	assert.Equal(t, object{"real_ip": publicIP, "direct_tailnet": false, "via_cloudflare": true}, me["client"])

	raw := b.do(http.MethodGet, "/meta", nil)
	assert.Equal(t, false, decode(t, raw)["setup_required"])
	assert.NotContains(t, raw.Body.String(), testEmail)

	again := a.public().do(http.MethodPost, "/auth/setup",
		object{"email": "eve@example.com", "display_name": "Eve", "password": testPassword})
	assert.Equal(t, http.StatusConflict, again.Code)
	assert.Empty(t, again.Header().Values("Set-Cookie"))
}

// This goes through the real classification of clients: what matters is what a request
// looks like on the wire.
func TestTailnetFastPathOverTheWire(t *testing.T) {
	t.Parallel()

	forwarded := func(values ...string) http.Header { return http.Header{"X-Forwarded-For": values} }

	tests := map[string]struct {
		remote string
		header http.Header
		direct bool
	}{
		"device through Caddy": {proxyIP, forwarded(deviceIP), true},
		"device by itself":     {deviceIP, nil, true},

		"tunnel through Caddy":                 {proxyIP, forwarded(tunnelIP), false},
		"tunnel by itself":                     {tunnelIP, nil, false},
		"visitor through the tunnel":           {proxyIP, forwarded(publicIP + ", " + tunnelIP), false},
		"visitor who claims a tailnet address": {proxyIP, forwarded(deviceIP + ", " + tunnelIP), false},
		"device through the tunnel":            {tunnelIP, forwarded(deviceIP), false},
		"CF-Connecting-IP": {
			proxyIP, http.Header{"X-Forwarded-For": {deviceIP}, "Cf-Connecting-Ip": {deviceIP}}, false,
		},
		"CF-Ray":                                {proxyIP, http.Header{"X-Forwarded-For": {deviceIP}, "Cf-Ray": {"abc"}}, false},
		"CF-Ray, direct":                        {deviceIP, http.Header{"Cf-Ray": {"abc"}}, false},
		"CDN-Loop":                              {deviceIP, http.Header{"Cdn-Loop": {"cloudflare"}}, false},
		"public address":                        {publicIP, nil, false},
		"stranger who claims a tailnet address": {publicIP, forwarded(deviceIP), false},
	}

	for name, test := range tests {
		for _, enabled := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, enabled %t", name, enabled), func(t *testing.T) {
				t.Parallel()

				a := localApp(t)
				owner := a.tailnet()
				owner.setUp(t)

				response := owner.do(http.MethodPatch, "/auth/security", object{"tailnet_fast_path_enabled": enabled})
				require.Equal(t, http.StatusOK, response.Code)

				b := a.browser(test.remote, test.header)
				report := b.login(t)

				if test.direct && enabled {
					assert.Equal(t, "signed_in", report["status"])
					assert.Contains(t, b.cookies, "ark_session")
					assert.Equal(t, http.StatusOK, b.do(http.MethodGet, "/auth/me", nil).Code)

					return
				}

				assert.Equal(t, "mfa_required", report["status"])
				assert.NotContains(t, b.cookies, "ark_session")
				assert.Contains(t, b.cookies, "ark_challenge")
				assert.Equal(t, http.StatusUnauthorized, b.do(http.MethodGet, "/auth/me", nil).Code)
			})
		}
	}
}

func TestLoginWithCodeAndTrustedDevice(t *testing.T) {
	t.Parallel()

	a := localApp(t)
	a.public().setUp(t)
	a.mail.Connect(nil)

	b := a.public()
	report := b.login(t)
	assert.Equal(t, object{
		"status": "mfa_required", "mail_sent": true, "email_hint": "a•••@example.com",
	}, report)

	wrong := "000000"
	if a.mail.LastCode() == wrong {
		wrong = "000001"
	}

	assert.Equal(t, http.StatusUnauthorized, b.do(http.MethodPost, "/auth/verify-2fa", object{"code": wrong}).Code)

	resent := decode(t, b.do(http.MethodPost, "/auth/resend-2fa", nil))
	assert.Equal(t, true, resent["mail_sent"])

	response := b.do(http.MethodPost, "/auth/verify-2fa", object{"code": a.mail.LastCode(), "remember_device": true})
	require.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	assert.NotContains(t, b.cookies, "ark_challenge")
	assert.Contains(t, b.cookies, "ark_device")
	assert.Equal(t, http.StatusOK, b.do(http.MethodGet, "/auth/me", nil).Code)

	require.Equal(t, http.StatusNoContent, b.do(http.MethodPost, "/auth/logout", nil).Code)
	assert.NotContains(t, b.cookies, "ark_session")
	assert.Equal(t, http.StatusUnauthorized, b.do(http.MethodGet, "/auth/me", nil).Code)

	assert.Equal(t, "signed_in", b.login(t)["status"], "the device is trusted")
}

func TestRecoveryCodeCannotBeReplayed(t *testing.T) {
	t.Parallel()

	a := localApp(t)
	codes := a.public().setUp(t)

	b := a.public()
	report := b.login(t)
	assert.Equal(t, false, report["mail_sent"])
	assert.Equal(t, "not_configured", report["mail_error"])
	require.Equal(t, http.StatusNoContent, b.do(http.MethodPost, "/auth/verify-2fa", object{"code": codes[0]}).Code)

	replay := a.public()
	replay.login(t)
	assert.Equal(t, http.StatusUnauthorized,
		replay.do(http.MethodPost, "/auth/verify-2fa", object{"code": codes[0]}).Code)
	assert.NotContains(t, replay.cookies, "ark_session")
}

func TestChallengeLocksOverTheAPI(t *testing.T) {
	t.Parallel()

	a := localApp(t)
	codes := a.public().setUp(t)

	b := a.public()
	b.login(t)

	for attempt := 1; attempt <= 5; attempt++ {
		want := http.StatusUnauthorized
		if attempt == 5 {
			want = http.StatusGone
		}

		assert.Equal(t, want, b.do(http.MethodPost, "/auth/verify-2fa", object{"code": "ZZZZ-ZZZZ"}).Code)
	}

	assert.Equal(t, http.StatusGone, b.do(http.MethodPost, "/auth/verify-2fa", object{"code": codes[0]}).Code)
}

func TestTooManyLogins(t *testing.T) {
	t.Parallel()

	a := localApp(t)
	b := a.public()

	for range 10 {
		assert.Equal(t, http.StatusUnauthorized, b.do(http.MethodPost, "/auth/login", credentials).Code)
	}

	response := b.do(http.MethodPost, "/auth/login", credentials)
	assert.Equal(t, http.StatusTooManyRequests, response.Code)
	assert.Regexp(t, `^[1-9]\d*$`, response.Header().Get("Retry-After"))
}

func TestCookies(t *testing.T) {
	t.Parallel()

	https := func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "https") }

	for name, test := range map[string]struct {
		publicURL string
		change    func(*http.Request)
		secure    bool
	}{
		"HTTP":             {"http://localhost:3000", func(*http.Request) {}, false},
		"HTTPS client":     {"http://localhost:3000", https, true},
		"HTTPS public URL": {"https://ark.example.com", func(*http.Request) {}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			a := newApp(t, observability.NoopUtility(), test.publicURL, nil)
			b := a.tailnet()
			response := b.do(http.MethodPost, "/auth/setup",
				object{"email": testEmail, "display_name": "Ada", "password": testPassword}, test.change)
			require.Equal(t, http.StatusOK, response.Code)

			b.do(http.MethodPost, "/auth/login", credentials, test.change)
			require.Len(t, b.cookies, 2)

			for _, cookie := range b.cookies {
				assert.True(t, cookie.HttpOnly, cookie.Name)
				assert.Equal(t, http.SameSiteLaxMode, cookie.SameSite, cookie.Name)
				assert.Equal(t, "/", cookie.Path, cookie.Name)
				assert.Equal(t, test.secure, cookie.Secure, cookie.Name)
				assert.Positive(t, cookie.MaxAge, cookie.Name)
			}
		})
	}
}

func TestOtherSitesAreRefused(t *testing.T) {
	t.Parallel()

	a := newApp(t, observability.NoopUtility(), "https://ark.example.com", nil)
	b := a.public()
	b.setUp(t)

	set := func(pairs ...string) func(*http.Request) {
		return func(r *http.Request) {
			r.Host = "ark.internal:3000"
			for i := 0; i < len(pairs); i += 2 {
				r.Header.Set(pairs[i], pairs[i+1])
			}
		}
	}

	for name, test := range map[string]struct {
		change  func(*http.Request)
		allowed bool
	}{
		"another site":             {set("Sec-Fetch-Site", "cross-site", "Origin", "https://evil.example"), false},
		"a sibling domain":         {set("Sec-Fetch-Site", "same-site", "Origin", "https://x.example.com"), false},
		"another origin, no fetch": {set("Origin", "https://evil.example"), false},
		"an opaque origin":         {set("Origin", "null"), false},
		"the page itself":          {set("Sec-Fetch-Site", "same-origin"), true},
		"the public URL":           {set("Origin", "https://ark.example.com"), true},
		"the same host":            {set("Origin", "http://ark.internal:3000"), true},
		"no browser":               {set(), true},
	} {
		response := b.do(http.MethodPatch, "/auth/security", object{"trusted_device_days": 9}, test.change)

		if test.allowed {
			assert.Equal(t, http.StatusOK, response.Code, name)
		} else {
			assert.Equal(t, http.StatusForbidden, response.Code, name)
			assert.Equal(t, "application/problem+json", response.Header().Get("Content-Type"), name)
		}
	}
}

// Every operation needs a session, apart from the few listed here. A new one that forgets
// to ask for it fails this test.
//
// The webhook is for Telegram, which sends the token that it was given for one channel. Without that,
// there is nothing there, which alerts_test.go looks at.
//
// The last four are for strangers who were given an embed's token, which stands in for a
// session. They say nothing without one that is right, which embeds_test.go looks at, and what
// they say with it went through the sanitizer of internal/core/services/embeds.
func TestEverythingElseNeedsASession(t *testing.T) {
	t.Parallel()

	open := map[string]bool{
		"GET /api/v1/health":           true,
		"GET /api/v1/meta":             true,
		"POST /api/v1/auth/setup":      true,
		"POST /api/v1/auth/login":      true,
		"POST /api/v1/auth/verify-2fa": true,
		"POST /api/v1/auth/resend-2fa": true,

		"POST /api/v1/webhooks/telegram/{id}": true,

		"GET /api/v1/public/embeds/{token}":        true,
		"GET /api/v1/public/embeds/{token}/events": true,
		"GET /api/v1/public/badges/{file}":         true,
		"GET /badge/{file}":                        true,
	}

	spec, err := httpapi.Spec()
	require.NoError(t, err)

	var document struct {
		Paths map[string]map[string]struct {
			Security []map[string][]string `json:"security"`
		} `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(spec, &document))

	a := localApp(t)
	a.tailnet().setUp(t)

	protected := 0

	for path, operations := range document.Paths {
		for method, operation := range operations {
			name := strings.ToUpper(method) + " " + path
			assert.Equal(t, open[name], len(operation.Security) == 0, name)

			if open[name] {
				continue
			}

			protected++
			target := strings.Replace(strings.TrimPrefix(path, "/api/v1"), "{id}", "8a8b8c8d-0000-4000-8000-000000000000", 1)

			for _, session := range []string{"", "made up"} {
				b := a.tailnet()
				if session != "" {
					b.header = b.header.Clone()
					b.header.Set("Cookie", "ark_session="+session)
				}

				response := b.do(strings.ToUpper(method), target, nil)
				assert.Equal(t, http.StatusUnauthorized, response.Code, name)
				assert.Equal(t, "no-store", response.Header().Get("Cache-Control"), name)
			}
		}
	}

	assert.Greater(t, protected, 86)

	for path, method := range map[string]string{
		"/plugins": "get", "/plugins/{id}": "get", "/connectors/{id}/view": "get",
		"/connectors/{id}/actions/{action}": "post", "/connectors/{id}/queries/{query}": "post",
	} {
		assert.Contains(t, document.Paths["/api/v1"+path], method, "the plugins are looked at as well")
	}

	for _, name := range []string{
		"get ", "post /scan", "post /install", "post /{id}/approve", "post /{id}/enable", "post /{id}/disable", "post /{id}/restart", "delete /{id}",
	} {
		method, path, _ := strings.Cut(name, " ")
		assert.Contains(t, document.Paths["/api/v1/plugins/external"+path], method, "the external plugins are looked at as well")
	}

	for _, name := range []string{"get /status", "post /check", "post /apply", "patch /settings"} {
		method, path, _ := strings.Cut(name, " ")
		assert.Contains(t, document.Paths["/api/v1/updates"+path], method, "the updates are looked at as well")
	}

	for _, name := range []string{"post /action", "get /logs", "get /error-logs", "get /error-logs/{name}"} {
		method, path, _ := strings.Cut(name, " ")
		assert.Contains(t, document.Paths["/api/v1/connectors/{id}/cliproxy"+path], method, "and what looks after a proxy")
	}

	for _, name := range []string{
		"get /channels", "post /channels", "put /channels/{id}", "delete /channels/{id}", "post /channels/{id}/test",
		"post /channels/{id}/telegram/link", "post /channels/{id}/telegram/unlink",
		"get /rules", "post /rules", "put /rules/{id}", "delete /rules/{id}", "post /rules/preview", "post /rules/{id}/test",
		"post /rules/{id}/mute", "delete /rules/{id}/mute", "get /starter-pack", "post /starter-pack",
		"get /incidents", "get /mutes", "post /mutes", "delete /mutes/{id}", "get /settings", "put /settings",
		"post /heartbeat/test", "get /signals",
	} {
		method, path, _ := strings.Cut(name, " ")
		assert.Contains(t, document.Paths["/api/v1/alerts"+path], method, "and the alerts")
	}

	assert.Empty(t, a.updater.asked)
	assert.Zero(t, a.releases.asked)
}

func TestMailSettingsNeverShowThePassword(t *testing.T) {
	t.Parallel()

	a := localApp(t)
	b := a.public()
	b.setUp(t)

	settings := object{
		"host": "mail.example.com", "port": 587, "security": "starttls", "username": "ark",
		"password": mailPassword, "from_address": "ark@example.com", "from_name": "The Ark",
	}

	first := b.do(http.MethodGet, "/settings/mail", nil)
	assert.Equal(t, false, decode(t, first)["configured"])
	assert.Equal(t, "starttls", decode(t, first)["security"])

	responses := []*httptest.ResponseRecorder{b.do(http.MethodPut, "/settings/mail", settings)}

	settings["password"] = ""
	responses = append(responses,
		b.do(http.MethodPut, "/settings/mail", settings),
		b.do(http.MethodGet, "/settings/mail", nil),
	)

	for _, response := range responses {
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		assert.Equal(t, true, decode(t, response)["has_password"])
	}

	responses = append(responses,
		b.do(http.MethodGet, "/settings/export", nil),
		b.do(http.MethodGet, "/audit", nil),
	)
	assert.Equal(t, "application/yaml", responses[3].Header().Get("Content-Type"))
	assert.Contains(t, responses[3].Header().Get("Content-Disposition"), "attachment")
	assert.Contains(t, responses[3].Body.String(), "host: mail.example.com")

	for _, response := range responses {
		require.Equal(t, http.StatusOK, response.Code)

		for _, secret := range []string{mailPassword, "v1:", secretKey, "argon2id", testPassword} {
			assert.NotContains(t, response.Body.String(), secret)
		}
	}
}

func TestMailTest(t *testing.T) {
	t.Parallel()

	a := localApp(t)
	b := a.public()
	b.setUp(t)

	report := decode(t, b.do(http.MethodPost, "/settings/mail/test", object{}))
	assert.Equal(t, false, report["sent"])
	assert.NotEmpty(t, report["error"])

	a.mail.Connect(fmt.Errorf("%w: 550 no such user", domain.ErrMailFailed))
	report = decode(t, b.do(http.MethodPost, "/settings/mail/test", object{"to": "grace@example.com"}))
	assert.Contains(t, report["error"], "550")

	a.mail.Connect(nil)
	report = decode(t, b.do(http.MethodPost, "/settings/mail/test", object{}))
	assert.Equal(t, object{"sent": true, "to": testEmail}, report)
}

func TestImportThroughTheAPI(t *testing.T) {
	t.Parallel()

	a := localApp(t)
	b := a.public()
	b.setUp(t)

	response := b.do(http.MethodPost, "/settings/import", object{"yaml": "version: 1\npassword: x\n"})
	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.Contains(t, decode(t, response)["detail"], "password")

	file := b.do(http.MethodGet, "/settings/export", nil).Body.String()
	response = b.do(http.MethodPost, "/settings/import",
		object{"yaml": strings.Replace(file, "trusted_device_days: 30", "trusted_device_days: 3", 1)})
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, object{"applied": []any{"security"}, "mail_password_needed": false}, decode(t, response))

	me := decode(t, b.do(http.MethodGet, "/auth/me", nil))
	assert.InDelta(t, 3, me["security"].(object)["trusted_device_days"], 0)
}

func TestValidationDoesNotRepeatTheInput(t *testing.T) {
	t.Parallel()

	const secret = "a password in the wrong place"

	response := localApp(t).public().do(http.MethodPost, "/auth/login", object{"passwort": secret, "email": 1})
	assert.Equal(t, http.StatusUnprocessableEntity, response.Code)
	assert.NotContains(t, response.Body.String(), secret)
	assert.NotEmpty(t, decode(t, response)["errors"])
}

func TestSessionsAndDevicesOverTheAPI(t *testing.T) {
	t.Parallel()

	a := localApp(t)
	b := a.public()
	b.setUp(t)
	a.mail.Connect(nil)

	other := a.public()
	other.login(t)
	require.Equal(t, http.StatusNoContent,
		other.do(http.MethodPost, "/auth/verify-2fa", object{"code": a.mail.LastCode(), "remember_device": true}).Code)

	devices := decode(t, b.do(http.MethodGet, "/auth/devices", nil))["devices"].([]any)
	require.Len(t, devices, 1)
	device := devices[0].(object)["id"].(string)
	assert.Equal(t, http.StatusNoContent, b.do(http.MethodDelete, "/auth/devices/"+device, nil).Code)
	assert.Equal(t, http.StatusNotFound, b.do(http.MethodDelete, "/auth/devices/"+device, nil).Code)

	sessions := decode(t, b.do(http.MethodGet, "/auth/sessions", nil))["sessions"].([]any)
	require.Len(t, sessions, 2)

	var current string

	for _, session := range sessions {
		id := session.(object)["id"].(string)
		if session.(object)["current"] == true {
			current = id

			continue
		}

		assert.Equal(t, http.StatusNoContent, b.do(http.MethodDelete, "/auth/sessions/"+id, nil).Code)
	}

	assert.Equal(t, http.StatusUnauthorized, other.do(http.MethodGet, "/auth/me", nil).Code)

	require.Equal(t, http.StatusNoContent, b.do(http.MethodDelete, "/auth/sessions/"+current, nil).Code)
	assert.NotContains(t, b.cookies, "ark_session")
}

func TestPasswordAndRecoveryCodesOverTheAPI(t *testing.T) {
	t.Parallel()

	b := localApp(t).public()
	b.setUp(t)

	response := b.do(http.MethodPost, "/auth/recovery-codes/regenerate", object{"current_password": "wrong"})
	assert.Equal(t, http.StatusUnprocessableEntity, response.Code, "401 would mean signed out")

	response = b.do(http.MethodPost, "/auth/recovery-codes/regenerate", object{"current_password": testPassword})
	assert.Len(t, decode(t, response)["recovery_codes"], 10)

	response = b.do(http.MethodPost, "/auth/password",
		object{"current_password": testPassword, "new_password": "a new and longer password"})
	assert.Equal(t, http.StatusNoContent, response.Code, response.Body.String())
	assert.Equal(t, http.StatusOK, b.do(http.MethodGet, "/auth/me", nil).Code)

	page := decode(t, b.do(http.MethodGet, "/audit?limit=2", nil))
	assert.Len(t, page["entries"], 2)
	assert.Equal(t, "auth.password.changed", page["entries"].([]any)[0].(object)["action"])
	assert.Positive(t, page["next_before"])

	page = decode(t, b.do(http.MethodGet, fmt.Sprintf("/audit?before=%v", page["next_before"]), nil))
	assert.Len(t, page["entries"], 1)
	assert.Zero(t, page["next_before"])
}
