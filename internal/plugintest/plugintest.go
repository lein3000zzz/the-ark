// Package plugintest has the plugins that come with The Ark, for the tests of what is built on them.
package plugintest

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/cliproxy"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/grafana"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/proxmox"
	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/tailscale"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

// Registry returns a registry of all of them.
func Registry(t *testing.T) *ports.PluginRegistry {
	t.Helper()

	registry, err := ports.NewPluginRegistry(proxmox.New(nil), tailscale.New(nil), grafana.New(nil), cliproxy.New(nil))
	require.NoError(t, err)

	return registry
}
