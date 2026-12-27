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
	_ ports.ConnectorDriver   = (*Driver)(nil)
	_ ports.ConnectorEndpoint = (*Driver)(nil)
)

// Driver is a connector driver that says what a test tells it to. Its config has a url and a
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

// Kind is the kind the driver was made for.
func (d *Driver) Kind() domain.ConnectorKind { return d.kind }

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
