package ports_test

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
	"github.com/lein3000zzz/the-ark/internal/memstore"
)

// altered is a plugin that says something else about itself.
type altered struct {
	*memstore.Driver

	change func(*domain.PluginManifest)
}

func (a altered) Manifest() domain.PluginManifest {
	manifest := a.Driver.Manifest()
	a.change(&manifest)

	return manifest
}

func TestRegistry(t *testing.T) {
	t.Parallel()

	acme, other := memstore.NewDriver("acme"), memstore.NewDriver("other")
	registry, err := ports.NewPluginRegistry(other, acme)
	require.NoError(t, err)

	plugin, ok := registry.Plugin("acme")
	assert.True(t, ok)
	assert.Same(t, acme, plugin)

	connector, ok := registry.Connector("acme")
	assert.True(t, ok)
	assert.Same(t, acme, connector)

	_, ok = registry.AlertChannel("acme")
	assert.False(t, ok, "it is a connector")

	assert.Equal(t, []domain.ConnectorKind{"other", "acme"}, registry.ConnectorKinds())
	assert.Len(t, registry.Manifests(), 2)

	owner, ok := registry.OwnerOfWidget("acme_overview")
	assert.True(t, ok)
	assert.Equal(t, "acme", owner)

	owner, ok = registry.OwnerOfEmbed("other_overview")
	assert.True(t, ok)
	assert.Equal(t, "other", owner)

	widget, ok := registry.WidgetSpec("acme_overview")
	assert.True(t, ok)
	assert.Equal(t, 1, widget.DefaultColSpan)

	embed, ok := registry.EmbedSpec("acme_overview")
	assert.True(t, ok)
	assert.True(t, embed.NeedsSource)

	_, ok = ports.Capable[ports.EmbedSanitizer](registry, "acme", domain.CapabilityEmbeds)
	assert.True(t, ok)
	_, ok = ports.Capable[ports.EmbedSanitizer](registry, "acme", domain.CapabilityActions)
	assert.False(t, ok, "it does not claim that")

	assert.True(t, registry.Unregister("acme"))
	assert.False(t, registry.Unregister("acme"))

	for name, there := range map[string]func() bool{
		"plugin":    func() bool { _, ok := registry.Plugin("acme"); return ok },
		"manifest":  func() bool { _, ok := registry.Manifest("acme"); return ok },
		"connector": func() bool { _, ok := registry.Connector("acme"); return ok },
		"widget":    func() bool { _, ok := registry.WidgetSpec("acme_overview"); return ok },
		"embed":     func() bool { _, ok := registry.EmbedSpec("acme_overview"); return ok },
		"its owner": func() bool { _, ok := registry.OwnerOfEmbed("acme_overview"); return ok },
	} {
		assert.False(t, there(), name)
	}

	require.NoError(t, registry.Register(acme), "it may come back")
}

func TestRegistryRefuses(t *testing.T) {
	t.Parallel()

	for name, change := range map[string]func(*domain.PluginManifest){
		"no id":                         func(m *domain.PluginManifest) { m.ID = "" },
		"an id with a path":             func(m *domain.PluginManifest) { m.ID = "../acme" },
		"an id that is taken":           func(m *domain.PluginManifest) { m.ID = "first" },
		"an id of the core":             func(m *domain.PluginManifest) { m.ID = "auth" },
		"no name":                       func(m *domain.PluginManifest) { m.Name = "" },
		"an odd category":               func(m *domain.PluginManifest) { m.Category = "theme" },
		"an odd source":                 func(m *domain.PluginManifest) { m.Source = "" },
		"a channel that cannot send":    func(m *domain.PluginManifest) { m.Category = domain.PluginAlertChannel },
		"a capability it lacks":         func(m *domain.PluginManifest) { m.Capabilities = append(m.Capabilities, domain.CapabilityQueries) },
		"an unknown capability":         func(m *domain.PluginManifest) { m.Capabilities = append(m.Capabilities, "fly") },
		"embeds without the capability": func(m *domain.PluginManifest) { m.Capabilities = m.Capabilities[:2] },
		"a widget of the core":          func(m *domain.PluginManifest) { m.WidgetSpecs[0].Kind = domain.WidgetBookmarks },
		"a widget of another":           func(m *domain.PluginManifest) { m.WidgetSpecs[0].Kind = "first_overview" },
		"an embed of the core":          func(m *domain.PluginManifest) { m.EmbedSpecs[0].Kind = domain.EmbedSystemHealth },
		"an embed of another":           func(m *domain.PluginManifest) { m.EmbedSpecs[0].Kind = "first_overview" },
		"an embed about nothing":        func(m *domain.PluginManifest) { m.EmbedSpecs[0].NeedsSource = false },
		"a page of another":             func(m *domain.PluginManifest) { m.NavItem.Slug = "first" },
		"a page of the dashboard":       func(m *domain.PluginManifest) { m.NavItem.Slug = "settings" },
		"a secret in the config":        func(m *domain.PluginManifest) { m.ConfigSchema[0].Type = domain.FieldSecret },
		"a field twice":                 func(m *domain.PluginManifest) { m.ConfigSchema[1].Key = m.ConfigSchema[0].Key },
		"a select without options":      func(m *domain.PluginManifest) { m.ConfigSchema[1].Type = domain.FieldSelect },
		"a switch that is a text":       func(m *domain.PluginManifest) { m.EmbedSpecs[0].ConfigFields[0].Type = domain.FieldString },
		"a section for a stranger": func(m *domain.PluginManifest) {
			m.Source, m.EmbedSpecs[0].Section = domain.PluginExternal, "first"
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			registry, err := ports.NewPluginRegistry(memstore.NewDriver("first"))
			require.NoError(t, err)

			require.Error(t, registry.Register(altered{Driver: memstore.NewDriver("acme"), change: change}))
			assert.Len(t, registry.Manifests(), 1, "nothing of it stays")

			_, ok := registry.OwnerOfWidget("acme_overview")
			assert.False(t, ok)
		})
	}

	registry, err := ports.NewPluginRegistry()
	require.NoError(t, err)
	require.Error(t, registry.Register(nil))
}

// What a plugin does with its own manifest later changes nothing.
func TestManifestsAreCopies(t *testing.T) {
	t.Parallel()

	manifest := memstore.NewDriver("acme").Manifest()
	registry, err := ports.NewPluginRegistry(altered{
		Driver: memstore.NewDriver("acme"), change: func(m *domain.PluginManifest) { *m = manifest },
	})
	require.NoError(t, err)

	manifest.WidgetSpecs[0].Title, manifest.NavItem.Slug, manifest.Capabilities[0] = "changed", "changed", "changed"

	known, _ := registry.Manifest("acme")
	assert.Equal(t, "Overview", known.WidgetSpecs[0].Title)
	assert.Equal(t, "acme", known.NavItem.Slug)
	assert.Equal(t, domain.CapabilityPoll, known.Capabilities[0])
}

func TestRegistryWhilePluginsComeAndGo(t *testing.T) {
	t.Parallel()

	registry, err := ports.NewPluginRegistry(memstore.NewDriver("steady"))
	require.NoError(t, err)

	var group sync.WaitGroup

	for i := range 8 {
		id := fmt.Sprintf("plugin%d", i)

		group.Go(func() {
			for range 50 {
				if assert.NoError(t, registry.Register(memstore.NewDriver(domain.ConnectorKind(id)))) {
					assert.True(t, registry.Unregister(id))
				}
			}
		})
		group.Go(func() {
			for range 50 {
				_, ok := registry.EmbedSpec("steady_overview")
				assert.True(t, ok)
				assert.NotEmpty(t, registry.Manifests())

				if plugin, ok := registry.Connector(domain.ConnectorKind(id)); ok {
					assert.Error(t, plugin.ValidateConfig(json.RawMessage(`{}`)))
				}
			}
		})
	}

	group.Wait()
	assert.Equal(t, []domain.ConnectorKind{"steady"}, registry.ConnectorKinds())
}

func TestGuarded(t *testing.T) {
	t.Parallel()

	require.NoError(t, ports.Guarded("acme", func() {}))
	require.ErrorContains(t, ports.Guarded("acme", func() { panic("odd") }), "plugin acme panicked: odd")
}
