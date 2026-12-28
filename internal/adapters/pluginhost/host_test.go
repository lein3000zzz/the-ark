package pluginhost_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/pluginhost"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

type object = map[string]any

const hunter = "probe-hunter2"

// program is the probe in testdata.
var program []byte

func TestMain(m *testing.M) {
	if pluginhost.IsLauncher() {
		os.Exit(pluginhost.Launch())
	}

	os.Exit(func() int {
		dir, err := os.MkdirTemp("", "ark-probe-")
		if err != nil {
			panic(err)
		}
		defer func() { _ = os.RemoveAll(dir) }()

		path := filepath.Join(dir, "probe")

		build := exec.CommandContext(context.Background(), "go", "build", "-o", path, "./testdata/probe")
		build.Env = append(os.Environ(), "CGO_ENABLED=0")

		if said, err := build.CombinedOutput(); err != nil {
			panic(fmt.Sprintf("%v: %s", err, said))
		}

		if program, err = os.ReadFile(path); err != nil {
			panic(err)
		}

		if err := os.Setenv("ARK_SECRET_KEY", hunter); err != nil {
			panic(err)
		}

		return m.Run()
	}())
}

// home is a host, and the directory that it looks into.
type home struct {
	*pluginhost.Host

	dir string
}

func newHome(t *testing.T, change ...func(*pluginhost.Options)) home {
	t.Helper()

	if runtime.GOOS != "linux" {
		t.Skip("plugins are locked in on Linux alone")
	}

	opts := pluginhost.Options{Dir: t.TempDir(), Log: logging.Noop()}
	for _, apply := range change {
		apply(&opts)
	}

	host, err := pluginhost.New(t.Context(), opts)
	require.NoError(t, err)
	require.True(t, host.Info().Sandbox, "these tests are of no use without Landlock")

	return home{host, opts.Dir}
}

// put installs the probe, which says of itself what is in manifest.
func (h home) put(t *testing.T, manifest object, permissions ...domain.PluginPermission) domain.InstalledPlugin {
	t.Helper()

	dir := filepath.Join(h.dir, "probe")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "probe"), program, 0o700)) //nolint:gosec // G306: it is a program.

	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600))

	digest := sha256.Sum256(program)

	return domain.InstalledPlugin{
		ID: "probe", Name: "Probe", Version: "1.0.0", Category: domain.PluginConnector, BinaryPath: "probe/probe", SHA256: hex.EncodeToString(digest[:]),
		Requested: permissions, Approved: permissions,
	}
}

func (h home) start(t *testing.T, plugin domain.InstalledPlugin) ports.PluginRuntime {
	t.Helper()

	runtime, err := h.Start(t.Context(), plugin, func() {})
	require.NoError(t, err)
	t.Cleanup(runtime.Stop)

	return runtime
}

func (h home) refuses(t *testing.T, plugin domain.InstalledPlugin, status domain.ExternalStatus, says string) {
	t.Helper()

	runtime, err := h.Start(t.Context(), plugin, func() {})
	if err == nil {
		runtime.Stop()
	}

	var refused *domain.PluginStartError
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, status, refused.Status, refused.Reason)
	assert.Contains(t, refused.Reason, says)
}

// try has the probe do something, and returns what it says and what went wrong.
func try(t *testing.T, runtime ports.PluginRuntime, what, on string) (said, failed string) {
	t.Helper()

	params, err := json.Marshal(object{"what": what, "on": on})
	require.NoError(t, err)

	result, err := runtime.Plugin().(ports.QueryExecutor).ExecuteQuery(t.Context(), domain.PluginQueryRequest{
		Query: "try", Params: params, Secret: json.RawMessage(`{"token":"` + hunter + `"}`),
	})
	require.NoError(t, err, what)

	var answer struct{ Said, Error string }
	require.NoError(t, json.Unmarshal(result.Data, &answer))

	return answer.Said, answer.Error
}

const denied = "permission denied"

func TestSandbox(t *testing.T) {
	t.Parallel()

	h := newHome(t)
	private := filepath.Join(t.TempDir(), "private")
	require.NoError(t, os.WriteFile(private, []byte(hunter), 0o644)) //nolint:gosec // G306: anyone could read it.

	runtime := h.start(t, h.put(t, object{}, domain.PermissionNetworkOutbound))
	assert.True(t, runtime.Sandboxed())

	own := filepath.Join(h.dir, "probe")

	parent, _ := try(t, runtime, "parent", "")
	assert.Equal(t, strconv.Itoa(os.Getpid()), parent)

	// What is its own, and nothing else.
	for _, test := range []struct {
		what, on string
		allowed  bool
	}{
		{"read", filepath.Join(own, "manifest.json"), true},
		{"list", own, true},
		{"scratch", "", true},
		{"read", "/etc/resolv.conf", true},
		{"list", "/usr/lib", true},

		{"write", filepath.Join(own, "manifest.json"), false},
		{"write", filepath.Join(own, "new"), false},
		{"read", private, false},
		{"write", private, false},
		{"list", h.dir, false},
		{"list", "/", false},
		{"list", os.TempDir(), false},
		{"read", "/etc/passwd", false},
		{"read", "/proc/" + parent + "/environ", false},
		{"read", "/proc/" + parent + "/maps", false},
		{"list", "/proc", false},
		{"write", "/dev/shm/ark-probe", false},
	} {
		_, failed := try(t, runtime, test.what, test.on)

		if test.allowed {
			assert.Empty(t, failed, "%s %s", test.what, test.on)
		} else {
			assert.Contains(t, failed, denied, "%s %s", test.what, test.on)
		}
	}

	// It runs as the same user as this process, and still cannot do anything to it. Nor can it start
	// programs, which could outlive it and use as much memory each.
	const forbidden = "operation not permitted"

	for _, test := range [][2]string{
		{"signal", ""}, {"limit", ""}, {"priority", ""}, {"run", "/bin/sh"}, {"spawn", ""}, {"spawn", "away"},
	} {
		_, failed := try(t, runtime, test[0], test[1])
		assert.Contains(t, failed, forbidden, test)
	}

	// The server follows the socket that it names, so it must not be a link.
	_, failed := try(t, runtime, "link", "/var/run/docker.sock")
	assert.Contains(t, failed, denied)
	assert.Len(t, running(t, h.dir), 1)

	environment, _ := try(t, runtime, "environment", "")
	assert.NotContains(t, environment, hunter)
	assert.NotContains(t, environment, "ARK_SECRET_KEY")
	assert.NotContains(t, environment, "HOME=")
	assert.Contains(t, environment, "ARK_PLUGIN=the-ark-plugin-v1\n")
	assert.Contains(t, environment, "PATH=/usr/bin:/bin\n")
	assert.NotContains(t, environment, "PROXY")
}

func TestNetwork(t *testing.T) {
	t.Parallel()

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	// A path that is short enough for one.
	dir, err := os.MkdirTemp("", "ark-socket-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	socket := filepath.Join(dir, "s")
	other, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })

	proxy, err := url.Parse("http://proxy.example.com:1055")
	require.NoError(t, err)

	for name, test := range map[string]struct {
		permissions []domain.PluginPermission
		allowed     bool
	}{
		"none":     {nil, false},
		"another":  {[]domain.PluginPermission{domain.PermissionSecretsRead}, false},
		"outbound": {[]domain.PluginPermission{domain.PermissionNetworkOutbound}, true},
		"private":  {[]domain.PluginPermission{domain.PermissionNetworkPrivate}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHome(t, func(opts *pluginhost.Options) { opts.Proxy = proxy })
			runtime := h.start(t, h.put(t, object{}, test.permissions...))

			_, failed := try(t, runtime, "connect", listener.Addr().String())
			_, unsent := try(t, runtime, "send", "127.0.0.1:9")
			assert.Equal(t, test.allowed, unsent == "", unsent)

			if !test.allowed {
				_, failed := try(t, runtime, "socket", socket)
				assert.Contains(t, failed, denied)
			}

			environment, _ := try(t, runtime, "environment", "")

			if test.allowed {
				assert.Empty(t, failed)
				assert.Contains(t, environment, "HTTP_PROXY=http://proxy.example.com:1055\n")
				assert.Contains(t, environment, "HTTPS_PROXY=http://proxy.example.com:1055\n")
			} else {
				assert.Contains(t, failed, denied)
				assert.NotContains(t, environment, "PROXY")
			}
		})
	}
}

func TestMemory(t *testing.T) {
	t.Parallel()

	h := newHome(t, func(opts *pluginhost.Options) { opts.MemoryMB = 128 })
	runtime := h.start(t, h.put(t, object{}))

	said, failed := try(t, runtime, "allocate", "32")
	assert.Equal(t, strconv.Itoa(32*1024*1024), said)
	assert.Empty(t, failed)

	_, err := runtime.Plugin().(ports.QueryExecutor).ExecuteQuery(t.Context(), domain.PluginQueryRequest{
		Query: "try", Params: json.RawMessage(`{"what":"allocate","on":"400"}`),
	})
	require.ErrorContains(t, err, "the plugin has stopped")

	select {
	case <-runtime.Done():
	default:
		t.Error("it is known that it has ended before a call returns")
	}

	assert.Regexp(t, `it has ended: (fatal error: .*memory|SIG)`, runtime.Err())
}

func TestWhatIsLookedAtBeforeEveryStart(t *testing.T) {
	t.Parallel()

	h := newHome(t)
	plugin := h.put(t, object{})
	path := filepath.Join(h.dir, "probe", "probe")

	h.start(t, plugin).Stop()

	replace := func(change func()) {
		require.NoError(t, os.Remove(path))
		change()
	}

	changed := append([]byte{}, program...)
	changed[len(changed)-1] ^= 1

	replace(func() { require.NoError(t, os.WriteFile(path, changed, 0o700)) }) //nolint:gosec // G306: it is a program.
	h.refuses(t, plugin, domain.ExternalChecksum, "SHA-256")

	outside := filepath.Join(t.TempDir(), "probe")
	require.NoError(t, os.WriteFile(outside, program, 0o700)) //nolint:gosec // G306: it is a program.
	replace(func() { require.NoError(t, os.Symlink(outside, path)) })
	h.refuses(t, plugin, domain.ExternalCrashed, "leads out of its directory")

	replace(func() {})
	h.refuses(t, plugin, domain.ExternalCrashed, "missing")

	elsewhere := plugin
	elsewhere.BinaryPath = "other/probe"
	h.refuses(t, elsewhere, domain.ExternalCrashed, "not in its directory")

	h.put(t, object{})
	h.start(t, plugin).Stop()

	require.NoError(t, os.RemoveAll(filepath.Join(h.dir, "probe")))
	require.NoError(t, os.Symlink(filepath.Dir(outside), filepath.Join(h.dir, "probe")))
	h.refuses(t, plugin, domain.ExternalCrashed, "leads out of its directory")
}

func TestSignatureBeforeEveryStart(t *testing.T) {
	t.Parallel()

	h := newHome(t, func(opts *pluginhost.Options) {
		opts.TrustedKeys = []string{"RWS24+yEGQvy7Amr75g/JC9m1VjKoKJufgAyq694YzpjuVSXFsN3HTzq"}
	})
	h.refuses(t, h.put(t, object{}), domain.ExternalSignature, "not signed")
}

func TestWhatItSaysOfItself(t *testing.T) {
	t.Parallel()

	secret := []object{{"key": "token", "label": "Token", "type": "secret"}}
	embed := []object{{"kind": "probe_status", "title": "Probe", "needs_source": true, "needs_history": true}}

	for name, test := range map[string]struct {
		manifest object
		says     string
	}{
		"another id":                      {object{"id": "other"}, `it says that it is "other"`},
		"the id of a plugin that is here": {object{"id": "proxmox"}, `it says that it is "proxmox"`},
		"another category":                {object{"category": "alert_channel", "capabilities": []string{}, "query_specs": []object{}}, "it says that it is a alert_channel"},
		"credentials":                     {object{"secret_schema": secret}, "secrets:read"},
		"embeds":                          {object{"embed_specs": embed, "capabilities": []string{"poll", "embeds"}}, "does not start"},
		"a capability that it lacks":      {object{"capabilities": []string{"actions"}}, "needs the method"},
		"nonsense":                        {object{"name": ""}, "makes no sense"},
		"a panic":                         {object{"description": "breaks"}, "it was told to"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			h := newHome(t)
			h.refuses(t, h.put(t, test.manifest), domain.ExternalCrashed, test.says)
		})
	}

	t.Run("that it comes with The Ark", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)
		manifest := h.start(t, h.put(t, object{"source": "builtin", "description": "x"})).Plugin().Manifest()
		assert.Equal(t, domain.PluginExternal, manifest.Source)
		assert.Equal(t, "/plugins/probe", manifest.Page())
	})
	t.Run("what it was allowed", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)
		manifest := h.start(t, h.put(t, object{"secret_schema": secret}, domain.PermissionSecretsRead)).Plugin().Manifest()
		assert.Len(t, manifest.SecretSchema, 1)
	})
}

func TestErrorsComeThrough(t *testing.T) {
	t.Parallel()

	h := newHome(t)
	runtime := h.start(t, h.put(t, object{}, domain.PermissionSecretsRead))
	plugin := runtime.Plugin().(ports.ConnectorPlugin)

	poll := func(word string) error {
		_, err := plugin.Poll(t.Context(), json.RawMessage(`{"x":"`+word+`"}`), json.RawMessage(`{}`))

		return err
	}

	var (
		invalid *domain.InvalidError
		limited *domain.RateLimitError
	)

	require.NoError(t, poll("fine"))
	require.ErrorAs(t, poll("invalid"), &invalid)
	assert.Equal(t, "this is wrong", invalid.Reason)
	require.ErrorIs(t, poll("not_read"), domain.ErrNotRead)
	require.ErrorAs(t, poll("limited"), &limited)
	assert.Equal(t, 90*time.Second, limited.RetryAfter)
	require.ErrorIs(t, poll("gone"), domain.ErrChatGone)
	require.EqualError(t, poll("failed"), "this failed")
	require.ErrorContains(t, poll("panic"), "this panicked")
	require.NoError(t, poll("fine"), "one call that goes wrong does not end it")

	// A method that cannot return an error does not make nothing of it.
	extractor := runtime.Plugin().(ports.SignalExtractor)
	assert.Len(t, extractor.ExtractSignals(json.RawMessage(`{}`), domain.Connector{Name: "Home"}), 1)
	require.ErrorContains(t, ports.Guarded("probe", func() {
		extractor.ExtractSignals(json.RawMessage(`{"x":"panic"}`), domain.Connector{})
	}), "this panicked")

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	_, err := runtime.Plugin().(ports.QueryExecutor).ExecuteQuery(ctx, domain.PluginQueryRequest{Params: json.RawMessage(`{"what":"wait"}`)})
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestSecretsAreForThoseWhoMay(t *testing.T) {
	t.Parallel()

	secret := json.RawMessage(`{"token":"` + hunter + `"}`)

	t.Run("allowed", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)
		plugin := h.start(t, h.put(t, object{}, domain.PermissionSecretsRead)).Plugin().(ports.ConnectorPlugin)
		require.NoError(t, plugin.ValidateSecret(secret))

		result, err := plugin.Poll(t.Context(), json.RawMessage(`{}`), secret)
		require.NoError(t, err)
		assert.JSONEq(t, string(secret), string(result.Payload))
	})
	t.Run("not allowed", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)
		plugin := h.start(t, h.put(t, object{})).Plugin().(ports.ConnectorPlugin)
		require.ErrorContains(t, plugin.ValidateSecret(secret), "not allowed")
		require.NoError(t, plugin.ValidateSecret(json.RawMessage(`{}`)))

		result, err := plugin.Poll(t.Context(), json.RawMessage(`{}`), secret)
		require.NoError(t, err)
		assert.JSONEq(t, `{}`, string(result.Payload))
	})
}

// moved is what decides whether saved credentials go along with a new config.
func TestEndpointWithoutAnAnswer(t *testing.T) {
	t.Parallel()

	h := newHome(t)
	runtime := h.start(t, h.put(t, object{}))
	endpoint := runtime.Plugin().(ports.ConnectorEndpoint)

	assert.Equal(t, endpoint.Endpoint(json.RawMessage(`{"a":1, "b":2}`)), endpoint.Endpoint(json.RawMessage(`{"b":2,"a":1}`)))
	assert.NotEqual(t, endpoint.Endpoint(json.RawMessage(`{"a":1}`)), endpoint.Endpoint(json.RawMessage(`{"a":2}`)))

	first, second := endpoint.Endpoint(json.RawMessage(`x`)), endpoint.Endpoint(json.RawMessage(`x`))
	assert.NotEqual(t, first, second, "rather enter credentials again than send them to someone else")
}

func TestTheEndOfAPlugin(t *testing.T) {
	t.Parallel()

	ask := func(runtime ports.PluginRuntime, what string) error {
		_, err := runtime.Plugin().(ports.QueryExecutor).ExecuteQuery(context.Background(), domain.PluginQueryRequest{
			Params: json.RawMessage(`{"what":"` + what + `"}`), Secret: json.RawMessage(`{"token":"` + hunter + `"}`),
		})

		return err
	}

	t.Run("by itself", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)

		var gone atomic.Bool

		runtime, err := h.Start(t.Context(), h.put(t, object{}, domain.PermissionSecretsRead), func() { gone.Store(true) })
		require.NoError(t, err)
		assert.False(t, gone.Load())

		require.ErrorContains(t, ask(runtime, "break"), "the plugin has stopped")
		assert.True(t, gone.Load(), "whoever takes it out of the registry was first")

		<-runtime.Done()
		require.ErrorContains(t, runtime.Err(), "panic: broken by")
		assert.NotContains(t, runtime.Err().Error(), hunter)
		assert.Contains(t, runtime.Err().Error(), "[hidden]")

		// Nothing comes of asking it anything later, either.
		require.Error(t, ask(runtime, "parent"))
		require.Error(t, ports.Guarded("probe", func() {
			runtime.Plugin().(ports.SignalExtractor).ExtractSignals(json.RawMessage(`{}`), domain.Connector{})
		}))
		runtime.Stop()
	})
	t.Run("without a word", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)
		runtime := h.start(t, h.put(t, object{}))
		require.Error(t, ask(runtime, "end"))

		<-runtime.Done()
		require.ErrorContains(t, runtime.Err(), "without a reason")
	})
	t.Run("when it was asked to", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)
		runtime := h.start(t, h.put(t, object{}))

		runtime.Stop()
		runtime.Stop()
		require.NoError(t, runtime.Err(), "it was meant to end")
		assert.Empty(t, running(t, h.dir))
	})
	t.Run("when it does not answer any more", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)
		runtime := h.start(t, h.put(t, object{}))

		go func() { _ = ask(runtime, "freeze") }()

		time.Sleep(100 * time.Millisecond)

		begun := time.Now()
		runtime.Stop()
		assert.Less(t, time.Since(begun), 5*time.Second)
		assert.Empty(t, running(t, h.dir))
	})
	t.Run("when it never answers", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		begun := time.Now()
		_, err := h.Start(ctx, h.put(t, object{"description": "listens"}), func() {})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, time.Since(begun), 8*time.Second)
		assert.Empty(t, running(t, h.dir))
	})
	t.Run("while it is asked something", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)
		runtime := h.start(t, h.put(t, object{}))
		asked := make(chan error, 1)

		go func() { asked <- ask(runtime, "wait") }()

		time.Sleep(100 * time.Millisecond)
		runtime.Stop()

		select {
		case err := <-asked:
			require.ErrorContains(t, err, "the plugin has stopped")
		case <-time.After(10 * time.Second):
			t.Error("nobody waits for an answer for good")
		}
	})
	t.Run("before it has begun", func(t *testing.T) {
		t.Parallel()

		h := newHome(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := h.Start(ctx, h.put(t, object{}), func() { t.Error("it never ran") })
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, running(t, h.dir))
	})
}

// running lists the processes whose program is below a directory.
func running(t *testing.T, dir string) (pids []string) {
	t.Helper()

	links, err := filepath.Glob("/proc/[0-9]*/exe")
	require.NoError(t, err)

	for _, link := range links {
		if program, err := os.Readlink(link); err == nil && strings.HasPrefix(program, dir+"/") {
			pids = append(pids, filepath.Base(filepath.Dir(link)))
		}
	}

	return pids
}

func TestAlertChannel(t *testing.T) {
	t.Parallel()

	h := newHome(t)
	plugin := h.put(t, object{"category": "alert_channel", "capabilities": []string{"alert_send"}, "query_specs": []object{}}, domain.PermissionSecretsRead)
	plugin.Category = domain.PluginAlertChannel

	runtime := h.start(t, plugin)
	registry, err := ports.NewPluginRegistry(runtime.Plugin())
	require.NoError(t, err)

	channel, ok := registry.AlertChannel("probe")
	require.True(t, ok)

	_, ok = registry.Connector("probe")
	assert.False(t, ok)

	incident, secret := uuid.New(), json.RawMessage(`{"token":"`+hunter+`"}`)
	message := domain.AlertMessage{Title: "NAS is down", Items: []domain.AlertItem{{IncidentID: incident}}}

	refs, err := channel.Send(t.Context(), json.RawMessage(`{}`), secret, message)
	require.NoError(t, err)
	assert.Equal(t, domain.AlertRefs{"title": "NAS is down", "item": incident.String(), "secret": string(secret)}, refs)

	_, err = channel.Send(t.Context(), json.RawMessage(`{"x":"gone"}`), secret, message)
	require.ErrorIs(t, err, domain.ErrChatGone)

	tested, err := channel.Test(t.Context(), json.RawMessage(`{}`), secret)
	require.NoError(t, err)
	assert.Equal(t, string(secret), tested.Message)
}

func TestNothingIsLeft(t *testing.T) {
	t.Parallel()

	h := newHome(t)
	runtime := h.start(t, h.put(t, object{}))

	path, failed := try(t, runtime, "scratch", "")
	require.Empty(t, failed)
	assert.DirExists(t, filepath.Dir(path))

	runtime.Stop()
	assert.NoDirExists(t, filepath.Dir(path))
}
