package postgres_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// beforePlugins is the last migration before the one that brings external plugins.
const beforePlugins = 6

// What version 0.2.0 sends to the database about connectors and embeds. What it sends about the rest is
// in alerts_test.go and grid_test.go.
const (
	oldCreateConnector = `INSERT INTO connectors (id, kind, name, enabled, config, secret_ciphertext, poll_interval_sec, created_at, updated_at)
		VALUES ($1, 'grafana', $2, true, '{}', '', 30, clock_timestamp(), clock_timestamp())`
	oldPollConnector = "UPDATE connectors SET last_status = 'ok', last_error = '', last_polled_at = now() WHERE id = $1"
	oldCreateEmbed   = `INSERT INTO embeds (id, token, title, kind, source_id, config, allowed_origins, enabled, created_at, updated_at)
		VALUES ($1, $2, 'Alerts', 'grafana_alerts', $3, '{}', '{}', true, clock_timestamp(), clock_timestamp())`
	oldAudit = `INSERT INTO audit_logs (action, target_type, target_id, ip_address, via_cloudflare, via_tailnet, metadata)
		VALUES ('connector.created', 'connector', $1, '', false, false, '{}')`
)

func TestExternalPluginsAreAddedToWhatIsThere(t *testing.T) {
	t.Parallel()

	ctx, db, bookmark := t.Context(), openBare(t), uuid.New()
	steps := provider(t, db)

	_, err := steps.UpTo(ctx, beforePlugins)
	require.NoError(t, err)
	exec(t, db, oldCreateBookmark, bookmark, "NAS", 3)

	applied, err := db.Migrate(ctx)
	require.NoError(t, err)
	assert.Contains(t, applied, int64(beforePlugins+1))

	plugins, err := db.Store().InstalledPlugins(ctx)
	require.NoError(t, err)
	assert.Empty(t, plugins)

	// And back, which leaves what was there before.
	_, err = steps.DownTo(ctx, beforePlugins)
	require.NoError(t, err)
	exec(t, db, oldUpdateBookmark, bookmark, "changed")
}

// After a failed update the queries of version 0.2.0 run on the new schema, and later the new version once
// more, which finds the plugins as they were.
func TestTheVersionBeforeRunsWithExternalPlugins(t *testing.T) {
	t.Parallel()

	ctx, db, at := t.Context(), openEmpty(t), time.Now().UTC().Truncate(time.Microsecond)
	store := db.Store()

	require.NoError(t, store.CreateInstalledPlugin(ctx, domain.InstalledPlugin{
		ID: "weather", Name: "Weather", Version: "1.0.0", Category: domain.PluginConnector, BinaryPath: "weather/weather", SHA256: "abc",
		Enabled: true, Status: domain.ExternalRunning, InstalledAt: at, UpdatedAt: at,
	}))

	bookmark, connector := uuid.New(), uuid.New()
	exec(t, db, oldCreateBookmark, bookmark, "added", 1)
	exec(t, db, oldUpdateBookmark, bookmark, "changed")
	exec(t, db, oldPlaceBookmark, bookmark, "Media", 5)
	exec(t, db, oldAddSnapshot, bookmark)
	exec(t, db, oldCreateConnector, connector, "Home")
	exec(t, db, oldPollConnector, connector)
	exec(t, db, oldCreateEmbed, uuid.New(), "abcdefghijklmnopqrstuvwxyzabcdef", connector)
	exec(t, db, oldAudit, connector.String())

	widget := addOld(t, db, oldWidget{"bookmarks", 2, 0})
	exec(t, db, oldPlace, widget, 3, 1)

	for _, list := range []string{oldListBookmarks, oldList} {
		rows, err := db.Pool().Query(ctx, list)
		require.NoError(t, err)
		rows.Close()
		require.NoError(t, rows.Err())
	}

	// It says that its schema is up to date, although there is a migration that it does not have.
	applied, err := db.Migrate(ctx)
	require.NoError(t, err)
	assert.Empty(t, applied)

	plugins, err := store.InstalledPlugins(ctx)
	require.NoError(t, err)
	require.Len(t, plugins, 1)
	assert.Equal(t, "weather", plugins[0].ID)
	assert.True(t, plugins[0].Enabled)

	connectors, err := store.Connectors(ctx)
	require.NoError(t, err)
	require.Len(t, connectors, 1)
	assert.Equal(t, domain.StatusOK, connectors[0].LastStatus)
}
