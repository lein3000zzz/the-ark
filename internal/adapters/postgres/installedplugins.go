package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/postgres/sqlcgen"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// installedPluginsLock is another of the advisory locks.
const installedPluginsLock = 0x61726b5f706c7567

// LockInstalledPlugins waits for its turn and keeps it until the transaction ends.
func (s *Store) LockInstalledPlugins(ctx context.Context) error {
	return s.queries.TakeLock(ctx, installedPluginsLock)
}

// InstalledPlugins lists the external plugins, the oldest first.
func (s *Store) InstalledPlugins(ctx context.Context) ([]domain.InstalledPlugin, error) {
	return decodeAll(toInstalledPlugin)(s.queries.ListInstalledPlugins(ctx))
}

// InstalledPlugin finds an external plugin by its ID.
func (s *Store) InstalledPlugin(ctx context.Context, id string) (domain.InstalledPlugin, error) {
	return decode(toInstalledPlugin)(s.queries.GetInstalledPlugin(ctx, id))
}

// CreateInstalledPlugin stores a new external plugin.
func (s *Store) CreateInstalledPlugin(ctx context.Context, p domain.InstalledPlugin) error {
	requested, approved, err := permissions(p)
	if err != nil {
		return err
	}

	return s.queries.CreateInstalledPlugin(ctx, sqlcgen.CreateInstalledPluginParams{
		ID:                   p.ID,
		Name:                 p.Name,
		Version:              p.Version,
		Description:          p.Description,
		Category:             string(p.Category),
		BinaryPath:           p.BinaryPath,
		Sha256:               p.SHA256,
		Signature:            p.Signature,
		Manifest:             object(p.Manifest),
		RequestedPermissions: requested,
		ApprovedPermissions:  approved,
		Enabled:              p.Enabled,
		AllowUnsandboxed:     p.AllowUnsandboxed,
		Status:               string(p.Status),
		LastError:            p.LastError,
		LastStartedAt:        p.LastStartedAt,
		InstalledAt:          p.InstalledAt,
		UpdatedAt:            p.UpdatedAt,
	})
}

// UpdateInstalledPlugin replaces everything but when it was installed.
func (s *Store) UpdateInstalledPlugin(ctx context.Context, p domain.InstalledPlugin) error {
	requested, approved, err := permissions(p)
	if err != nil {
		return err
	}

	return changed(s.queries.UpdateInstalledPlugin(ctx, sqlcgen.UpdateInstalledPluginParams{
		ID:                   p.ID,
		Name:                 p.Name,
		Version:              p.Version,
		Description:          p.Description,
		Category:             string(p.Category),
		BinaryPath:           p.BinaryPath,
		Sha256:               p.SHA256,
		Signature:            p.Signature,
		Manifest:             object(p.Manifest),
		RequestedPermissions: requested,
		ApprovedPermissions:  approved,
		Enabled:              p.Enabled,
		AllowUnsandboxed:     p.AllowUnsandboxed,
		Status:               string(p.Status),
		LastError:            p.LastError,
		LastStartedAt:        p.LastStartedAt,
		UpdatedAt:            p.UpdatedAt,
	}))
}

// SetInstalledPluginStatus notes how an external plugin is doing.
func (s *Store) SetInstalledPluginStatus(
	ctx context.Context, id string, status domain.ExternalStatus, lastError string, startedAt *time.Time,
) error {
	return changed(s.queries.SetInstalledPluginStatus(ctx, sqlcgen.SetInstalledPluginStatusParams{
		ID: id, Status: string(status), LastError: lastError, StartedAt: startedAt,
	}))
}

// DeleteInstalledPlugin removes an external plugin.
func (s *Store) DeleteInstalledPlugin(ctx context.Context, id string) error {
	return changed(s.queries.DeleteInstalledPlugin(ctx, id))
}

func permissions(p domain.InstalledPlugin) (requested, approved json.RawMessage, err error) {
	if requested, err = json.Marshal(append([]domain.PluginPermission{}, p.Requested...)); err == nil {
		approved, err = json.Marshal(append([]domain.PluginPermission{}, p.Approved...))
	}

	if err != nil {
		return nil, nil, fmt.Errorf("encode permissions: %w", err)
	}

	return requested, approved, nil
}

func toInstalledPlugin(row sqlcgen.InstalledPlugin) (domain.InstalledPlugin, error) {
	plugin := domain.InstalledPlugin{
		ID:               row.ID,
		Name:             row.Name,
		Version:          row.Version,
		Description:      row.Description,
		Category:         domain.PluginCategory(row.Category),
		BinaryPath:       row.BinaryPath,
		SHA256:           row.Sha256,
		Signature:        row.Signature,
		Manifest:         row.Manifest,
		Enabled:          row.Enabled,
		AllowUnsandboxed: row.AllowUnsandboxed,
		Status:           domain.ExternalStatus(row.Status),
		LastError:        row.LastError,
		LastStartedAt:    row.LastStartedAt,
		InstalledAt:      row.InstalledAt,
		UpdatedAt:        row.UpdatedAt,
	}

	if err := json.Unmarshal(row.RequestedPermissions, &plugin.Requested); err != nil {
		return domain.InstalledPlugin{}, fmt.Errorf("decode the permissions of plugin %s: %w", row.ID, err)
	}

	if err := json.Unmarshal(row.ApprovedPermissions, &plugin.Approved); err != nil {
		return domain.InstalledPlugin{}, fmt.Errorf("decode the permissions of plugin %s: %w", row.ID, err)
	}

	return plugin, nil
}
