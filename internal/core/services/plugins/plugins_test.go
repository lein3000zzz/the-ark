package plugins_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/core/services/events"
	"github.com/lein3000zzz/the-ark/internal/core/services/plugins"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

const patience = 5 * time.Second

// builtin are the plugins that come with The Ark.
var builtin = []string{"proxmox", "tailscale", "grafana", "cliproxy", "telegram", "email", "webhook"}

// host has plugins that do not run anywhere.
type host struct {
	mu sync.Mutex
	// bundle is what the next archive has in it, and found what is in the directory.
	bundle   domain.PluginBundle
	found    []domain.PluginBundle
	problems []domain.PluginProblem
	// refuses is why the next plugins do not start.
	refuses   error
	commit    error
	runtimes  []*runtime
	discarded int
	// rolledBack is how often files were put back.
	rolledBack int
	removed    []string
}

func (*host) Info() domain.PluginHostInfo {
	return domain.PluginHostInfo{Configured: true, Sandbox: true}
}

type staged struct {
	host   *host
	bundle domain.PluginBundle
}

func (s staged) Bundle() domain.PluginBundle { return s.bundle }
func (s staged) Commit() error               { return s.host.commit }
func (s staged) Discard()                    { s.host.discarded++ }
func (s staged) Rollback() error             { s.host.rolledBack++; return nil }

func (h *host) Unpack(context.Context, io.Reader) (ports.StagedPlugin, error) {
	return staged{h, h.bundle}, nil
}

func (h *host) Scan(context.Context) ([]domain.PluginBundle, []domain.PluginProblem, error) {
	return h.found, h.problems, nil
}

func (h *host) Remove(_ context.Context, id string) (ports.RemovedPlugin, error) {
	h.removed = append(h.removed, id)

	return staged{host: h}, nil
}

func (h *host) Start(_ context.Context, plugin domain.InstalledPlugin, gone func()) (ports.PluginRuntime, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.refuses != nil {
		return nil, h.refuses
	}

	one := &runtime{plugin: plugin, gone: gone, done: make(chan struct{})}
	h.runtimes = append(h.runtimes, one)

	return one, nil
}

// last returns the plugin that was started last, and how many were.
func (h *host) last() (*runtime, int) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if len(h.runtimes) == 0 {
		return nil, 0
	}

	return h.runtimes[len(h.runtimes)-1], len(h.runtimes)
}

type runtime struct {
	plugin domain.InstalledPlugin
	gone   func()
	done   chan struct{}
	once   sync.Once
	err    error
}

func (r *runtime) end(err error) {
	r.once.Do(func() {
		r.err = err
		r.gone()
		close(r.done)
	})
}

func (r *runtime) ended() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

func (r *runtime) Plugin() ports.Plugin {
	manifest := memstore.BasicManifest(domain.ConnectorKind(r.plugin.ID))
	manifest.Source = domain.PluginExternal

	return external{memstore.NewDriver(domain.ConnectorKind(r.plugin.ID)), manifest}
}
func (*runtime) Sandboxed() bool         { return true }
func (r *runtime) Done() <-chan struct{} { return r.done }
func (r *runtime) Err() error            { return r.err }
func (r *runtime) Stop()                 { r.end(nil) }

type external struct {
	*memstore.Driver

	manifest domain.PluginManifest
}

func (e external) Manifest() domain.PluginManifest { return e.manifest }

// flaky is a store that sometimes cannot keep what a transaction has done.
type flaky struct {
	*memstore.Store

	breaks error
}

func (f *flaky) InTx(ctx context.Context, fn func(tx ports.Store) error) error {
	return f.Store.InTx(ctx, func(tx ports.Store) error {
		if err := fn(tx); err != nil {
			return err
		}

		return f.breaks
	})
}

type fixture struct {
	*plugins.Service

	t        *testing.T
	host     *host
	store    *flaky
	registry *ports.PluginRegistry
	actor    uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	f := &fixture{t: t, host: &host{}, store: &flaky{Store: memstore.New()}, actor: uuid.New()}

	var here []ports.Plugin
	for _, id := range builtin {
		here = append(here, memstore.NewDriver(domain.ConnectorKind(id)))
	}

	var err error
	f.registry, err = ports.NewPluginRegistry(here...)
	require.NoError(t, err)

	f.renew()

	return f
}

// renew replaces the service, as a restart of the server does.
func (f *fixture) renew() {
	service := plugins.New(plugins.Options{
		Store: f.store, Host: f.host, Registry: f.registry, Events: events.New(), Log: logging.Noop(), Version: "0.3.0", FirstRetry: time.Millisecond,
	})
	f.Service = service
	f.t.Cleanup(service.Close)
}

func bundleOf(version string, permissions ...domain.PluginPermission) domain.PluginBundle {
	return domain.PluginBundle{
		ID: "weather", Name: "Weather", Version: version, Category: domain.PluginConnector, Binary: "weather", SHA256: "sha of " + version,
		Permissions: permissions,
	}
}

func (f *fixture) install(bundle domain.PluginBundle) (plugins.View, error) {
	f.host.bundle = bundle

	return f.Install(f.t.Context(), domain.Client{}, f.actor, strings.NewReader(""))
}

func (f *fixture) approve(permissions ...domain.PluginPermission) (plugins.View, error) {
	return f.Approve(f.t.Context(), domain.Client{}, f.actor, "weather", plugins.Approval{Permissions: permissions})
}

func (f *fixture) enable() (plugins.View, error) {
	return f.Enable(f.t.Context(), domain.Client{}, f.actor, "weather")
}

// running installs a plugin, approves and starts it.
func (f *fixture) running(permissions ...domain.PluginPermission) *runtime {
	f.t.Helper()

	_, err := f.install(bundleOf("1.0.0", permissions...))
	require.NoError(f.t, err)
	_, err = f.approve(permissions...)
	require.NoError(f.t, err)

	view, err := f.enable()
	require.NoError(f.t, err)
	assert.Equal(f.t, domain.ExternalRunning, view.Status)
	assert.True(f.t, f.registered())

	one, _ := f.host.last()

	return one
}

func (f *fixture) registered() bool {
	_, ok := f.registry.Plugin("weather")

	return ok
}

func (f *fixture) view() plugins.View {
	f.t.Helper()

	overview, err := f.Overview(f.t.Context())
	require.NoError(f.t, err)
	require.Len(f.t, overview.Plugins, 1)

	return overview.Plugins[0]
}

func (f *fixture) eventually(what string, done func() bool) {
	f.t.Helper()
	require.Eventually(f.t, done, patience, time.Millisecond, what)
}

func TestNothingRunsUnapproved(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	view, err := f.install(bundleOf("1.0.0", domain.PermissionNetworkOutbound, domain.PermissionSecretsRead))
	require.NoError(t, err)
	assert.Equal(t, domain.ExternalPending, view.Status)
	assert.False(t, view.Enabled)

	_, err = f.enable()
	require.ErrorContains(t, err, "network:outbound, secrets:read")

	view, err = f.approve(domain.PermissionSecretsRead)
	require.NoError(t, err)
	assert.Equal(t, domain.ExternalPending, view.Status)

	_, err = f.enable()
	require.ErrorContains(t, err, "network:outbound")

	_, err = f.approve(domain.PermissionActionsExecute)
	require.ErrorContains(t, err, "does not ask for")
	_, err = f.approve("root")
	require.Error(t, err)

	_, started := f.host.last()
	assert.Zero(t, started)

	_, err = f.approve(domain.PermissionNetworkOutbound, domain.PermissionSecretsRead)
	require.NoError(t, err)
	_, err = f.enable()
	require.NoError(t, err)
	_, err = f.enable()
	require.ErrorContains(t, err, "runs already")
}

// One that asks for nothing has to be looked at as well.
func TestAPluginThatAsksForNothing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, err := f.install(bundleOf("1.0.0"))
	require.NoError(t, err)
	_, err = f.enable()
	require.ErrorContains(t, err, "approve the plugin first")
	_, err = f.approve()
	require.NoError(t, err)
	_, err = f.enable()
	require.NoError(t, err)
}

func TestNoPluginTakesTheNameOfAnother(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for _, id := range builtin {
		bundle := bundleOf("1.0.0")
		bundle.ID = id

		_, err := f.install(bundle)
		require.ErrorContains(t, err, "comes with The Ark", id)

		f.host.found = append(f.host.found, bundle)
	}

	scan, err := f.Scan(t.Context(), domain.Client{}, f.actor)
	require.NoError(t, err)
	assert.Empty(t, scan.Added)
	assert.Len(t, scan.Problems, len(builtin))

	overview, err := f.Overview(t.Context())
	require.NoError(t, err)
	assert.Empty(t, overview.Plugins)

	// One that got into the database all the same does not run, either.
	require.NoError(t, f.store.CreateInstalledPlugin(t.Context(), domain.InstalledPlugin{
		ID: "proxmox", Name: "x", Category: domain.PluginConnector, Status: domain.ExternalStopped, InstalledAt: time.Now(),
	}))
	_, err = f.Enable(t.Context(), domain.Client{}, f.actor, "proxmox")
	require.ErrorContains(t, err, "comes with The Ark")

	manifest, _ := f.registry.Manifest("proxmox")
	assert.Equal(t, domain.PluginBuiltin, manifest.Source)
}

func TestMinArkVersion(t *testing.T) {
	t.Parallel()

	f := newFixture(t)

	for version, says := range map[string]string{"0.4.0": "needs The Ark 0.4.0", "soon": "must be a version", "0.3.0": "", "0.2.9": ""} {
		bundle := bundleOf("1.0.0")
		bundle.MinArkVersion = version

		if _, err := f.install(bundle); says == "" {
			require.NoError(t, err, version)
		} else {
			require.ErrorContains(t, err, says)
		}
	}
}

func TestUpgrades(t *testing.T) {
	t.Parallel()

	for name, upgrade := range map[string]func(*fixture, domain.PluginBundle) error{
		"install": func(f *fixture, bundle domain.PluginBundle) error {
			_, err := f.install(bundle)

			return err
		},
		"scan": func(f *fixture, bundle domain.PluginBundle) error {
			f.host.found = []domain.PluginBundle{bundle}
			_, err := f.Scan(f.t.Context(), domain.Client{}, f.actor)

			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			first := f.running(domain.PermissionNetworkOutbound, domain.PermissionSecretsRead)

			// With the same permissions, or fewer, it goes on.
			require.NoError(t, upgrade(f, bundleOf("1.1.0", domain.PermissionNetworkOutbound)))
			assert.True(t, first.ended())

			second, _ := f.host.last()
			assert.Equal(t, "1.1.0", second.plugin.Version)
			assert.Equal(t, "sha of 1.1.0", second.plugin.SHA256)
			assert.Equal(t, domain.ExternalRunning, f.view().Status)
			assert.Equal(t, []domain.PluginPermission{domain.PermissionNetworkOutbound}, f.view().Approved, "what it does not ask for is not kept")

			// With more, somebody has to look at that first.
			require.NoError(t, upgrade(f, bundleOf("1.2.0", domain.PermissionNetworkOutbound, domain.PermissionSecretsRead)))
			assert.True(t, second.ended())
			assert.False(t, f.registered())

			view := f.view()
			assert.Equal(t, domain.ExternalPending, view.Status)
			assert.False(t, view.Enabled)
			assert.Equal(t, []domain.PluginPermission{domain.PermissionSecretsRead}, view.Missing())

			_, err := f.enable()
			require.ErrorContains(t, err, "secrets:read")

			_, started := f.host.last()
			assert.Equal(t, 2, started)
		})
	}
}

func TestInstallThatFails(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.running()

	f.host.commit = errors.New("the disk is full")
	_, err := f.install(bundleOf("2.0.0"))
	require.ErrorContains(t, err, "the disk is full")

	view := f.view()
	assert.Equal(t, "1.0.0", view.Version)
	assert.Equal(t, domain.ExternalRunning, view.Status, "the old one runs again")
	assert.True(t, f.registered())
	assert.Equal(t, 2, f.host.discarded)
}

// The files are those that are stored, also when nothing could be.
func TestWhatCannotBeStoredIsUndone(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.running()
	f.store.breaks = errors.New("the database is away")

	_, err := f.install(bundleOf("2.0.0"))
	require.ErrorContains(t, err, "the database is away")
	assert.Equal(t, 1, f.host.rolledBack)

	require.ErrorContains(t, f.Uninstall(t.Context(), domain.Client{}, f.actor, "weather"), "the database is away")
	assert.Equal(t, 2, f.host.rolledBack)

	assert.Equal(t, "1.0.0", f.view().Version)
	assert.Equal(t, domain.ExternalRunning, f.view().Status)
	assert.True(t, f.registered())
}

// What was wrong with a program is not wrong with the next one.
func TestAnUpgradeMendsAPlugin(t *testing.T) {
	t.Parallel()

	for _, version := range []string{"1.0.0", "1.1.0"} {
		f := newFixture(t)
		_, err := f.install(bundleOf("1.0.0"))
		require.NoError(t, err)
		_, err = f.approve()
		require.NoError(t, err)

		f.host.refuses = &domain.PluginStartError{Status: domain.ExternalChecksum, Reason: "another program"}
		_, err = f.enable()
		require.Error(t, err)
		require.Equal(t, domain.ExternalChecksum, f.view().Status)

		f.host.found = []domain.PluginBundle{bundleOf(version)}
		_, err = f.Scan(t.Context(), domain.Client{}, f.actor)
		require.NoError(t, err)
		assert.Equal(t, domain.ExternalStopped, f.view().Status, version)
		assert.Empty(t, f.view().LastError)
	}
}

func TestScan(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	one := f.running()

	other := bundleOf("1.0.0", domain.PermissionEmbedsPublic)
	other.ID = "zebra"
	f.host.found = []domain.PluginBundle{bundleOf("1.0.0"), other}

	scan, err := f.Scan(t.Context(), domain.Client{}, f.actor)
	require.NoError(t, err)
	assert.Equal(t, []string{"zebra"}, scan.Added)
	assert.Empty(t, scan.Updated)
	assert.False(t, one.ended(), "nothing is different about it")

	// Files that were changed do nothing to a program that runs.
	f.host.found, f.host.problems = nil, []domain.PluginProblem{
		{ID: "weather", Status: domain.ExternalChecksum, Reason: "another program"}, {ID: "zebra", Status: domain.ExternalChecksum, Reason: "another program"},
	}
	_, err = f.Scan(t.Context(), domain.Client{}, f.actor)
	require.NoError(t, err)

	overview, err := f.Overview(t.Context())
	require.NoError(t, err)
	assert.Equal(t, domain.ExternalRunning, overview.Plugins[0].Status)
	assert.Equal(t, domain.ExternalPending, overview.Plugins[1].Status, "it still has to be approved")
	assert.Equal(t, "another program", overview.Plugins[1].LastError)
}

func TestCrashes(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.running()

	for crash := 1; crash <= 5; crash++ {
		one, started := f.host.last()
		require.Equal(t, crash, started)

		one.end(errors.New("it was the weather"))
		assert.False(t, f.registered(), "nobody asks it anything from then on")

		if crash < 5 {
			f.eventually("it is started again", func() bool {
				_, now := f.host.last()

				return now == started+1 && f.view().Status == domain.ExternalRunning && f.registered()
			})
		}
	}

	f.eventually("it is given up", func() bool { return strings.Contains(f.view().LastError, "after 5 crashes") })

	view := f.view()
	assert.Equal(t, domain.ExternalCrashed, view.Status)
	assert.Contains(t, view.LastError, "it was the weather")
	assert.False(t, view.Sandboxed)

	// Whoever wants it to run can say so, and it begins from the start.
	_, err := f.Restart(t.Context(), domain.Client{}, f.actor, "weather")
	require.NoError(t, err)

	one, _ := f.host.last()
	one.end(nil)
	f.eventually("it is started again", func() bool {
		_, now := f.host.last()

		return now == 7 && f.registered()
	})
}

func TestACrashThatIsNoneOfTheProgram(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	one := f.running()

	f.host.mu.Lock()
	f.host.refuses = &domain.PluginStartError{Status: domain.ExternalChecksum, Reason: "another program"}
	f.host.mu.Unlock()

	one.end(errors.New("x"))
	f.eventually("it is not tried again", func() bool { return f.view().Status == domain.ExternalChecksum })

	time.Sleep(20 * time.Millisecond)

	_, started := f.host.last()
	assert.Equal(t, 1, started)
	assert.True(t, f.view().Enabled, "it runs again once its program is back")
}

func TestStoppedWhileItWaits(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.running()

	f.host.mu.Lock()
	f.host.refuses = errors.New("not now")
	f.host.mu.Unlock()

	one, _ := f.host.last()
	one.end(errors.New("x"))

	view, err := f.Disable(t.Context(), domain.Client{}, f.actor, "weather")
	require.NoError(t, err)
	assert.Equal(t, domain.ExternalStopped, view.Status)

	f.host.mu.Lock()
	f.host.refuses = nil
	f.host.mu.Unlock()

	time.Sleep(50 * time.Millisecond)

	_, started := f.host.last()
	assert.Equal(t, 1, started)
	assert.Equal(t, domain.ExternalStopped, f.view().Status)
}

func TestFailedStarts(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, err := f.install(bundleOf("1.0.0"))
	require.NoError(t, err)
	_, err = f.approve()
	require.NoError(t, err)

	f.host.refuses = &domain.PluginStartError{Status: domain.ExternalSignature, Reason: "nobody has signed it"}

	var failed *domain.PluginStartError

	_, err = f.enable()
	require.ErrorAs(t, err, &failed)
	assert.Equal(t, domain.ExternalSignature, f.view().Status)
	assert.Equal(t, "nobody has signed it", f.view().LastError)
	assert.False(t, f.view().Enabled)

	_, err = f.Restart(t.Context(), domain.Client{}, f.actor, "weather")
	require.ErrorContains(t, err, "turned off")

	f.host.refuses = nil
	_, err = f.enable()
	require.NoError(t, err)
	assert.Empty(t, f.view().LastError)
}

func TestWhatRunsIsWhatWasApproved(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	first := f.running(domain.PermissionNetworkOutbound)

	_, err := f.approve(domain.PermissionNetworkOutbound)
	require.NoError(t, err)
	assert.False(t, first.ended(), "nothing is different")

	_, err = f.Approve(t.Context(), domain.Client{}, f.actor, "weather", plugins.Approval{
		Permissions: []domain.PluginPermission{domain.PermissionNetworkOutbound}, Unsandboxed: true,
	})
	require.NoError(t, err)
	assert.True(t, first.ended())

	second, _ := f.host.last()
	assert.True(t, second.plugin.AllowUnsandboxed)

	view, err := f.approve()
	require.NoError(t, err)
	assert.True(t, second.ended())
	assert.Equal(t, domain.ExternalPending, view.Status)
	assert.False(t, view.Enabled)
	assert.False(t, f.registered())
}

func TestRunAndClose(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	first := f.running()

	f.Close()
	assert.True(t, first.ended())
	assert.False(t, f.registered())

	_, err := f.enable()
	require.Error(t, err, "it is over")

	// The next server starts it by itself.
	f.renew()
	assert.Equal(t, domain.ExternalStopped, f.view().Status, "it does not run yet")

	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan struct{})

	go func() {
		defer close(ran)

		f.Run(ctx)
	}()

	f.eventually("it runs", f.registered)
	cancel()
	<-ran

	second, _ := f.host.last()
	assert.False(t, second.ended(), "what is still being read needs it")
	f.Close()
	assert.True(t, second.ended())

	// One that is off stays off, and one that does not start is tried again.
	f.renew()

	f.host.mu.Lock()
	f.host.refuses = errors.New("not yet")
	f.host.mu.Unlock()

	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()

	go f.Run(ctx)

	f.eventually("it has failed", func() bool { return f.view().LastError == "not yet" })

	f.host.mu.Lock()
	f.host.refuses = nil
	f.host.mu.Unlock()

	f.eventually("it runs", f.registered)
}

func TestUninstall(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	one := f.running()

	require.ErrorIs(t, f.Uninstall(t.Context(), domain.Client{}, f.actor, "nobody"), domain.ErrNotFound)
	require.NoError(t, f.Uninstall(t.Context(), domain.Client{}, f.actor, "weather"))
	assert.True(t, one.ended())
	assert.Equal(t, []string{"weather"}, f.host.removed)
	assert.False(t, f.registered())
	require.ErrorIs(t, f.Uninstall(t.Context(), domain.Client{}, f.actor, "weather"), domain.ErrNotFound)

	entries, err := f.store.AuditPage(t.Context(), 0, 20)
	require.NoError(t, err)

	actions := make([]string, len(entries))
	for i, entry := range entries {
		actions[i] = entry.Action
		assert.Equal(t, "weather", entry.TargetID)
	}

	slices.Reverse(actions)
	assert.Equal(t, []string{
		domain.AuditPluginInstalled, domain.AuditPluginApproved, domain.AuditPluginEnabled, domain.AuditPluginUninstalled,
	}, actions)
}
