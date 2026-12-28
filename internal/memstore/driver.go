package memstore

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

var (
	_ ports.ConnectorPlugin   = (*Driver)(nil)
	_ ports.ConnectorEndpoint = (*Driver)(nil)
	_ ports.EmbedSanitizer    = (*Driver)(nil)
)

// Driver is a connector plugin that says what a test tells it to. Its config has a url and a
// note, and its secret a token.
type Driver struct {
	kind domain.ConnectorKind

	mu      sync.Mutex
	poll    func(ctx context.Context) (ports.PollResult, error)
	configs []string
	secrets []string
}

// NewDriver returns a driver for a system that answers and is well.
func NewDriver(kind domain.ConnectorKind) *Driver {
	driver := &Driver{kind: kind}
	driver.Answer(func(context.Context) (ports.PollResult, error) {
		return ports.PollResult{Status: domain.StatusOK}, nil
	})

	return driver
}

// Answer sets what a poll and a test do from now on.
func (d *Driver) Answer(poll func(ctx context.Context) (ports.PollResult, error)) {
	d.mu.Lock()
	defer d.mu.Unlock()

	d.poll = poll
}

// Received returns the configs and the secrets of the calls so far.
func (d *Driver) Received() (configs, secrets []string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	return append([]string(nil), d.configs...), append([]string(nil), d.secrets...)
}

type driverConfig struct {
	URL  string `json:"url"`
	Note string `json:"note"`
}

type driverSecret struct {
	Token string `json:"token"`
}

type driverPayload struct {
	Machines []string `json:"machines"`
}

func strict(raw json.RawMessage, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()

	return decoder.Decode(into)
}

// Manifest is that of a plugin for the kind that the driver was made for. It has a widget and an embed,
// whose names are the kind and _overview.
func (d *Driver) Manifest() domain.PluginManifest {
	manifest := BasicManifest(d.kind)
	manifest.Capabilities = append(manifest.Capabilities, domain.CapabilityEmbeds)
	manifest.WidgetSpecs = []domain.WidgetSpec{{Kind: domain.WidgetKind(d.kind + "_overview"), Title: "Overview", RequiresConnector: true}}
	manifest.EmbedSpecs = []domain.EmbedSpec{{
		Kind: domain.EmbedKind(d.kind + "_overview"), Title: "Overview", NeedsSource: true,
		ConfigFields: []domain.PluginField{{Key: domain.EmbedFieldShowNames, Label: "Show names", Type: domain.FieldBoolean}},
	}}

	return manifest
}

// BasicManifest is that of a plugin that can be read from, and no more.
func BasicManifest(kind domain.ConnectorKind) domain.PluginManifest {
	return domain.PluginManifest{
		ID: string(kind), Name: string(kind), Version: "1.0.0", Category: domain.PluginConnector, Source: domain.PluginBuiltin,
		Capabilities: []domain.PluginCapability{domain.CapabilityPoll, domain.CapabilitySearch},
		NavItem:      &domain.PluginNavItem{Slug: string(kind), Label: string(kind)},
		ConfigSchema: []domain.PluginField{
			{Key: "url", Label: "Address", Type: domain.FieldURL, Required: true}, {Key: "note", Label: "Note", Type: domain.FieldString},
		},
		SecretSchema: []domain.PluginField{{Key: "token", Label: "Token", Type: domain.FieldSecret, Required: true}},
	}
}

// ValidateEmbedConfig takes every config.
func (d *Driver) ValidateEmbedConfig(domain.EmbedKind, json.RawMessage, domain.EmbedConfig) error {
	return nil
}

// SanitizeEmbed counts the machines in a payload.
func (d *Driver) SanitizeEmbed(
	_ domain.EmbedKind, latest domain.Snapshot, _ []domain.Snapshot, _ json.RawMessage, _ domain.EmbedConfig,
) (domain.EmbedPluginView, error) {
	var payload driverPayload

	_ = json.Unmarshal(latest.Payload, &payload)

	data, err := json.Marshal(map[string]int{"machines": len(payload.Machines)})

	return domain.EmbedPluginView{Data: data}, err
}

// ValidateConfig wants a url.
func (d *Driver) ValidateConfig(raw json.RawMessage) error {
	var config driverConfig
	if err := strict(raw, &config); err != nil {
		return err
	}

	_, err := domain.NormalizeLink(config.URL)

	return err
}

// ValidateSecret wants a token.
func (d *Driver) ValidateSecret(raw json.RawMessage) error {
	var secret driverSecret
	if err := strict(raw, &secret); err != nil {
		return err
	}

	if secret.Token == "" {
		return domain.Invalid("a token is needed")
	}

	return nil
}

// Endpoint is the url.
func (d *Driver) Endpoint(cfg json.RawMessage) string {
	var config driverConfig

	_ = json.Unmarshal(cfg, &config)

	return config.URL
}

func (d *Driver) call(ctx context.Context, cfg, secret json.RawMessage) (ports.PollResult, error) {
	d.mu.Lock()
	d.configs = append(d.configs, string(cfg))
	d.secrets = append(d.secrets, string(secret))
	poll := d.poll
	d.mu.Unlock()

	return poll(ctx)
}

// Test does what a poll does.
func (d *Driver) Test(ctx context.Context, cfg, secret json.RawMessage) (ports.TestResult, error) {
	result, err := d.call(ctx, cfg, secret)

	return ports.TestResult{Message: "Test system 1.0", LatencyMS: result.LatencyMS}, err
}

// Poll does what Answer says.
func (d *Driver) Poll(ctx context.Context, cfg, secret json.RawMessage) (ports.PollResult, error) {
	return d.call(ctx, cfg, secret)
}

// SearchItems lists the machines in a payload.
func (d *Driver) SearchItems(snapshot json.RawMessage, connector domain.Connector) []domain.SearchItem {
	var payload driverPayload

	_ = json.Unmarshal(snapshot, &payload)

	var items []domain.SearchItem
	for _, machine := range payload.Machines {
		items = append(items, domain.SearchItem{
			Kind: "machine", Title: machine, Subtitle: connector.Name, URL: "/" + string(d.kind) + "?q=" + machine,
		})
	}

	return items
}
