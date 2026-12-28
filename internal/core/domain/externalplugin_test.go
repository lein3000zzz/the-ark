package domain_test

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func bundleFile(t *testing.T, more map[string]any) []byte {
	t.Helper()

	file := map[string]any{
		"id": "weather", "name": "Weather", "version": "1.0.0", "category": "connector", "binary": "bin/weather", "sha256": strings.Repeat("AB", 32),
		"permissions": []string{"secrets:read", "network:outbound", "secrets:read"}, "something_new": true,
	}
	maps.Copy(file, more)

	raw, err := json.Marshal(file)
	require.NoError(t, err)

	return raw
}

func TestParsePluginBundle(t *testing.T) {
	t.Parallel()

	bundle, err := domain.ParsePluginBundle(bundleFile(t, nil))
	require.NoError(t, err)
	assert.Equal(t, "bin/weather", bundle.Binary)
	assert.Equal(t, strings.Repeat("ab", 32), bundle.SHA256)
	assert.Equal(t, []domain.PluginPermission{domain.PermissionNetworkOutbound, domain.PermissionSecretsRead}, bundle.Permissions)
	assert.Contains(t, string(bundle.Raw), "something_new")

	for name, wrong := range map[string]map[string]any{
		"no id":                 {"id": ""},
		"an id that is a path":  {"id": "../weather"},
		"an id in capitals":     {"id": "Weather"},
		"a reserved id":         {"id": "plugins"},
		"no name":               {"name": " "},
		"no version":            {"version": ""},
		"a version on two":      {"version": "1\n2"},
		"another category":      {"category": "theme"},
		"no program":            {"binary": ""},
		"itself":                {"binary": "ark-plugin.json"},
		"the directory":         {"binary": "."},
		"a program above":       {"binary": "../weather"},
		"a program above later": {"binary": "bin/../../weather"},
		"an absolute program":   {"binary": "/bin/sh"},
		"a program elsewhere":   {"binary": `C:\weather`},
		"a short digest":        {"sha256": "abc"},
		"no digest":             {"sha256": strings.Repeat("xy", 32)},
		"a wrong permission":    {"permissions": []string{"root"}},
		"permissions as a text": {"permissions": "secrets:read"},
		"an odd signature":      {"signature": "a\x1bb"},
	} {
		_, err := domain.ParsePluginBundle(bundleFile(t, wrong))

		var invalid *domain.InvalidError
		require.ErrorAs(t, err, &invalid, name)
	}

	for _, raw := range []string{"", "[]", "null", "{"} {
		_, err := domain.ParsePluginBundle([]byte(raw))
		require.Error(t, err, raw)
	}
}

func TestUpgradeOfTheSame(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	bundle, err := domain.ParsePluginBundle(bundleFile(t, nil))
	require.NoError(t, err)

	plugin, changed := domain.InstalledPlugin{}.Upgrade(bundle, at)
	assert.True(t, changed)
	assert.Equal(t, domain.ExternalPending, plugin.Status)
	assert.Equal(t, "weather/bin/weather", plugin.BinaryPath)
	assert.Equal(t, plugin.Requested, plugin.Missing())
	assert.False(t, plugin.May(domain.PermissionSecretsRead))

	plugin.Approved, plugin.Enabled, plugin.Status = plugin.Requested, true, domain.ExternalRunning
	assert.True(t, plugin.May(domain.PermissionSecretsRead))
	assert.False(t, plugin.May(domain.PermissionEmbedsPublic))

	same, changed := plugin.Upgrade(bundle, at.Add(time.Hour))
	assert.False(t, changed)
	assert.Equal(t, plugin, same)

	// Another program under the same version is another one.
	bundle.SHA256 = strings.Repeat("cd", 32)
	next, changed := plugin.Upgrade(bundle, at.Add(time.Hour))
	assert.True(t, changed)
	assert.True(t, next.Enabled)
	assert.Equal(t, at, next.InstalledAt)
	assert.Equal(t, at.Add(time.Hour), next.UpdatedAt)
}
