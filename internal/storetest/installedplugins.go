package storetest

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

func testInstalledPlugins(t *testing.T, store ports.Store) {
	ctx, at := t.Context(), now()

	none, err := store.InstalledPlugins(ctx)
	require.NoError(t, err)
	assert.Empty(t, none)

	_, err = store.InstalledPlugin(ctx, "weather")
	require.ErrorIs(t, err, domain.ErrNotFound)

	weather := domain.InstalledPlugin{
		ID: "weather", Name: "Weather", Version: "1.0.0", Description: "How it is outside.", Category: domain.PluginConnector,
		BinaryPath: "weather/ark-plugin-weather", SHA256: "abc", Signature: "untrusted comment: x\nabc", Manifest: json.RawMessage(`{"id":"weather"}`),
		Requested: []domain.PluginPermission{domain.PermissionNetworkOutbound, domain.PermissionSecretsRead},
		Approved:  []domain.PluginPermission{domain.PermissionNetworkOutbound},
		Status:    domain.ExternalPending, InstalledAt: at, UpdatedAt: at,
	}
	require.NoError(t, store.CreateInstalledPlugin(ctx, weather))
	require.Error(t, store.CreateInstalledPlugin(ctx, weather), "one for each ID")

	older := domain.InstalledPlugin{
		ID: "zebra", Name: "Zebra", Version: "2", Category: domain.PluginWidget, BinaryPath: "zebra/zebra", SHA256: "def",
		Status: domain.ExternalStopped, InstalledAt: at.Add(-time.Hour), UpdatedAt: at,
	}
	require.NoError(t, store.CreateInstalledPlugin(ctx, older))

	listed, err := store.InstalledPlugins(ctx)
	require.NoError(t, err)
	require.Len(t, listed, 2)
	assert.Equal(t, "zebra", listed[0].ID, "the oldest first")
	assert.Equal(t, []domain.PluginPermission{}, listed[0].Requested, "none is an empty list")
	assert.Equal(t, []domain.PluginPermission{}, listed[0].Approved)
	assert.JSONEq(t, `{}`, string(listed[0].Manifest))

	saved, err := store.InstalledPlugin(ctx, "weather")
	require.NoError(t, err)
	assert.JSONEq(t, string(weather.Manifest), string(saved.Manifest))

	saved.Manifest = weather.Manifest
	assert.Equal(t, weather, utc(saved))

	// Whatever is done to what came out does nothing to what is stored.
	saved.Approved[0] = "changed"

	// How it is doing is no change to it.
	started := at.Add(time.Minute)
	require.NoError(t, store.SetInstalledPluginStatus(ctx, "weather", domain.ExternalRunning, "", &started))
	require.NoError(t, store.SetInstalledPluginStatus(ctx, "weather", domain.ExternalCrashed, "it ended", nil))

	saved, err = store.InstalledPlugin(ctx, "weather")
	require.NoError(t, err)

	saved = utc(saved)
	assert.Equal(t, domain.ExternalCrashed, saved.Status)
	assert.Equal(t, "it ended", saved.LastError)
	assert.Equal(t, &started, saved.LastStartedAt, "it stays when there is no other")
	assert.Equal(t, at, saved.UpdatedAt)
	assert.Equal(t, weather.Approved, saved.Approved)

	saved.Version, saved.SHA256, saved.Approved, saved.Enabled, saved.AllowUnsandboxed = "1.1.0", "fff", saved.Requested, true, true
	saved.Status, saved.LastError, saved.InstalledAt, saved.UpdatedAt = domain.ExternalStopped, "", at.Add(time.Hour), at.Add(2*time.Hour)
	require.NoError(t, store.UpdateInstalledPlugin(ctx, saved))

	next, err := store.InstalledPlugin(ctx, "weather")
	require.NoError(t, err)

	next, saved.InstalledAt = utc(next), at
	next.Manifest, saved.Manifest = nil, nil
	assert.Equal(t, saved, next, "when it was installed stays")

	// All of it or nothing.
	broken := errors.New("broken")
	require.ErrorIs(t, store.InTx(ctx, func(tx ports.Store) error {
		require.NoError(t, tx.LockInstalledPlugins(ctx))
		require.NoError(t, tx.DeleteInstalledPlugin(ctx, "weather"))

		return broken
	}), broken)

	_, err = store.InstalledPlugin(ctx, "weather")
	require.NoError(t, err)

	require.NoError(t, store.DeleteInstalledPlugin(ctx, "weather"))
	require.ErrorIs(t, store.DeleteInstalledPlugin(ctx, "weather"), domain.ErrNotFound)
	require.ErrorIs(t, store.UpdateInstalledPlugin(ctx, weather), domain.ErrNotFound)
	require.ErrorIs(t, store.SetInstalledPluginStatus(ctx, "weather", domain.ExternalStopped, "", nil), domain.ErrNotFound)
}
