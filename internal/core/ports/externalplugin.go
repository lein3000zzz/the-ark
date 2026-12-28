package ports

import (
	"context"
	"io"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// PluginHost runs plugins that are programs of their own. It decides whether a program is what it is said
// to be, and what it can reach while it runs. Whether it may run at all is decided before.
type PluginHost interface {
	Info() domain.PluginHostInfo

	// Unpack reads an archive with a plugin and puts what is in it aside. With a domain.InvalidError it is
	// no plugin, or not one to be trusted, and nothing is left of it.
	Unpack(ctx context.Context, archive io.Reader) (StagedPlugin, error)
	// Scan looks for plugins in the directory for them, and says what is wrong with those that are none.
	Scan(ctx context.Context) ([]domain.PluginBundle, []domain.PluginProblem, error)
	// Remove takes the files of a plugin away. It is no error if there are none.
	Remove(ctx context.Context, id string) (RemovedPlugin, error)

	// Start looks at the program again and runs it. The plugin has the permissions that are approved. Why
	// it does not run is a domain.PluginStartError.
	//
	// Once the program has ended, for whatever reason, gone is called, and only after that do the calls
	// that were in progress return. So nobody takes the end of a plugin for that of a system.
	Start(ctx context.Context, plugin domain.InstalledPlugin, gone func()) (PluginRuntime, error)
}

// StagedPlugin is a plugin that was unpacked, but not installed yet.
type StagedPlugin interface {
	Bundle() domain.PluginBundle
	// Commit puts it in the place of the one that was there, and Rollback undoes that.
	Commit() error
	Rollback() error
	// Discard deletes whichever of the two is not in that place. It is the last to be called.
	Discard()
}

// RemovedPlugin is the files of a plugin that are not in their place any more.
type RemovedPlugin interface {
	// Rollback puts them back.
	Rollback() error
	// Discard deletes them, unless they were put back. It is the last to be called.
	Discard()
}

// PluginRuntime is an external plugin that runs.
type PluginRuntime interface {
	// Plugin is what goes into the registry. It says that it is external, whatever the program says.
	Plugin() Plugin
	// Sandboxed says whether the system locks it in.
	Sandboxed() bool
	// Done is closed once the program has ended.
	Done() <-chan struct{}
	// Err says why it has ended, with the last that it said. There are no credentials in that.
	Err() error
	// Stop ends the program and whatever it has started, and waits for that.
	Stop()
}

// InstalledPluginStore keeps which external plugins there are.
type InstalledPluginStore interface {
	// LockInstalledPlugins makes everyone else who calls it wait until this transaction ends.
	LockInstalledPlugins(ctx context.Context) error
	// InstalledPlugins lists them, the oldest first.
	InstalledPlugins(ctx context.Context) ([]domain.InstalledPlugin, error)
	InstalledPlugin(ctx context.Context, id string) (domain.InstalledPlugin, error)
	// CreateInstalledPlugin stores the plugin with the times that are in it, as UpdateInstalledPlugin does.
	CreateInstalledPlugin(ctx context.Context, plugin domain.InstalledPlugin) error
	// UpdateInstalledPlugin replaces everything but when it was installed.
	UpdateInstalledPlugin(ctx context.Context, plugin domain.InstalledPlugin) error
	// SetInstalledPluginStatus notes how it is doing. That does not count as an update. The time it was
	// started stays if it is nil.
	SetInstalledPluginStatus(ctx context.Context, id string, status domain.ExternalStatus, lastError string, startedAt *time.Time) error
	DeleteInstalledPlugin(ctx context.Context, id string) error
}
