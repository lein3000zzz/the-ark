package plugintest_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/plugintest"
)

// The forms go by the schemas, so what they send has to be what the plugins take.
func TestSchemasFitThePlugins(t *testing.T) {
	t.Parallel()

	registry := plugintest.Registry(t)

	for kind, example := range map[domain.ConnectorKind]struct {
		config  map[string]any
		secrets []map[string]any
	}{
		"proxmox": {
			map[string]any{"base_url": "https://pve.example.com:8006", "tls_skip_verify": true, "allow_power_actions": true},
			[]map[string]any{{"token_id": "ark@pve!dash", "token_secret": "x"}},
		},
		"tailscale": {
			map[string]any{"tailnet": "-", "auth_mode": "api_key", "base_url": "https://api.example.com", "expiry_warn_days": 7},
			[]map[string]any{{"client_id": "x", "client_secret": "x"}, {"api_key": "x"}},
		},
		"grafana": {
			map[string]any{
				"base_url": "https://grafana.example.com", "tls_skip_verify": false, "dashboard_tag": "x", "starred_only": true,
				"queries": []map[string]any{{"id": "cpu", "title": "CPU", "datasource_uid": "x", "expr": "up", "unit": "%", "legend": "x"}},
			},
			[]map[string]any{{"service_account_token": "x"}},
		},
		"cliproxy": {
			map[string]any{"base_url": "https://proxy.example.com", "tls_skip_verify": false, "allow_management_actions": true},
			[]map[string]any{{"management_key": "x"}},
		},
	} {
		plugin, ok := registry.Connector(kind)
		require.True(t, ok, kind)
		manifest, _ := registry.Manifest(string(kind))

		raw, err := json.Marshal(example.config)
		require.NoError(t, err)
		require.NoError(t, plugin.ValidateConfig(raw), kind)

		given := map[string]bool{}

		for _, secret := range example.secrets {
			raw, err := json.Marshal(secret)
			require.NoError(t, err)
			require.NoError(t, plugin.ValidateSecret(raw), kind)

			for key := range secret {
				given[key] = true
			}
		}

		assert.Len(t, manifest.ConfigSchema, len(example.config), kind)
		assert.Len(t, manifest.SecretSchema, len(given), kind)

		for _, field := range manifest.ConfigSchema {
			assert.Contains(t, example.config, field.Key, kind)
		}

		for _, field := range manifest.SecretSchema {
			assert.True(t, given[field.Key], "%s %s", kind, field.Key)
			assert.Equal(t, field.Type == domain.FieldSecret, field.Secret, field.Key)
		}

		// What is not entered is left out, and still makes a config.
		least := map[string]any{}

		for _, field := range manifest.ConfigSchema {
			if field.Required {
				least[field.Key] = example.config[field.Key]
			}
		}

		raw, err = json.Marshal(least)
		require.NoError(t, err)
		require.NoError(t, plugin.ValidateConfig(raw), kind)
	}
}

// Every plugin that comes along can do what the dashboard has for all of them.
func TestWhatTheyBring(t *testing.T) {
	t.Parallel()

	registry := plugintest.Registry(t)

	var orders []int

	for _, manifest := range registry.Manifests() {
		assert.Equal(t, domain.PluginBuiltin, manifest.Source)
		require.NotNil(t, manifest.NavItem, manifest.ID)
		assert.Equal(t, "/"+manifest.ID, manifest.Page())
		assert.NotEmpty(t, manifest.WidgetSpecs, manifest.ID)

		orders = append(orders, manifest.NavItem.Order)

		for _, capability := range []domain.PluginCapability{
			domain.CapabilityPoll, domain.CapabilitySignals, domain.CapabilitySearch, domain.CapabilityEmbeds, domain.CapabilityBadges,
		} {
			assert.True(t, manifest.Has(capability), "%s %s", manifest.ID, capability)
		}

		for _, spec := range manifest.EmbedSpecs {
			assert.NotEmpty(t, spec.Section, "%s is where it was before", spec.Kind)
		}

		plugin, _ := registry.Plugin(manifest.ID)
		_, ok := plugin.(ports.ConnectorEndpoint)
		assert.True(t, ok, "%s says where its credentials go", manifest.ID)
	}

	assert.True(t, slices.IsSorted(orders))

	for kind, owner := range map[domain.EmbedKind]string{
		"proxmox_overview": "proxmox", "tailscale_overview": "tailscale", "grafana_alerts": "grafana", "grafana_metric": "grafana",
		"cliproxy_overview": "cliproxy",
	} {
		found, ok := registry.OwnerOfEmbed(kind)
		assert.True(t, ok, kind)
		assert.Equal(t, owner, found)
	}
}
