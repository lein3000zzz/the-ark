package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/pluginhost"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/memstore"
	"github.com/lein3000zzz/the-ark/pkg/pluginsdk/bundle"
)

const (
	exampleID    = "http-json"
	jsonToken    = "json-hunter2"
	jsonHostName = "cellar.lan"

	// What the environment of the server has, and that of a plugin must not.
	hostSecretKey   = "a secret key of the host that nobody else gets"
	hostDatabaseURL = "postgres://ark:host-hunter2@db.example.com/ark"
)

// TestMain is what a plugin begins as too, as it is this very program that is started again for it.
func TestMain(m *testing.M) {
	if pluginhost.IsLauncher() {
		os.Exit(pluginhost.Launch())
	}

	for name, value := range map[string]string{
		"ARK_SECRET_KEY": hostSecretKey, "ARK_DATABASE_URL": hostDatabaseURL, "ARK_UPDATER_TOKEN": "x", "ARK_GITHUB_TOKEN": "x",
	} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}

	os.Exit(m.Run())
}

// jsonBundle is the plugin in examples, built from its source once.
var jsonBundle = sync.OnceValues(func() ([]byte, error) {
	dir, err := os.MkdirTemp("", "ark-example-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	source, program := filepath.Join("..", "..", "examples", "plugins", "http-json"), filepath.Join(dir, "program")

	build := exec.CommandContext(context.Background(), "go", "build", "-o", program, "."+string(filepath.Separator))
	build.Dir, build.Env = source, append(os.Environ(), "CGO_ENABLED=0")

	if said, err := build.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, said)
	}

	binary, err := os.ReadFile(program)
	if err != nil {
		return nil, err
	}

	raw, err := os.ReadFile(filepath.Join(source, bundle.ManifestName))
	if err != nil {
		return nil, err
	}

	manifest, err := bundle.ReadManifest(raw)
	if err != nil {
		return nil, err
	}

	var packed bytes.Buffer
	err = bundle.Write(&packed, manifest, binary)

	return packed.Bytes(), err
})

// TestExternalPlugin installs the plugin in examples as an admin does, and uses all that it brings.
func TestExternalPlugin(t *testing.T) {
	t.Parallel()

	if runtime.GOOS != "linux" {
		t.Skip("plugins are locked in on Linux alone")
	}

	t.Run("in memory", func(t *testing.T) {
		t.Parallel()
		externalPluginEndToEnd(t, database{store: memstore.New(), pinger: alwaysUp{}})
	})
	t.Run("on Postgres", func(t *testing.T) {
		t.Parallel()

		db := emptyDatabase(t)
		externalPluginEndToEnd(t, database{store: db.Store(), pinger: db})
	})
}

func externalPluginEndToEnd(t *testing.T, db database) {
	t.Helper()

	w := newWorld(t, db)
	owner := w.browser()
	setUpAccount(t, w, owner)
	signInWithCode(t, w, owner)

	events := owner.listen(t)

	installJSON(t, w, owner)
	pid := runJSON(t, w, owner)
	events.wait(t, "plugins.changed")

	id := connectJSON(t, w, owner)
	showJSON(t, owner, id)
	token := shareJSON(t, w, owner, id)
	restartJSON(t, w, owner, pid, token)
	tamperWithJSON(t, w, owner)
	endJSON(t, w, owner, id)
}

// jsonAPI is what the plugin reads. It says no without the right token.
func jsonAPI(t *testing.T) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+jsonToken || r.Header.Get("X-Site") != "home" {
			w.WriteHeader(http.StatusUnauthorized)

			return
		}

		_, _ = io.WriteString(w, `{"system":{"host":"`+jsonHostName+`","load":[42.5,1],"healthy":true},"jobs":{"open":"7"}}`)
	}))
	t.Cleanup(server.Close)

	return server
}

const externalPath = "/plugins/external"

func installJSON(t *testing.T, w *world, owner *browser) {
	t.Helper()

	packed, err := jsonBundle()
	require.NoError(t, err)

	list := owner.get(200, externalPath)
	assert.Empty(t, list["plugins"])
	assert.Equal(t, true, list["host"].(object)["plugins_dir_configured"])
	assert.Equal(t, false, list["host"].(object)["signature_required"])
	require.Equal(t, true, list["host"].(object)["sandbox_available"], "this test is of no use without Landlock")

	status, _ := w.browser().upload(packed)
	assert.Equal(t, http.StatusUnauthorized, status)

	status, raw := owner.upload([]byte("not an archive"))
	assert.Equal(t, http.StatusUnprocessableEntity, status, raw)

	status, raw = owner.upload(packed)
	require.Equal(t, http.StatusCreated, status, raw)

	var plugin object
	require.NoError(t, json.Unmarshal([]byte(raw), &plugin))
	assert.Equal(t, "pending_approval", plugin["status"])
	assert.Equal(t, false, plugin["enabled"])
	assert.Equal(t, []any{"network:outbound", "network:private", "secrets:read", "embeds:public"}, plugin["requested_permissions"])
	assert.Empty(t, plugin["approved_permissions"])

	// It does nothing until somebody has said so.
	owner.get(404, "/plugins/"+exampleID)
	owner.send(422, http.MethodPost, externalPath+"/"+exampleID+"/enable", nil)
	owner.send(422, http.MethodPost, externalPath+"/"+exampleID+"/restart", nil)
	owner.send(422, http.MethodPost, externalPath+"/"+exampleID+"/approve", object{"permissions": []string{"actions:execute"}})
	partly := owner.send(200, http.MethodPost, externalPath+"/"+exampleID+"/approve", object{"permissions": []string{"network:outbound"}})
	assert.Equal(t, "pending_approval", partly["status"])
	owner.send(422, http.MethodPost, externalPath+"/"+exampleID+"/enable", nil)
	owner.send(404, http.MethodPost, externalPath+"/nobody/enable", nil)
	assert.Empty(t, programsIn(t, w.cfg.PluginsDir))

	approved := owner.send(200, http.MethodPost, externalPath+"/"+exampleID+"/approve", object{"permissions": plugin["requested_permissions"]})
	assert.Equal(t, "stopped", approved["status"])
}

func runJSON(t *testing.T, w *world, owner *browser) (pid int) {
	t.Helper()

	enabled := owner.send(200, http.MethodPost, externalPath+"/"+exampleID+"/enable", nil)
	assert.Equal(t, "running", enabled["status"])
	assert.Equal(t, true, enabled["enabled"])
	assert.Equal(t, true, enabled["sandboxed"])
	assert.NotNil(t, enabled["last_started_at"])

	manifest := owner.get(200, "/plugins/"+exampleID)
	assert.Equal(t, "external", manifest["source"])
	assert.Equal(t, "connector", manifest["category"])

	pids := programsIn(t, w.cfg.PluginsDir)
	require.Len(t, pids, 1)

	// It is a process of its own, and gets to know nothing of this one.
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pids[0]))
	require.NoError(t, err)

	var names []string

	for variable := range strings.SplitSeq(strings.TrimRight(string(raw), "\x00"), "\x00") {
		name, _, _ := strings.Cut(variable, "=")
		names = append(names, name)
	}

	assert.ElementsMatch(t, []string{
		"ARK_PLUGIN", "PATH", "TMPDIR", "PLUGIN_PROTOCOL_VERSIONS", "PLUGIN_CLIENT_CERT", "PLUGIN_UNIX_SOCKET_DIR",
	}, names)

	for _, secret := range []string{hostSecretKey, hostDatabaseURL, "host-hunter2", w.cfg.SecretKey.Reveal()} {
		assert.NotContains(t, string(raw), secret)
	}

	limits, err := os.ReadFile(fmt.Sprintf("/proc/%d/limits", pids[0]))
	require.NoError(t, err)
	assert.Regexp(t, `Max data size\s+268435456\s+268435456`, string(limits))
	assert.Regexp(t, `Max open files\s+256\s+256`, string(limits))
	assert.Regexp(t, `Max core file size\s+0\s+0`, string(limits))

	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pids[0]))
	require.NoError(t, err)
	assert.Regexp(t, `NoNewPrivs:\s+1`, string(status))

	return pids[0]
}

func jsonSettings(url string) object {
	return object{
		"kind": exampleID, "name": "Weather", "secret": object{"bearer_token": jsonToken},
		"config": object{
			"url": url + "/status", "headers": object{"X-Site": "home"},
			"fields": []object{
				{"key": "load", "label": "Load", "json_path": "system.load[0]", "unit": "%"},
				{"key": "host", "label": "Host", "json_path": "system.host"},
				{"key": "healthy", "label": "Healthy", "json_path": "system.healthy"},
				{"key": "jobs", "label": "Open jobs", "json_path": "jobs.open"},
			},
		},
	}
}

func connectJSON(t *testing.T, w *world, owner *browser) (id string) {
	t.Helper()

	settings := jsonSettings(jsonAPI(t).URL)

	// What the plugin says is wrong gets to whoever has entered it, without what that was.
	refused := owner.raw(422, http.MethodPost, "/connectors", object{
		"kind": exampleID, "name": "x", "secret": object{}, "config": object{"url": "https://x.example.com", "fields": []object{}, "bearer": jsonToken},
	})
	assert.Contains(t, refused, "bearer")
	assert.NotContains(t, refused, jsonToken)

	raw := owner.raw(201, http.MethodPost, "/connectors", settings)
	assert.NotContains(t, raw, jsonToken)

	var connector object
	require.NoError(t, json.Unmarshal([]byte(raw), &connector))
	id = connector["id"].(string)

	tested := owner.send(200, http.MethodPost, "/connectors/"+id+"/test", nil)
	assert.Contains(t, tested["message"], "with 4 of 4 values")

	// Nobody asks for this one: the scheduler hears of the connector by itself.
	w.eventually(t, "the plugin is polled", func() bool {
		snapshot, ok := owner.get(200, "/connectors/"+id)["snapshot"].(object)

		return ok && snapshot["status"] == "ok"
	})

	history := owner.raw(200, http.MethodGet, "/connectors/"+id+"/history?range=1h", nil)
	assert.Contains(t, history, `"load"`)
	assert.Contains(t, history, `"jobs"`)

	saved, err := w.db.store.Connectors(t.Context())
	require.NoError(t, err)

	signals, err := w.connectors.Signals(t.Context(), saved[0].ID)
	require.NoError(t, err)
	assert.Equal(t, []domain.Signal{
		{Key: "value.load", Label: "Load", Unit: "%", Kind: domain.SignalNumeric, Value: 42.5},
		{Key: "value.healthy", Label: "Healthy", Kind: domain.SignalState, Value: 1},
		{Key: "value.jobs", Label: "Open jobs", Kind: domain.SignalNumeric, Value: 7},
	}, signals)

	// A rule on one of them fires with the next poll.
	owner.send(201, http.MethodPost, "/alerts/rules", object{
		"name": "Busy", "severity": "warning", "rule_type": "threshold", "target_scope": "single", "source_kind": "connector", "source_id": id,
		"signal_key": "value.load", "config": object{"op": "gt", "fire_value": 40, "hold_seconds": 0, "min_samples": 1},
	})
	owner.send(200, http.MethodPost, "/connectors/"+id+"/poll", nil)
	assert.InDelta(t, 1, owner.get(200, "/alerts/incidents?status=firing")["firing_count"], 0)

	hits := owner.get(200, "/search?q=open+jobs")["results"].([]any)
	require.NotEmpty(t, hits)
	assert.Equal(t, "/plugins/http-json?connector="+id, hits[0].(object)["url"])

	return id
}

func showJSON(t *testing.T, owner *browser, id string) {
	t.Helper()

	page := owner.get(200, "/connectors/"+id+"/view")
	assert.Equal(t, exampleID, page["plugin"])
	assert.Equal(t, true, page["supported"])

	var types []any
	for _, block := range page["blocks"].([]any) {
		types = append(types, block.(object)["type"])
	}

	assert.Equal(t, []any{"stat_cards", "table", "facts"}, types)
	assert.Equal(t, object{"label": "Load", "value": "42.5%"}, page["blocks"].([]any)[0].(object)["stats"].([]any)[0])

	widget := owner.send(201, http.MethodPost, "/widgets",
		object{"kind": "http_json_values", "title": "Weather", "config": object{"connector_id": id}, "col_span": 2})
	shown := owner.get(200, "/connectors/"+id+"/view?widget_id="+widget["id"].(string))["blocks"].([]any)
	require.Len(t, shown, 1)
	assert.Equal(t, "stat_cards", shown[0].(object)["type"])
}

func shareJSON(t *testing.T, w *world, owner *browser, id string) (token string) {
	t.Helper()

	owner.send(422, http.MethodPost, "/embeds", object{
		"kind": "http_json_status", "title": "API", "source_id": id, "config": object{"fields": object{"only": "nothing"}},
	})

	embed := owner.send(201, http.MethodPost, "/embeds", object{"kind": "http_json_status", "title": "API", "source_id": id})
	token = embed["token"].(string)

	stranger := w.browser()
	raw := stranger.raw(200, http.MethodGet, "/public/embeds/"+token, nil)
	badge, contentType := stranger.badge(token)

	for _, private := range []string{jsonHostName, jsonToken, "127.0.0.1", "/status", "X-Site", "home", "Weather", id} {
		assert.NotContains(t, raw, private)
		assert.NotContains(t, badge, private)
	}

	assert.Contains(t, raw, "42.5")
	assert.Equal(t, "image/svg+xml", strings.Split(contentType, ";")[0])
	assert.Contains(t, badge, "<svg")
	assert.Contains(t, badge, ">42.5%<")

	return token
}

// restartJSON looks at what becomes of a plugin when it is started again, when it crashes, and when the
// whole server is replaced.
func restartJSON(t *testing.T, w *world, owner *browser, pid int, token string) {
	t.Helper()

	owner.send(200, http.MethodPost, externalPath+"/"+exampleID+"/restart", nil)

	pids := programsIn(t, w.cfg.PluginsDir)
	require.Len(t, pids, 1)
	assert.NotEqual(t, pid, pids[0])

	program, err := os.FindProcess(pids[0])
	require.NoError(t, err)
	require.NoError(t, program.Kill())

	w.eventually(t, "the plugin runs again after a crash", func() bool {
		now := programsIn(t, w.cfg.PluginsDir)

		return len(now) == 1 && now[0] != pids[0] && owner.get(200, externalPath)["plugins"].([]any)[0].(object)["status"] == "running"
	})

	w.start("1.0.1")
	w.eventually(t, "the plugin runs again with the next version", func() bool {
		status, _, _ := owner.do(http.MethodGet, "/api/v1/plugins/"+exampleID, nil)

		return status == http.StatusOK
	})
	assert.Len(t, programsIn(t, w.cfg.PluginsDir), 1)
	assert.Contains(t, w.browser().raw(200, http.MethodGet, "/public/embeds/"+token, nil), "42.5")
}

func tamperWithJSON(t *testing.T, w *world, owner *browser) {
	t.Helper()

	program := filepath.Join(w.cfg.PluginsDir, exampleID, "ark-plugin-http-json")
	was, err := os.ReadFile(program)
	require.NoError(t, err)

	// Not in place, as the program is running.
	replace := func(content []byte) {
		require.NoError(t, os.Remove(program))
		require.NoError(t, os.WriteFile(program, content, 0o750)) //nolint:gosec // G306: it is a program.
	}

	changed := bytes.Clone(was)
	changed[len(changed)/2] ^= 1
	replace(changed)

	failed := owner.raw(424, http.MethodPost, externalPath+"/"+exampleID+"/restart", nil)
	assert.Contains(t, failed, "SHA-256")
	assert.Empty(t, programsIn(t, w.cfg.PluginsDir))

	plugin := owner.get(200, externalPath)["plugins"].([]any)[0].(object)
	assert.Equal(t, "checksum_mismatch", plugin["status"])
	assert.Contains(t, plugin["last_error"], "SHA-256")
	owner.get(404, "/plugins/"+exampleID)

	// Off and on again makes nothing better.
	owner.send(200, http.MethodPost, externalPath+"/"+exampleID+"/disable", nil)
	owner.send(424, http.MethodPost, externalPath+"/"+exampleID+"/enable", nil)

	plugin = owner.get(200, externalPath)["plugins"].([]any)[0].(object)
	assert.Equal(t, "checksum_mismatch", plugin["status"])
	assert.Equal(t, false, plugin["enabled"])

	scanned := owner.send(200, http.MethodPost, externalPath+"/scan", nil)
	assert.Len(t, scanned["problems"], 1)

	replace(was)
	assert.Equal(t, "running", owner.send(200, http.MethodPost, externalPath+"/"+exampleID+"/enable", nil)["status"])
}

func endJSON(t *testing.T, w *world, owner *browser, id string) {
	t.Helper()

	owner.send(200, http.MethodPost, externalPath+"/"+exampleID+"/disable", nil)
	assert.Empty(t, programsIn(t, w.cfg.PluginsDir), "nothing is left of it")
	owner.get(404, "/plugins/"+exampleID)
	assert.Equal(t, "Weather", owner.get(200, "/connectors/"+id)["connector"].(object)["name"], "what was made with it stays")

	owner.send(200, http.MethodPost, externalPath+"/"+exampleID+"/enable", nil)
	require.Len(t, programsIn(t, w.cfg.PluginsDir), 1)

	// The end of the server is that of its plugins.
	w.stop()
	assert.Empty(t, programsIn(t, w.cfg.PluginsDir))
	w.stop = func() {}
	w.start("1.0.2")
	w.eventually(t, "the plugin runs again", func() bool { return len(programsIn(t, w.cfg.PluginsDir)) == 1 })

	owner.send(204, http.MethodDelete, externalPath+"/"+exampleID, nil)
	owner.send(404, http.MethodDelete, externalPath+"/"+exampleID, nil)
	assert.Empty(t, programsIn(t, w.cfg.PluginsDir))
	assert.Empty(t, owner.get(200, externalPath)["plugins"])

	left, err := os.ReadDir(w.cfg.PluginsDir)
	require.NoError(t, err)
	assert.Empty(t, left)

	log := owner.raw(200, http.MethodGet, "/audit?limit=200", nil)
	assert.NotContains(t, log, jsonToken)

	for _, action := range []string{"installed", "approved", "enabled", "disabled", "restarted", "scanned", "uninstalled"} {
		assert.Contains(t, log, `"plugins.`+action+`"`)
	}
}

// programsIn lists the processes whose program is below a directory.
func programsIn(t *testing.T, dir string) []int {
	t.Helper()

	dir, err := filepath.EvalSymlinks(dir)
	require.NoError(t, err)

	links, err := filepath.Glob("/proc/[0-9]*/exe")
	require.NoError(t, err)

	var pids []int

	for _, link := range links {
		// Those that are gone by now, or belong to others, are none of them.
		program, err := os.Readlink(link)
		if err != nil || !strings.HasPrefix(program, dir+string(filepath.Separator)) {
			continue
		}

		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(link)))
		require.NoError(t, err)

		pids = append(pids, pid)
	}

	return pids
}

func (b *browser) upload(bundle []byte) (status int, raw string) {
	b.t.Helper()

	request, err := http.NewRequestWithContext(b.t.Context(), http.MethodPost, b.base+"/api/v1"+externalPath+"/install", bytes.NewReader(bundle))
	require.NoError(b.t, err)
	request.Header.Set("Content-Type", "application/gzip")

	response, err := b.client.Do(request)
	require.NoError(b.t, err)

	defer func() { _ = response.Body.Close() }()

	content, err := io.ReadAll(response.Body)
	require.NoError(b.t, err)

	return response.StatusCode, string(content)
}

// heard is the names of the events that came over a stream.
type heard struct {
	mu    sync.Mutex
	names []string
}

func (b *browser) listen(t *testing.T) *heard {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base+"/api/v1/events", http.NoBody)
	require.NoError(t, err)

	// Without the time limit of the others, as this one goes on.
	response, err := (&http.Client{Jar: b.client.Jar}).Do(request) //nolint:bodyclose // It is closed once it has ended.
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, response.StatusCode)

	events := &heard{}

	go func() {
		defer func() { _ = response.Body.Close() }()

		lines := bufio.NewScanner(response.Body)
		for lines.Scan() {
			if name, ok := strings.CutPrefix(lines.Text(), "event: "); ok {
				events.mu.Lock()
				events.names = append(events.names, name)
				events.mu.Unlock()
			}
		}

		if err := lines.Err(); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Logf("the stream has ended: %v", err)
		}
	}()

	return events
}

func (h *heard) wait(t *testing.T, name string) {
	t.Helper()

	require.Eventually(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()

		for _, other := range h.names {
			if other == name {
				return true
			}
		}

		return false
	}, patience, 20*time.Millisecond, "there is no %s", name)
}
