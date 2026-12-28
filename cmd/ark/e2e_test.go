package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/lein3000zzz/the-watchers/pkg/observability"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres"
	"github.com/lein3000zzz/the-ark/internal/buildinfo"
	"github.com/lein3000zzz/the-ark/internal/config"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/telemetry"
	"github.com/lein3000zzz/the-ark/internal/memstore"
	"github.com/lein3000zzz/the-ark/internal/obs"
	"github.com/lein3000zzz/the-ark/internal/updater"
	"github.com/lein3000zzz/the-ark/internal/updatertest"
)

const (
	e2eEmail         = "ada@example.com"
	e2ePassword      = "correct horse battery"
	e2eGrafanaToken  = "glsa_hunter2"
	e2eUpdaterToken  = "0123456789abcdef0123456789abcdef"
	e2eHookSecret    = "hook-hunter2"
	e2eAlert         = "Disk of nas-01 is full"
	e2eReleasePrefix = "https://github.com/ada/ark/releases/tag/"

	patience = 20 * time.Second
)

type object = map[string]any

// TestEndToEnd goes through everything an admin does, from the first visit to an update that is
// rolled back. It is the server as it runs, put together by newApplication, with others in place
// of what it talks to: a mail server, a Grafana, GitHub, and the docker command of the updater.
func TestEndToEnd(t *testing.T) {
	t.Parallel()

	t.Run("in memory", func(t *testing.T) {
		t.Parallel()
		endToEnd(t, database{store: memstore.New(), pinger: alwaysUp{}})
	})
	t.Run("on Postgres", func(t *testing.T) {
		t.Parallel()

		db := emptyDatabase(t)
		endToEnd(t, database{store: db.Store(), pinger: db})
	})
}

func endToEnd(t *testing.T, db database) {
	t.Helper()

	w := newWorld(t, db)
	owner := w.browser()

	setUpAccount(t, w, owner)
	signInWithCode(t, w, owner)
	bookmark := watchBookmark(t, w, owner)
	alertAbout(t, w, owner, bookmark)
	connector := connectGrafana(t, w, owner)
	shareEmbeds(t, w, owner, bookmark, connector)
	updateAndRollBack(t, w, owner)
	readAuditLog(t, owner)
}

func setUpAccount(t *testing.T, w *world, owner *browser) {
	t.Helper()

	assert.Equal(t, true, owner.get(200, "/meta")["setup_required"])
	owner.get(401, "/auth/me")

	created := owner.send(200, http.MethodPost, "/auth/setup",
		object{"email": e2eEmail, "display_name": "Ada", "password": e2ePassword})
	assert.Len(t, created["recovery_codes"], 10)
	assert.Equal(t, false, owner.get(200, "/meta")["setup_required"])

	host, port, err := net.SplitHostPort(w.smtp.addr)
	require.NoError(t, err)

	owner.send(200, http.MethodPut, "/settings/mail", object{
		"host": host, "port": json.Number(port), "security": "none", "from_address": "ark@example.com", "from_name": "The Ark",
	})

	report := owner.send(200, http.MethodPost, "/settings/mail/test", object{})
	assert.Equal(t, object{"sent": true, "to": e2eEmail}, report)
	assert.Contains(t, w.smtp.last(t).text, "The mail settings of The Ark work")

	owner.send(204, http.MethodPost, "/auth/logout", nil)
	owner.get(401, "/auth/me")
}

func signInWithCode(t *testing.T, w *world, owner *browser) {
	t.Helper()

	credentials := object{"email": e2eEmail, "password": e2ePassword}

	owner.send(401, http.MethodPost, "/auth/login", object{"email": e2eEmail, "password": "a wrong password"})
	report := owner.send(200, http.MethodPost, "/auth/login", credentials)
	assert.Equal(t, "mfa_required", report["status"])
	assert.Equal(t, true, report["mail_sent"])
	owner.get(401, "/auth/me")

	code := regexp.MustCompile(`(?m)^\d{6}\s*$`).FindString(w.smtp.last(t).text)
	owner.send(204, http.MethodPost, "/auth/verify-2fa", object{"code": strings.TrimSpace(code)})
	assert.Equal(t, e2eEmail, owner.get(200, "/auth/me")["user"].(object)["email"])
}

func watchBookmark(t *testing.T, w *world, owner *browser) (id string) {
	t.Helper()

	bookmark := owner.send(201, http.MethodPost, "/bookmarks", object{
		"title": "Films", "group_name": "Media", "url": w.service.URL, "probe": object{"type": "http", "interval_sec": 10},
	})
	id = bookmark["id"].(string)

	// Nobody asks for this one: the scheduler hears of the bookmark by itself.
	w.eventually(t, "the bookmark is probed", func() bool {
		last, ok := owner.get(200, "/bookmarks")["bookmarks"].([]any)[0].(object)["last"].(object)

		return ok && last["status"] == "ok"
	})

	w.serviceDown.Store(true)

	owner.send(200, http.MethodPost, "/bookmarks/"+id+"/probe", nil)

	last := owner.get(200, "/bookmarks")["bookmarks"].([]any)[0].(object)["last"].(object)
	assert.Equal(t, "error", last["status"])

	w.serviceDown.Store(false)
	owner.send(200, http.MethodPost, "/bookmarks/"+id+"/probe", nil)

	return id
}

// alertAbout has a service fail and come back, and looks at what somebody else hears of it.
func alertAbout(t *testing.T, w *world, owner *browser, bookmark string) {
	t.Helper()

	channel := owner.send(201, http.MethodPost, "/alerts/channels", object{
		"kind": "webhook", "name": "Elsewhere", "secret": object{"url": w.hook.URL + "/" + e2eHookSecret, "signing_secret": e2eHookSecret},
	})
	assert.Equal(t, true, owner.send(200, http.MethodPost, "/alerts/channels/"+channel["id"].(string)+"/test", nil)["ok"])
	assert.Equal(t, "test", w.hooked(t, 1)["event"])

	rule := owner.send(201, http.MethodPost, "/alerts/rules", object{
		"name": "Down", "severity": "critical", "rule_type": "status", "target_scope": "all_kind", "source_kind": "bookmark",
		"config": object{"hold_seconds": 0, "min_samples": 1},
	})

	w.serviceDown.Store(true)
	owner.send(200, http.MethodPost, "/bookmarks/"+bookmark+"/probe", nil)

	fired := w.hooked(t, 2)
	assert.Equal(t, "fire", fired["event"])
	assert.Equal(t, "Films is down", fired["summary"])

	incidents := owner.get(200, "/alerts/incidents?status=firing")
	assert.InDelta(t, 1, incidents["firing_count"], 0)
	assert.Equal(t, incidents["incidents"].([]any)[0].(object)["id"], fired["incident_id"])

	w.serviceDown.Store(false)
	owner.send(200, http.MethodPost, "/bookmarks/"+bookmark+"/probe", nil)

	over := w.hooked(t, 3)
	assert.Equal(t, "resolve", over["event"])
	assert.Equal(t, fired["incident_id"], over["incident_id"])
	assert.NotNil(t, over["resolved_at"])

	preview := owner.send(200, http.MethodPost, "/alerts/rules/preview", object{
		"name": "Down", "severity": "critical", "rule_type": "status", "target_scope": "single", "source_kind": "bookmark", "source_id": bookmark,
		"config": object{"hold_seconds": 0, "min_samples": 1},
	})
	// It was down once before there was a rule.
	assert.InDelta(t, 2, preview["fire_count"], 0)

	for _, path := range []string{"/alerts/channels", "/settings/export", "/audit?limit=200"} {
		assert.NotContains(t, owner.raw(200, http.MethodGet, path, nil), e2eHookSecret)
	}

	owner.send(204, http.MethodDelete, "/alerts/rules/"+rule["id"].(string), nil)
	assert.Len(t, owner.get(200, "/alerts/incidents")["incidents"], 1, "what happened outlives the rule")
}

// hooked waits for a number of messages to the webhook, and returns the last after a look at what it was
// signed with.
func (w *world) hooked(t *testing.T, number int) object {
	t.Helper()

	var last hookCall

	w.eventually(t, "the webhook is called", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()

		if len(w.hooks) >= number {
			last = w.hooks[number-1]
		}

		return len(w.hooks) >= number
	})

	mac := hmac.New(sha256.New, []byte(e2eHookSecret))
	mac.Write(last.body)
	assert.Equal(t, "sha256="+hex.EncodeToString(mac.Sum(nil)), last.signature)

	var message object
	require.NoError(t, json.Unmarshal(last.body, &message))

	return message
}

type hookCall struct {
	signature string
	body      []byte
}

func (w *world) serveHook(_ http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)

	w.mu.Lock()
	defer w.mu.Unlock()

	w.hooks = append(w.hooks, hookCall{signature: r.Header.Get("X-Ark-Signature-256"), body: body})
}

func connectGrafana(t *testing.T, w *world, owner *browser) (id string) {
	t.Helper()

	connector := owner.send(201, http.MethodPost, "/connectors", object{
		"kind": "grafana", "name": "Home", "config": object{"base_url": w.grafana.URL},
		"secret": object{"service_account_token": e2eGrafanaToken},
	})
	assert.Equal(t, true, connector["has_secret"])
	id = connector["id"].(string)

	w.eventually(t, "Grafana is read", func() bool {
		raw := owner.raw(200, http.MethodGet, "/connectors/"+id, nil)
		assert.NotContains(t, raw, e2eGrafanaToken)

		return strings.Contains(raw, e2eAlert)
	})

	hits := owner.get(200, "/search?q=films")["results"].([]any)
	assert.Equal(t, "Films", hits[0].(object)["title"])

	return id
}

func shareEmbeds(t *testing.T, w *world, owner *browser, bookmark, connector string) {
	t.Helper()

	status := owner.send(201, http.MethodPost, "/embeds",
		object{"kind": "bookmark_status", "title": "Films", "source_id": bookmark})
	alerts := owner.send(201, http.MethodPost, "/embeds",
		object{"kind": "grafana_alerts", "title": "Alerts", "source_id": connector})

	stranger := w.browser()
	stranger.get(401, "/bookmarks")

	raw := stranger.raw(200, http.MethodGet, "/public/embeds/"+status["token"].(string), nil)
	assert.Contains(t, raw, "Films")
	assert.NotContains(t, raw, w.service.URL, "where it leads is not public")

	raw = stranger.raw(200, http.MethodGet, "/public/embeds/"+alerts["token"].(string), nil)
	assert.Contains(t, raw, `"firing":1`)
	assert.NotContains(t, raw, "nas-01", "what fires is not public")
	assert.NotContains(t, raw, w.grafana.URL)

	badge, contentType := stranger.badge(status["token"].(string))
	assert.Equal(t, "image/svg+xml", strings.Split(contentType, ";")[0])
	assert.Contains(t, badge, "<svg")
	assert.Contains(t, badge, "Films")

	owner.send(200, http.MethodPost, "/embeds/"+status["id"].(string)+"/rotate", nil)
	stranger.get(404, "/public/embeds/"+status["token"].(string))
}

func updateAndRollBack(t *testing.T, w *world, owner *browser) {
	t.Helper()

	status := owner.get(200, "/updates/status")
	assert.Equal(t, "1.0.0", status["current_version"])
	assert.Equal(t, false, status["update_available"])
	assert.Equal(t, true, status["updater_configured"])
	assert.Equal(t, true, status["updater_reachable"])

	// A release comes out.
	w.publish("v1.1.0")

	status = owner.send(200, http.MethodPost, "/updates/check", nil)
	assert.Equal(t, true, status["update_available"])
	assert.Equal(t, "1.1.0", status["latest"].(object)["version"])

	announcement := w.smtp.wait(t, "The Ark 1.1.0 is available")
	assert.Equal(t, e2eEmail, announcement.to)
	assert.Contains(t, announcement.text, e2eReleasePrefix+"v1.1.0")
	assert.Contains(t, announcement.html, e2eReleasePrefix+"v1.1.0")

	w.browser().send(401, http.MethodPost, "/updates/apply", object{"version": "1.1.0"})
	owner.send(422, http.MethodPost, "/updates/apply", object{"version": "1.0.9"})
	assert.Empty(t, w.stack.Commands())

	// It is installed, which replaces the API.
	job := owner.send(202, http.MethodPost, "/updates/apply", object{"version": "1.1.0"})
	assert.Equal(t, "running", job["status"])

	status = w.finished(t, owner, "1.1.0")
	assert.Equal(t, "succeeded", status["job"].(object)["status"])
	assert.Equal(t, "1.0.0", status["job"].(object)["previous_version"])
	assert.Equal(t, "1.1.0", status["current_version"])
	assert.Equal(t, false, status["update_available"])
	assert.Equal(t, "1.1.0", owner.get(200, "/meta")["version"])
	assert.Contains(t, w.stack.Env(t), "ARK_VERSION=1.1.0\n")
	assert.Contains(t, w.smtp.wait(t, "The Ark was updated to 1.1.0").text, "Before: 1.0.0")

	// The next one does not work.
	w.publish("v1.2.0")
	w.stack.Break("1.2.0", "health")
	owner.send(200, http.MethodPost, "/updates/check", nil)
	w.smtp.wait(t, "The Ark 1.2.0 is available")
	owner.send(202, http.MethodPost, "/updates/apply", object{"version": "1.2.0"})

	status = w.finished(t, owner, "1.2.0")
	assert.Equal(t, "rolled_back", status["job"].(object)["status"])
	assert.Contains(t, status["job"].(object)["message"], "1.2.0 did not work, so 1.1.0 runs again")
	assert.Equal(t, "1.1.0", status["current_version"])
	assert.Equal(t, true, status["update_available"])
	assert.Contains(t, w.stack.Env(t), "ARK_VERSION=1.1.0\n")
	assert.Equal(t, "1.1.0", w.stack.Versions()["web"])
	assert.Contains(t, w.smtp.wait(t, "The update to 1.2.0 was rolled back").text, "Running now: 1.1.0")

	// Another look and another start say nothing twice.
	owner.send(200, http.MethodPost, "/updates/check", nil)
	w.start("1.1.0")
	owner.get(200, "/updates/status")

	subjects := map[string]int{}
	for _, message := range w.smtp.messages() {
		subjects[message.subject]++
	}

	for _, subject := range []string{
		"The Ark 1.1.0 is available", "The Ark was updated to 1.1.0", "The Ark 1.2.0 is available", "The update to 1.2.0 was rolled back",
	} {
		assert.Equal(t, 1, subjects[subject], subject)
	}
}

func readAuditLog(t *testing.T, owner *browser) {
	t.Helper()

	var actions []string
	for _, entry := range owner.get(200, "/audit?limit=200")["entries"].([]any) {
		actions = append(actions, entry.(object)["action"].(string))
	}

	assert.Subset(t, actions, []string{
		"auth.setup", "settings.mail.updated", "settings.mail.tested", "auth.logout", "auth.login.failed", "auth.login.2fa",
		"bookmark.created", "connector.created", "alert.channel.created", "alert.rule.created", "alert.rule.deleted", "embed.create", "embed.rotate", "system.update.start", "system.update.finish",
	})
}

type alwaysUp struct{}

func (alwaysUp) Ping(context.Context) error { return nil }

// emptyDatabase makes a database of its own for the test.
func emptyDatabase(t *testing.T) *postgres.DB {
	t.Helper()

	server := os.Getenv("ARK_TEST_DATABASE_URL")
	if server == "" {
		t.Skip("ARK_TEST_DATABASE_URL is not set")
	}

	name := "e2e_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	admin := func(ctx context.Context, statement string) {
		conn, err := pgx.Connect(ctx, server)
		require.NoError(t, err)

		defer func() { _ = conn.Close(ctx) }()

		_, err = conn.Exec(ctx, statement)
		require.NoError(t, err)
	}

	admin(t.Context(), "CREATE DATABASE "+name)
	t.Cleanup(func() { admin(context.WithoutCancel(t.Context()), "DROP DATABASE "+name+" WITH (FORCE)") })

	address, err := url.Parse(server)
	require.NoError(t, err)

	address.Path = "/" + name

	db, err := postgres.Connect(t.Context(), address.String())
	require.NoError(t, err)
	t.Cleanup(db.Close)

	_, err = db.Migrate(t.Context())
	require.NoError(t, err)

	return db
}

// world is an installation and everything around it.
type world struct {
	t       *testing.T
	db      database
	cfg     config.Config
	ark     *httptest.Server
	smtp    *mailServer
	grafana *httptest.Server
	stack   *updatertest.Stack

	service     *httptest.Server
	serviceDown atomic.Bool

	// hook is where alerts go.
	hook *httptest.Server

	mu    sync.Mutex
	tags  []string
	hooks []hookCall
	api   http.Handler // nil while it is being replaced
	// plugins are those of the API that runs now.
	plugins    *ports.PluginRegistry
	connectors *telemetry.Connectors
	stop       func()
}

func newWorld(t *testing.T, db database) *world {
	t.Helper()

	w := &world{t: t, db: db, smtp: newMailServer(t), stack: updatertest.New(t, "1.0.0"), stop: func() {}}
	listen := func(handler http.HandlerFunc) *httptest.Server {
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)

		return server
	}

	w.service = listen(func(rw http.ResponseWriter, _ *http.Request) {
		if w.serviceDown.Load() {
			rw.WriteHeader(http.StatusInternalServerError)
		}
	})
	w.grafana = listen(serveGrafana)
	w.hook = listen(w.serveHook)
	releases := listen(w.serveReleases)

	sidecar, err := updater.NewServer(updater.ServerOptions{
		Token: e2eUpdaterToken, Launcher: w.stack.Docker(), State: updater.NewState(w.stack.StateDir), Log: logging.Noop(),
	})
	require.NoError(t, err)

	updaterServer := listen(sidecar.Handler().ServeHTTP)

	settings := map[string]string{
		"ARK_DATABASE_URL": "postgres://unused/unused", "ARK_SECRET_KEY": "0123456789abcdef0123456789abcdef",
		"ARK_GITHUB_REPO": "ada/ark", "ARK_GITHUB_API_URL": releases.URL,
		"ARK_UPDATER_URL": updaterServer.URL, "ARK_UPDATER_TOKEN": e2eUpdaterToken,
		"ARK_PLUGINS_DIR": t.TempDir(),
	}

	w.cfg, err = config.Load(func(name string) string { return settings[name] })
	require.NoError(t, err)

	w.cfg.AlertGroupWindow = 100 * time.Millisecond

	// What stands in front of the API stays while the API is replaced.
	w.ark = listen(func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		api := w.api
		w.mu.Unlock()

		if api == nil {
			rw.WriteHeader(http.StatusBadGateway)

			return
		}

		api.ServeHTTP(rw, r)
	})

	w.start("1.0.0")
	w.stack.OnStart(w.start)
	t.Cleanup(func() {
		w.stack.Wait()
		w.stop()
	})

	return w
}

// start replaces the API with one of another version, as an update does.
func (w *world) start(version string) {
	w.mu.Lock()
	w.api = nil
	w.mu.Unlock()

	w.stop()

	util := observability.NoopUtility()
	app, err := newApplication(w.t.Context(), w.cfg, buildinfo.Info{Version: version}, w.db, &obs.Stack{
		Utility: util, Logger: util.Logger, Metrics: util.MetricsManager, Tracer: util.TracerManager,
	})
	if err != nil {
		// Not the test's own goroutine, when an update starts it.
		w.t.Errorf("start %s: %v", version, err)

		return
	}

	w.stop = app.poll(context.WithoutCancel(w.t.Context()))

	w.mu.Lock()
	w.api, w.plugins, w.connectors = app.api, app.plugins, app.connectors
	w.mu.Unlock()
}

func (w *world) publish(tag string) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.tags = append([]string{tag}, w.tags...)
}

func (w *world) serveReleases(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if r.URL.Path != "/repos/ada/ark/releases" {
		rw.WriteHeader(http.StatusNotFound)

		return
	}

	entries := []object{{"tag_name": "v9.0.0-rc.1", "prerelease": true}, {"tag_name": "v8.0.0", "draft": true}}
	for _, tag := range w.tags {
		entries = append(entries, object{
			"tag_name": tag, "name": tag, "body": "* things", "html_url": e2eReleasePrefix + tag, "published_at": "2026-05-06T07:08:09Z",
		})
	}

	_ = json.NewEncoder(rw).Encode(entries)
}

func serveGrafana(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/health" {
		_, _ = io.WriteString(w, `{"database":"ok","version":"12.1.0"}`)

		return
	}

	if r.Header.Get("Authorization") != "Bearer "+e2eGrafanaToken {
		w.WriteHeader(http.StatusUnauthorized)

		return
	}

	answer, ok := map[string]string{
		"/api/org": `{"id":1,"name":"Main Org."}`, "/api/search": `[]`, "/api/datasources": `[]`,
		"/api/prometheus/grafana/api/v1/rules": `{"status":"success","data":{"groups":[{"name":"g","file":"f","rules":[{
			"uid":"r1","type":"alerting","name":"` + e2eAlert + `","state":"firing","health":"ok",
			"alerts":[{"state":"Alerting","activeAt":"2026-01-01T00:00:00Z","labels":{"alertname":"x"},"annotations":{}}]}]}]}}`,
	}[r.URL.Path]
	if !ok {
		w.WriteHeader(http.StatusNotFound)

		return
	}

	_, _ = io.WriteString(w, answer)
}

func (w *world) eventually(t *testing.T, what string, done func() bool) {
	t.Helper()

	for end := time.Now().Add(patience); !done(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not in time: %s", what)
		}
	}
}

// finished waits for the end of an update as the settings page does, through an API that is
// away in between.
func (w *world) finished(t *testing.T, owner *browser, version string) (status object) {
	t.Helper()

	w.eventually(t, "the update to "+version+" ends", func() bool {
		code, _, raw := owner.do(http.MethodGet, "/api/v1/updates/status", nil)
		if code == http.StatusBadGateway {
			return false
		}

		status = object{}
		require.Equal(t, http.StatusOK, code, raw)
		require.NoError(t, json.Unmarshal([]byte(raw), &status))

		job := status["job"].(object)

		return job["target_version"] == version && job["status"] != "running"
	})
	w.stack.Wait()

	return status
}

// browser keeps cookies, as a browser does.
type browser struct {
	t      *testing.T
	base   string
	client *http.Client
}

func (w *world) browser() *browser {
	jar, err := cookiejar.New(nil)
	require.NoError(w.t, err)

	return &browser{t: w.t, base: w.ark.URL, client: &http.Client{Jar: jar, Timeout: patience}}
}

func (b *browser) do(method, path string, body any) (status int, header http.Header, raw string) {
	b.t.Helper()

	var reader io.Reader = http.NoBody

	if body != nil {
		encoded, err := json.Marshal(body)
		require.NoError(b.t, err)

		reader = bytes.NewReader(encoded)
	}

	request, err := http.NewRequestWithContext(b.t.Context(), method, b.base+path, reader)
	require.NoError(b.t, err)

	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := b.client.Do(request)
	require.NoError(b.t, err)

	defer func() { _ = response.Body.Close() }()

	content, err := io.ReadAll(response.Body)
	require.NoError(b.t, err)

	return response.StatusCode, response.Header, string(content)
}

func (b *browser) raw(want int, method, path string, body any) string {
	b.t.Helper()

	status, _, raw := b.do(method, "/api/v1"+path, body)
	require.Equal(b.t, want, status, "%s %s: %s", method, path, raw)

	return raw
}

func (b *browser) send(want int, method, path string, body any) object {
	b.t.Helper()

	raw := b.raw(want, method, path, body)
	if raw == "" {
		return nil
	}

	var out object
	require.NoError(b.t, json.Unmarshal([]byte(raw), &out), raw)

	return out
}

func (b *browser) get(want int, path string) object {
	b.t.Helper()

	return b.send(want, http.MethodGet, path, nil)
}

func (b *browser) badge(token string) (svg, contentType string) {
	b.t.Helper()

	status, header, raw := b.do(http.MethodGet, "/badge/"+token+".svg", nil)
	require.Equal(b.t, http.StatusOK, status)

	return raw, header.Get("Content-Type")
}

type message struct{ to, subject, text, html string }

// mailServer is an SMTP server that takes every message.
type mailServer struct {
	addr string

	mu       sync.Mutex
	received []message
}

func newMailServer(t *testing.T) *mailServer {
	t.Helper()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	server := &mailServer{addr: listener.Addr().String()}

	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}

			go server.serve(conn)
		}
	}()

	return server
}

func (m *mailServer) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(patience))
	lines := bufio.NewReader(conn)
	say := func(line string) { _, _ = io.WriteString(conn, line+"\r\n") }

	say("220 mail.example.com")

	for {
		line, err := lines.ReadString('\n')
		if err != nil {
			return
		}

		switch command := strings.ToUpper(strings.TrimSpace(line)); command {
		case "DATA":
			say("354 go on")

			var content strings.Builder

			for {
				line, err := lines.ReadString('\n')
				if err != nil {
					return
				}

				if line == ".\r\n" {
					break
				}

				content.WriteString(strings.TrimPrefix(line, "."))
			}

			m.keep(content.String())
			say("250 kept")
		case "QUIT":
			say("221 bye")

			return
		default:
			say("250 mail.example.com")
		}
	}
}

func (m *mailServer) keep(raw string) {
	parsed, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return
	}

	subject, _ := new(mime.WordDecoder).DecodeHeader(parsed.Header.Get("Subject"))
	received := message{subject: subject}

	if to, err := parsed.Header.AddressList("To"); err == nil {
		received.to = to[0].Address
	}

	_, params, _ := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	parts := multipart.NewReader(parsed.Body, params["boundary"])

	for {
		part, err := parts.NextPart()
		if err != nil {
			break
		}

		content, _ := io.ReadAll(part)
		if strings.HasPrefix(part.Header.Get("Content-Type"), "text/html") {
			received.html = string(content)
		} else {
			received.text = string(content)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.received = append(m.received, received)
}

func (m *mailServer) messages() []message {
	m.mu.Lock()
	defer m.mu.Unlock()

	return append([]message(nil), m.received...)
}

func (m *mailServer) last(t *testing.T) message {
	t.Helper()

	received := m.messages()
	require.NotEmpty(t, received)

	return received[len(received)-1]
}

// wait returns the message with a subject, once it is there.
func (m *mailServer) wait(t *testing.T, subject string) message {
	t.Helper()

	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		for _, received := range m.messages() {
			if received.subject == subject {
				return received
			}
		}
	}

	t.Fatalf("there was no mail %q", subject)

	return message{}
}
