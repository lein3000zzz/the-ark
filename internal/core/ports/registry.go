package ports

import (
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// PluginRegistry holds the plugins there are. They may come and go while it is in use.
type PluginRegistry struct {
	mu      sync.RWMutex
	plugins map[string]registered
	// order has the IDs, the first that was registered first.
	order []string
	// widgets and embeds say which plugin brings a kind.
	widgets map[domain.WidgetKind]string
	embeds  map[domain.EmbedKind]string
}

type registered struct {
	plugin Plugin
	// manifest is what it said when it was registered, after it was checked.
	manifest domain.PluginManifest
}

// NewPluginRegistry returns a registry of the plugins.
func NewPluginRegistry(plugins ...Plugin) (*PluginRegistry, error) {
	registry := &PluginRegistry{
		plugins: map[string]registered{}, widgets: map[domain.WidgetKind]string{}, embeds: map[domain.EmbedKind]string{},
	}

	for _, plugin := range plugins {
		if err := registry.Register(plugin); err != nil {
			return nil, err
		}
	}

	return registry, nil
}

// Register adds a plugin, unless something is wrong with its manifest, or with it another plugin or
// The Ark itself already has the name of something it brings.
func (r *PluginRegistry) Register(plugin Plugin) error {
	var given domain.PluginManifest
	if err := Guarded("without a manifest", func() { given = plugin.Manifest() }); err != nil {
		return fmt.Errorf("register: %w", err)
	}

	manifest, err := given.Normalize()
	if err != nil {
		return fmt.Errorf("register plugin %q: %w", given.ID, err)
	}

	if err := fulfills(plugin, manifest); err != nil {
		return fmt.Errorf("register plugin %q: %w", manifest.ID, err)
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.free(manifest); err != nil {
		return fmt.Errorf("register plugin %q: %w", manifest.ID, err)
	}

	r.plugins[manifest.ID] = registered{plugin: plugin, manifest: manifest}
	r.order = append(r.order, manifest.ID)

	for _, spec := range manifest.WidgetSpecs {
		r.widgets[spec.Kind] = manifest.ID
	}

	for _, spec := range manifest.EmbedSpecs {
		r.embeds[spec.Kind] = manifest.ID
	}

	return nil
}

// free says whether nobody else has the names in a manifest.
func (r *PluginRegistry) free(manifest domain.PluginManifest) error {
	if _, taken := r.plugins[manifest.ID]; taken {
		return domain.Invalid("there is one with that id already")
	}

	for _, spec := range manifest.WidgetSpecs {
		if _, taken := r.widgets[spec.Kind]; taken || spec.Kind.Core() {
			return domain.Invalid("there are widgets of the kind %q already", spec.Kind)
		}
	}

	for _, spec := range manifest.EmbedSpecs {
		if _, taken := r.embeds[spec.Kind]; taken || spec.Kind.Core() {
			return domain.Invalid("there are embeds of the kind %q already", spec.Kind)
		}
	}

	for _, other := range r.plugins {
		if manifest.NavItem != nil && other.manifest.NavItem != nil && manifest.Page() == other.manifest.Page() {
			return domain.Invalid("the page %s belongs to another plugin", manifest.Page())
		}
	}

	return nil
}

func is[T any](plugin Plugin) bool {
	_, ok := plugin.(T)

	return ok
}

// fulfills says whether a plugin has what it takes for what it claims.
func fulfills(plugin Plugin, manifest domain.PluginManifest) error {
	switch {
	case manifest.Category == domain.PluginConnector && !is[ConnectorPlugin](plugin):
		return domain.Invalid("it is no connector")
	case manifest.Category == domain.PluginAlertChannel && !is[AlertChannelPlugin](plugin):
		return domain.Invalid("it is no channel for alerts")
	}

	able := map[domain.PluginCapability]bool{
		domain.CapabilityPoll:      is[ConnectorPlugin](plugin),
		domain.CapabilitySearch:    is[ConnectorPlugin](plugin),
		domain.CapabilitySignals:   is[SignalExtractor](plugin),
		domain.CapabilityActions:   is[ActionExecutor](plugin),
		domain.CapabilityQueries:   is[QueryExecutor](plugin),
		domain.CapabilityEmbeds:    is[EmbedSanitizer](plugin),
		domain.CapabilityBadges:    is[BadgeRenderer](plugin),
		domain.CapabilityUIBlocks:  is[UIProvider](plugin),
		domain.CapabilityAlertSend: is[AlertChannelPlugin](plugin),
	}

	for _, capability := range manifest.Capabilities {
		if !able[capability] {
			return domain.Invalid("it claims the capability %q, but does not have it", capability)
		}
	}

	return nil
}

// Unregister removes a plugin, and says whether it was there. A call to it that is in progress goes on.
// What was made with it stays stored, and works again once it is back.
func (r *PluginRegistry) Unregister(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.plugins[id]; !ok {
		return false
	}

	delete(r.plugins, id)

	r.order = slices.DeleteFunc(r.order, func(other string) bool { return other == id })
	maps.DeleteFunc(r.widgets, func(_ domain.WidgetKind, owner string) bool { return owner == id })
	maps.DeleteFunc(r.embeds, func(_ domain.EmbedKind, owner string) bool { return owner == id })

	return true
}

func (r *PluginRegistry) get(id string) (registered, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entry, ok := r.plugins[id]

	return entry, ok
}

// Plugin returns a plugin by its ID.
func (r *PluginRegistry) Plugin(id string) (Plugin, bool) {
	entry, ok := r.get(id)

	return entry.plugin, ok
}

// Manifest returns what a plugin said about itself. Nobody may change what is in it.
func (r *PluginRegistry) Manifest(id string) (domain.PluginManifest, bool) {
	entry, ok := r.get(id)

	return entry.manifest, ok
}

// Manifests returns those of all plugins, the first that was registered first.
func (r *PluginRegistry) Manifests() []domain.PluginManifest {
	r.mu.RLock()
	defer r.mu.RUnlock()

	manifests := make([]domain.PluginManifest, len(r.order))
	for i, id := range r.order {
		manifests[i] = r.plugins[id].manifest
	}

	return manifests
}

// Connector returns the plugin for a kind of connector, if there is one.
func (r *PluginRegistry) Connector(kind domain.ConnectorKind) (ConnectorPlugin, bool) {
	entry, ok := r.get(string(kind))
	if !ok || entry.manifest.Category != domain.PluginConnector {
		return nil, false
	}

	plugin, ok := entry.plugin.(ConnectorPlugin)

	return plugin, ok
}

// ConnectorKinds lists the kinds that there is a plugin for.
func (r *PluginRegistry) ConnectorKinds() []domain.ConnectorKind {
	kinds := []domain.ConnectorKind{}

	for _, manifest := range r.Manifests() {
		if manifest.Category == domain.PluginConnector {
			kinds = append(kinds, domain.ConnectorKind(manifest.ID))
		}
	}

	return kinds
}

// AlertChannel returns a plugin that tells people something, if there is one with that ID.
func (r *PluginRegistry) AlertChannel(id string) (AlertChannelPlugin, bool) {
	entry, ok := r.get(id)
	if !ok || entry.manifest.Category != domain.PluginAlertChannel {
		return nil, false
	}

	plugin, ok := entry.plugin.(AlertChannelPlugin)

	return plugin, ok
}

// OwnerOfWidget returns the ID of the plugin that brings a kind of widget.
func (r *PluginRegistry) OwnerOfWidget(kind domain.WidgetKind) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	owner, ok := r.widgets[kind]

	return owner, ok
}

// OwnerOfEmbed returns the ID of the plugin that brings a kind of embed.
func (r *PluginRegistry) OwnerOfEmbed(kind domain.EmbedKind) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	owner, ok := r.embeds[kind]

	return owner, ok
}

// WidgetSpec describes a kind of widget that a plugin brings.
func (r *PluginRegistry) WidgetSpec(kind domain.WidgetKind) (domain.WidgetSpec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, spec := range r.plugins[r.widgets[kind]].manifest.WidgetSpecs {
		if spec.Kind == kind {
			return spec, true
		}
	}

	return domain.WidgetSpec{}, false
}

// EmbedSpec describes a kind of embed that a plugin brings.
func (r *PluginRegistry) EmbedSpec(kind domain.EmbedKind) (domain.EmbedSpec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, spec := range r.plugins[r.embeds[kind]].manifest.EmbedSpecs {
		if spec.Kind == kind {
			return spec, true
		}
	}

	return domain.EmbedSpec{}, false
}

// Capable returns a plugin as something that it can do, if it says so and can.
func Capable[T any](r *PluginRegistry, id string, capability domain.PluginCapability) (able T, ok bool) {
	entry, ok := r.get(id)
	if !ok || !entry.manifest.Has(capability) {
		return able, false
	}

	able, ok = entry.plugin.(T)

	return able, ok
}
