package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func cloneInstalled(plugin domain.InstalledPlugin) domain.InstalledPlugin {
	plugin.Manifest = cloneObject(plugin.Manifest)
	plugin.Requested = append([]domain.PluginPermission{}, plugin.Requested...)
	plugin.Approved = append([]domain.PluginPermission{}, plugin.Approved...)
	plugin.LastStartedAt = clonePointer(plugin.LastStartedAt)

	return plugin
}

// LockInstalledPlugins has nothing to wait for, as transactions run one after another.
func (m *Store) LockInstalledPlugins(context.Context) error { return nil }

// InstalledPlugins lists the external plugins, the oldest first.
func (m *Store) InstalledPlugins(context.Context) ([]domain.InstalledPlugin, error) {
	defer m.lock()()

	plugins := make([]domain.InstalledPlugin, 0, len(m.s.plugins))
	for plugin := range maps.Values(m.s.plugins) {
		plugins = append(plugins, cloneInstalled(plugin))
	}

	slices.SortFunc(plugins, func(a, b domain.InstalledPlugin) int {
		return cmp.Or(a.InstalledAt.Compare(b.InstalledAt), cmp.Compare(a.ID, b.ID))
	})

	return plugins, nil
}

// InstalledPlugin finds an external plugin by its ID.
func (m *Store) InstalledPlugin(_ context.Context, id string) (domain.InstalledPlugin, error) {
	defer m.lock()()

	plugin, ok := m.s.plugins[id]
	if !ok {
		return domain.InstalledPlugin{}, domain.ErrNotFound
	}

	return cloneInstalled(plugin), nil
}

// CreateInstalledPlugin stores a new external plugin.
func (m *Store) CreateInstalledPlugin(_ context.Context, plugin domain.InstalledPlugin) error {
	defer m.lock()()

	if _, ok := m.s.plugins[plugin.ID]; ok {
		return errDuplicate
	}

	m.s.plugins[plugin.ID] = cloneInstalled(plugin)

	return nil
}

// UpdateInstalledPlugin replaces everything but when it was installed.
func (m *Store) UpdateInstalledPlugin(_ context.Context, plugin domain.InstalledPlugin) error {
	defer m.lock()()

	saved, ok := m.s.plugins[plugin.ID]
	if !ok {
		return domain.ErrNotFound
	}

	plugin = cloneInstalled(plugin)
	plugin.InstalledAt = saved.InstalledAt
	m.s.plugins[plugin.ID] = plugin

	return nil
}

// SetInstalledPluginStatus notes how an external plugin is doing.
func (m *Store) SetInstalledPluginStatus(
	_ context.Context, id string, status domain.ExternalStatus, lastError string, startedAt *time.Time,
) error {
	defer m.lock()()

	plugin, ok := m.s.plugins[id]
	if !ok {
		return domain.ErrNotFound
	}

	if plugin.Status, plugin.LastError = status, lastError; startedAt != nil {
		plugin.LastStartedAt = clonePointer(startedAt)
	}

	m.s.plugins[id] = plugin

	return nil
}

// DeleteInstalledPlugin removes an external plugin.
func (m *Store) DeleteInstalledPlugin(_ context.Context, id string) error {
	defer m.lock()()

	if _, ok := m.s.plugins[id]; !ok {
		return domain.ErrNotFound
	}

	delete(m.s.plugins, id)

	return nil
}
