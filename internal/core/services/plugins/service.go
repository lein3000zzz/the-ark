// Package plugins looks after the plugins that did not come with The Ark: which there are, what they may
// do, and that those that are turned on run.
package plugins

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lein3000zzz/the-watchers/pkg/observability/logging"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/semver"
)

const (
	// maxCrashes within crashWindow are too many to go on.
	maxCrashes  = 5
	crashWindow = 5 * time.Minute
	// firstRetry is how long to wait before a plugin that has ended is started again. It is twice as long
	// after each time.
	firstRetry = time.Second

	storeTimeout = 5 * time.Second
)

// Options is what the service needs.
type Options struct {
	Store ports.Store
	Host  ports.PluginHost
	// Registry is where plugins go while they run. Those in it already are the ones that come with The
	// Ark, whose names nobody else can have.
	Registry *ports.PluginRegistry
	Events   ports.EventPublisher
	Log      logging.Logger
	// Version is that of The Ark.
	Version string

	// What follows has a default.
	Now        func() time.Time
	FirstRetry time.Duration
}

// Service looks after the external plugins.
type Service struct {
	store      ports.Store
	host       ports.PluginHost
	registry   *ports.PluginRegistry
	events     ports.EventPublisher
	log        logging.Logger
	version    string
	builtin    []string
	now        func() time.Time
	firstRetry time.Duration

	// turn has something in it while something is done to a plugin, which is one thing at a time.
	turn chan struct{}

	// life ends with Close, and group has what goes on in the background until then.
	life  context.Context
	end   context.CancelFunc
	group sync.WaitGroup

	mu   sync.Mutex
	live map[string]*life
}

// life is what is known of a plugin since it was last turned on.
type life struct {
	// runtime is nil while it waits to be started again.
	runtime ports.PluginRuntime
	crashes []time.Time
}

// New returns a Service. The plugins run once Run was called.
func New(opts Options) *Service {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	if opts.FirstRetry == 0 {
		opts.FirstRetry = firstRetry
	}

	service := &Service{
		store: opts.Store, host: opts.Host, registry: opts.Registry, events: opts.Events, log: opts.Log.With("component", "plugins"),
		version: opts.Version, now: opts.Now, firstRetry: opts.FirstRetry, turn: make(chan struct{}, 1), live: map[string]*life{},
	}
	service.life, service.end = context.WithCancel(context.Background())

	for _, manifest := range opts.Registry.Manifests() {
		service.builtin = append(service.builtin, manifest.ID)
	}

	return service
}

var errClosing = errors.New("the server is stopping")

// enter waits until nothing else is done to a plugin. What it returns says that it is the next one's turn.
func (s *Service) enter(ctx context.Context) (leave func(), err error) {
	select {
	case s.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-s.life.Done():
		return nil, errClosing
	}

	if s.life.Err() != nil {
		<-s.turn

		return nil, errClosing
	}

	return func() { <-s.turn }, nil
}

// View is an external plugin and how it is doing.
type View struct {
	domain.InstalledPlugin

	// Sandboxed says whether the system locks it in while it runs.
	Sandboxed bool
}

// Overview is all there is to know about external plugins.
type Overview struct {
	Host    domain.PluginHostInfo
	Plugins []View
}

// Overview lists the external plugins, the oldest first.
func (s *Service) Overview(ctx context.Context) (Overview, error) {
	plugins, err := s.store.InstalledPlugins(ctx)
	if err != nil {
		return Overview{}, fmt.Errorf("list plugins: %w", err)
	}

	overview := Overview{Host: s.host.Info(), Plugins: make([]View, len(plugins))}
	for i, plugin := range plugins {
		overview.Plugins[i] = s.view(plugin)
	}

	return overview, nil
}

func (s *Service) view(plugin domain.InstalledPlugin) View {
	view := View{InstalledPlugin: plugin}

	if runtime := s.runtimeOf(plugin.ID); runtime != nil {
		view.Sandboxed = runtime.Sandboxed()
	} else if view.Status == domain.ExternalRunning {
		// That was before the server was restarted, and it is not its turn yet.
		view.Status = domain.ExternalStopped
	}

	return view
}

func (s *Service) runtimeOf(id string) ports.PluginRuntime {
	s.mu.Lock()
	defer s.mu.Unlock()

	if life := s.live[id]; life != nil {
		return life.runtime
	}

	return nil
}

func (s *Service) get(ctx context.Context, id string) (domain.InstalledPlugin, error) {
	plugin, err := s.store.InstalledPlugin(ctx, id)
	if err != nil {
		return domain.InstalledPlugin{}, fmt.Errorf("read plugin: %w", err)
	}

	return plugin, nil
}

func (s *Service) viewOf(ctx context.Context, id string) (View, error) {
	plugin, err := s.get(ctx, id)
	if err != nil {
		return View{}, err
	}

	return s.view(plugin), nil
}

func (s *Service) changed() { s.events.Publish(domain.Event{Kind: domain.EventPluginsChanged}) }

// acceptable says why a bundle cannot be a plugin here, if it cannot.
func (s *Service) acceptable(bundle domain.PluginBundle) error {
	if slices.Contains(s.builtin, bundle.ID) {
		return domain.Invalid("the plugin %q comes with The Ark, and no other can have its id", bundle.ID)
	}

	if bundle.MinArkVersion == "" {
		return nil
	}

	if _, ok := semver.Parse(bundle.MinArkVersion); !ok {
		return domain.Invalid("its min_ark_version must be a version such as 1.2.3")
	}

	// A build that is not a release has no version to compare.
	if _, ok := semver.Parse(s.version); ok && semver.Newer(bundle.MinArkVersion, s.version) {
		return domain.Invalid("it needs The Ark %s, and this is %s", bundle.MinArkVersion, s.version)
	}

	return nil
}

// adopt stores what a bundle says about a plugin, and says what was there before.
func (s *Service) adopt(
	ctx context.Context, tx ports.Store, bundle domain.PluginBundle,
) (plugin domain.InstalledPlugin, known, changed bool, err error) {
	before, err := tx.InstalledPlugin(ctx, bundle.ID)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return domain.InstalledPlugin{}, false, false, fmt.Errorf("read plugin: %w", err)
	}

	known = err == nil

	plugin, changed = before.Upgrade(bundle, s.now().UTC())
	if !changed {
		return plugin, known, false, nil
	}

	if known {
		err = tx.UpdateInstalledPlugin(ctx, plugin)
	} else {
		err = tx.CreateInstalledPlugin(ctx, plugin)
	}

	if err != nil {
		return domain.InstalledPlugin{}, false, false, fmt.Errorf("store plugin: %w", err)
	}

	return plugin, known, true, nil
}

func about(plugin domain.InstalledPlugin) map[string]any {
	return map[string]any{
		"name": plugin.Name, "version": plugin.Version, "sha256": plugin.SHA256, "requested": plugin.Requested, "approved": plugin.Approved,
	}
}

func note(ctx context.Context, tx ports.AuditStore, entry domain.AuditEntry, id string, details map[string]any) error {
	if err := tx.AddAudit(ctx, entry.On(domain.TargetPlugin, id).With(details)); err != nil {
		return fmt.Errorf("write audit log: %w", err)
	}

	return nil
}

// Scan is what a look at the directory for plugins has brought.
type Scan struct {
	// Added and Updated are the IDs of those that are new, and that are not as they were.
	Added    []string
	Updated  []string
	Problems []domain.PluginProblem
}

// Scan looks for plugins in the directory for them. What is new waits for somebody to approve it.
func (s *Service) Scan(ctx context.Context, client domain.Client, actor uuid.UUID) (Scan, error) {
	leave, err := s.enter(ctx)
	if err != nil {
		return Scan{}, err
	}
	defer leave()

	bundles, problems, err := s.host.Scan(ctx)
	if err != nil {
		return Scan{}, err
	}

	// From here on it does not matter whether whoever asked is still there.
	ctx = context.WithoutCancel(ctx)
	found := Scan{Added: []string{}, Updated: []string{}, Problems: append([]domain.PluginProblem{}, problems...)}

	var updated []domain.InstalledPlugin

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockInstalledPlugins(ctx); err != nil {
			return fmt.Errorf("lock plugins: %w", err)
		}

		for _, bundle := range bundles {
			if err := s.acceptable(bundle); err != nil {
				found.Problems = append(found.Problems, domain.PluginProblem{ID: bundle.ID, Status: domain.ExternalCrashed, Reason: err.Error()})

				continue
			}

			plugin, known, changed, err := s.adopt(ctx, tx, bundle)

			switch {
			case err != nil:
				return err
			case !changed:
			case known:
				found.Updated = append(found.Updated, plugin.ID)
				updated = append(updated, plugin)
			default:
				found.Added = append(found.Added, plugin.ID)
			}
		}

		return note(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditPluginsScanned), "", map[string]any{
			"added": found.Added, "updated": found.Updated, "problems": len(found.Problems),
		})
	})
	if err != nil {
		return Scan{}, err
	}

	for _, plugin := range updated {
		s.replace(ctx, plugin)
	}

	for _, bundle := range bundles {
		s.mended(ctx, bundle.ID)
	}

	for _, problem := range problems {
		s.trouble(ctx, problem)
	}

	s.changed()

	return found, nil
}

// mended takes back that something was wrong with the files of a plugin, which were just looked at.
func (s *Service) mended(ctx context.Context, id string) {
	plugin, err := s.store.InstalledPlugin(ctx, id)

	switch {
	case err != nil:
	case plugin.Status == domain.ExternalChecksum, plugin.Status == domain.ExternalSignature:
		s.setStatus(ctx, id, domain.ExternalStopped, "", nil)
	case plugin.Status == domain.ExternalPending && plugin.LastError != "":
		s.setStatus(ctx, id, domain.ExternalPending, "", nil)
	}
}

// trouble notes that something is wrong with the files of a plugin that is known. One that runs goes on: it
// is not made of them any more.
func (s *Service) trouble(ctx context.Context, problem domain.PluginProblem) {
	plugin, err := s.store.InstalledPlugin(ctx, problem.ID)
	if err != nil || s.runtimeOf(plugin.ID) != nil {
		return
	}

	// Whoever approves it later must still have to.
	status := problem.Status
	if plugin.Status == domain.ExternalPending {
		status = domain.ExternalPending
	}

	s.setStatus(ctx, plugin.ID, status, problem.Reason, nil)
}

// Install unpacks a plugin and puts it in the place of the one with the same ID, if there is one. A new one
// waits for somebody to approve it.
func (s *Service) Install(ctx context.Context, client domain.Client, actor uuid.UUID, archive io.Reader) (View, error) {
	// Before it is anyone's turn, as it may take a while to arrive.
	staged, err := s.host.Unpack(ctx, archive)
	if err != nil {
		return View{}, err
	}
	defer staged.Discard()

	bundle := staged.Bundle()
	if err := s.acceptable(bundle); err != nil {
		return View{}, err
	}

	leave, err := s.enter(ctx)
	if err != nil {
		return View{}, err
	}
	defer leave()

	ctx = context.WithoutCancel(ctx)

	// Not while it runs, and not again from the files that are about to go.
	ran := s.stop(bundle.ID)

	var (
		plugin    domain.InstalledPlugin
		committed bool
	)

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockInstalledPlugins(ctx); err != nil {
			return fmt.Errorf("lock plugins: %w", err)
		}

		var known bool

		var err error
		if plugin, known, _, err = s.adopt(ctx, tx, bundle); err != nil {
			return err
		}

		details := about(plugin)
		details["upgrade"] = known

		if err := note(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditPluginInstalled), plugin.ID, details); err != nil {
			return err
		}

		err = staged.Commit()
		committed = err == nil

		return err
	})
	if err != nil {
		// The files have to be those that are stored, or the plugin would not start any more.
		if committed {
			err = errors.Join(err, staged.Rollback())
		}

		if ran {
			s.again(ctx, bundle.ID)
		}

		return View{}, err
	}

	if plugin.Enabled {
		// Whether that works is up to its status: it is installed in any case.
		_ = s.launch(ctx, plugin)
	}

	s.changed()

	return s.viewOf(ctx, plugin.ID)
}

// again starts a plugin that was stopped for something that did not happen.
func (s *Service) again(ctx context.Context, id string) {
	if plugin, err := s.store.InstalledPlugin(ctx, id); err == nil && plugin.Enabled {
		_ = s.launch(ctx, plugin)
	}

	s.changed()
}

// replace has a plugin run as it is stored now, or not at all if it is off.
func (s *Service) replace(ctx context.Context, plugin domain.InstalledPlugin) {
	s.stop(plugin.ID)

	if plugin.Enabled {
		_ = s.launch(ctx, plugin)
	}
}

// Approval is what an admin allows a plugin.
type Approval struct {
	Permissions []domain.PluginPermission
	// Unsandboxed says that it may run where the system cannot lock it in.
	Unsandboxed bool
}

// Approve replaces what a plugin may do. It can be turned on once that is all that it asks for.
func (s *Service) Approve(ctx context.Context, client domain.Client, actor uuid.UUID, id string, approval Approval) (View, error) {
	permissions, err := domain.NormalizePermissions(approval.Permissions)
	if err != nil {
		return View{}, err
	}

	leave, err := s.enter(ctx)
	if err != nil {
		return View{}, err
	}
	defer leave()

	ctx = context.WithoutCancel(ctx)

	var plugin, before domain.InstalledPlugin

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockInstalledPlugins(ctx); err != nil {
			return fmt.Errorf("lock plugins: %w", err)
		}

		var err error
		if before, err = tx.InstalledPlugin(ctx, id); err != nil {
			return fmt.Errorf("read plugin: %w", err)
		}

		for _, permission := range permissions {
			if !slices.Contains(before.Requested, permission) {
				return domain.Invalid("the plugin does not ask for %s", permission)
			}
		}

		plugin = before
		plugin.Approved, plugin.AllowUnsandboxed, plugin.UpdatedAt = permissions, approval.Unsandboxed, s.now().UTC()

		if missing := plugin.Missing(); len(missing) > 0 {
			plugin.Enabled, plugin.Status = false, domain.ExternalPending
		} else if plugin.Status == domain.ExternalPending {
			plugin.Status, plugin.LastError = domain.ExternalStopped, ""
		}

		if err := tx.UpdateInstalledPlugin(ctx, plugin); err != nil {
			return fmt.Errorf("store plugin: %w", err)
		}

		details := about(plugin)
		details["allow_unsandboxed"] = plugin.AllowUnsandboxed

		return note(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditPluginApproved), id, details)
	})
	if err != nil {
		return View{}, err
	}

	// What it may do is decided when it starts.
	if before.Enabled && (!slices.Equal(before.Approved, plugin.Approved) || before.AllowUnsandboxed != plugin.AllowUnsandboxed) {
		s.replace(ctx, plugin)
	}

	s.changed()

	return s.viewOf(ctx, id)
}

// Enable starts a plugin, now and whenever the server starts.
func (s *Service) Enable(ctx context.Context, client domain.Client, actor uuid.UUID, id string) (View, error) {
	return s.turnOn(ctx, client, actor, id, domain.AuditPluginEnabled, func(plugin domain.InstalledPlugin) error {
		if plugin.Enabled && s.runtimeOf(id) != nil {
			return domain.Invalid("the plugin runs already")
		}

		return nil
	})
}

// Restart ends a plugin that is turned on, if it runs, and starts it again.
func (s *Service) Restart(ctx context.Context, client domain.Client, actor uuid.UUID, id string) (View, error) {
	return s.turnOn(ctx, client, actor, id, domain.AuditPluginRestarted, func(plugin domain.InstalledPlugin) error {
		if !plugin.Enabled {
			return domain.Invalid("the plugin is turned off")
		}

		return nil
	})
}

// turnOn starts a plugin anew, and records that somebody wanted it to, whatever came of it.
func (s *Service) turnOn(
	ctx context.Context, client domain.Client, actor uuid.UUID, id, action string, check func(domain.InstalledPlugin) error,
) (View, error) {
	leave, err := s.enter(ctx)
	if err != nil {
		return View{}, err
	}
	defer leave()

	ctx = context.WithoutCancel(ctx)

	plugin, err := s.get(ctx, id)
	if err != nil {
		return View{}, err
	}

	if err := check(plugin); err != nil {
		return View{}, err
	}

	s.stop(id)

	refused := s.launch(ctx, plugin)
	if refused == nil && !plugin.Enabled {
		plugin.Enabled = true

		if err := s.setEnabled(ctx, id, true); err != nil {
			s.stop(id)

			return View{}, err
		}
	}

	details := about(plugin)

	if details["result"] = "done"; refused != nil {
		details["result"], details["reason"] = "failed", domain.CleanReason(refused.Error())
	}

	s.record(ctx, domain.AuditFrom(client, &actor, action), id, details)
	s.changed()

	if refused != nil {
		return View{}, refused
	}

	return s.viewOf(ctx, id)
}

// setEnabled leaves everything else as it is, such as the status that launch has just stored.
func (s *Service) setEnabled(ctx context.Context, id string, enabled bool) error {
	err := s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockInstalledPlugins(ctx); err != nil {
			return err
		}

		plugin, err := tx.InstalledPlugin(ctx, id)
		if err != nil {
			return err
		}

		plugin.Enabled, plugin.UpdatedAt = enabled, s.now().UTC()

		return tx.UpdateInstalledPlugin(ctx, plugin)
	})
	if err != nil {
		return fmt.Errorf("store plugin: %w", err)
	}

	return nil
}

// Disable ends a plugin and keeps it from starting again. What was made with it stays, and works again
// once it is back.
func (s *Service) Disable(ctx context.Context, client domain.Client, actor uuid.UUID, id string) (View, error) {
	leave, err := s.enter(ctx)
	if err != nil {
		return View{}, err
	}
	defer leave()

	ctx = context.WithoutCancel(ctx)

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockInstalledPlugins(ctx); err != nil {
			return fmt.Errorf("lock plugins: %w", err)
		}

		plugin, err := tx.InstalledPlugin(ctx, id)
		if err != nil {
			return fmt.Errorf("read plugin: %w", err)
		}

		if plugin.Enabled, plugin.UpdatedAt = false, s.now().UTC(); plugin.Status != domain.ExternalPending {
			plugin.Status, plugin.LastError = domain.ExternalStopped, ""
		}

		if err := tx.UpdateInstalledPlugin(ctx, plugin); err != nil {
			return fmt.Errorf("store plugin: %w", err)
		}

		return note(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditPluginDisabled), id, about(plugin))
	})
	if err != nil {
		return View{}, err
	}

	s.stop(id)
	s.changed()

	return s.viewOf(ctx, id)
}

// Uninstall ends a plugin and deletes it. What was made with it stays, for as long as nobody deletes that.
func (s *Service) Uninstall(ctx context.Context, client domain.Client, actor uuid.UUID, id string) error {
	leave, err := s.enter(ctx)
	if err != nil {
		return err
	}
	defer leave()

	ctx = context.WithoutCancel(ctx)

	// Whether it is there comes first, as nothing else must be stopped or deleted.
	if _, err := s.get(ctx, id); err != nil {
		return err
	}

	ran := s.stop(id)

	var files ports.RemovedPlugin

	err = s.store.InTx(ctx, func(tx ports.Store) error {
		if err := tx.LockInstalledPlugins(ctx); err != nil {
			return fmt.Errorf("lock plugins: %w", err)
		}

		plugin, err := tx.InstalledPlugin(ctx, id)
		if err != nil {
			return fmt.Errorf("read plugin: %w", err)
		}

		if err := tx.DeleteInstalledPlugin(ctx, id); err != nil {
			return fmt.Errorf("delete plugin: %w", err)
		}

		if err := note(ctx, tx, domain.AuditFrom(client, &actor, domain.AuditPluginUninstalled), id, about(plugin)); err != nil {
			return err
		}

		files, err = s.host.Remove(ctx, id)

		return err
	})
	if err != nil {
		if files != nil {
			err = errors.Join(err, files.Rollback())
		}

		if ran {
			s.again(ctx, id)
		}

		return err
	}

	files.Discard()
	s.changed()

	return nil
}

// record writes to the audit log what has happened already. If that fails, the log gets it instead.
func (s *Service) record(ctx context.Context, entry domain.AuditEntry, id string, details map[string]any) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()

	if err := note(ctx, s.store, entry, id, details); err != nil {
		s.log.Error(ctx, "cannot write the audit log", "action", entry.Action, "plugin", id, "ip", entry.IP, "details", details, logging.Err(err))
	}
}

func (s *Service) setStatus(ctx context.Context, id string, status domain.ExternalStatus, reason string, startedAt *time.Time) {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()

	if err := s.store.SetInstalledPluginStatus(ctx, id, status, reason, startedAt); err != nil && !errors.Is(err, domain.ErrNotFound) {
		s.log.Error(ctx, "cannot store how a plugin is doing", "plugin", id, "status", string(status), logging.Err(err))
	}
}
