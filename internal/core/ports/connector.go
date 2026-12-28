package ports

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// ConnectorDriver knows how to read from one kind of system. Adding a system to The Ark is
// writing one of these and registering it.
//
// A config and a secret are JSON objects whose fields are the driver's own. The secret is
// everything that must not be shown: it is stored encrypted and never leaves the server. The
// config is shown, exported and stored as it is.
type ConnectorDriver interface {
	Kind() domain.ConnectorKind

	// ValidateConfig says what is wrong with a config, with a domain.InvalidError. It has to
	// refuse fields it does not know, so that a credential in the wrong place is not stored in
	// the clear.
	ValidateConfig(raw json.RawMessage) error
	// ValidateSecret does the same for a secret. A driver that needs none accepts {}.
	ValidateSecret(raw json.RawMessage) error

	// Test tries the connection and says what is there.
	Test(ctx context.Context, cfg, secret json.RawMessage) (TestResult, error)
	// Poll reads the system once. An error means that it did not answer; one that answered but
	// is not well is a result with another status than ok.
	Poll(ctx context.Context, cfg, secret json.RawMessage) (PollResult, error)

	// SearchItems lists what can be found in the payload of a snapshot. The connector is the
	// one it is from, for the links to lead to it.
	SearchItems(snapshot json.RawMessage, connector domain.Connector) []domain.SearchItem
}

// ConnectorEndpoint is for drivers that can tell where a config leads. Saved credentials are
// dropped when that changes, so that they cannot be sent to a server they were not meant for.
// For a driver without it, any change to the config counts.
type ConnectorEndpoint interface {
	// Endpoint returns everything that decides who receives the credentials, such as the
	// address and whether its certificate is checked.
	Endpoint(cfg json.RawMessage) string
}

// ProxmoxPowerController is for a driver that can start and stop guests. Whether someone may, and
// has confirmed it, is checked before it is called.
type ProxmoxPowerController interface {
	// PowerAllowed says whether the config has power actions turned on.
	PowerAllowed(cfg json.RawMessage) bool
	// GuestName finds a guest in the payload of a snapshot, by everything but its name.
	GuestName(snapshot json.RawMessage, command domain.PowerCommand) (name string, known bool)
	// Power carries out a command and returns the ID of the task that does it.
	Power(ctx context.Context, cfg, secret json.RawMessage, command domain.PowerCommand) (upid string, err error)
}

// CLIProxyManager is for a driver that can look after a CLIProxyAPI. Whether someone may is checked
// before Manage is called.
//
// What they return has no credentials in it, whatever the proxy has written down.
type CLIProxyManager interface {
	// ManagementAllowed says whether the config has management actions turned on.
	ManagementAllowed(cfg json.RawMessage) bool
	// Manage carries out a command. A domain.InvalidError means that the proxy was asked for
	// something it does not have, such as an account that is gone. The outcome says which account it
	// was about also when it failed.
	Manage(ctx context.Context, cfg, secret json.RawMessage, command domain.ProxyCommand) (domain.ProxyOutcome, error)
	// Logs reads a part of the log.
	Logs(ctx context.Context, cfg, secret json.RawMessage, query domain.ProxyLogQuery) (domain.ProxyLogs, error)
	// ErrorLogs lists the files about requests that failed, the newest first.
	ErrorLogs(ctx context.Context, cfg, secret json.RawMessage) ([]domain.ProxyErrorLog, error)
	// ErrorLog reads one of them.
	ErrorLog(ctx context.Context, cfg, secret json.RawMessage, name string) (domain.ProxyErrorText, error)
}

// TestResult is how a connection that works looks.
type TestResult struct {
	// Message says what answered, such as its name and version.
	Message   string
	LatencyMS *int
}

// PollResult is what a system said.
type PollResult struct {
	Status domain.Status
	// Reason says why the status is not ok.
	Reason    string
	LatencyMS *int
	// Payload is a JSON object for the pages to show.
	Payload json.RawMessage
	// Samples are the numbers to keep over time. The latency is added to them by itself.
	Samples []domain.MetricSample
}

// ConnectorRegistry holds the drivers there are. It does not change once it is made.
type ConnectorRegistry struct {
	drivers map[domain.ConnectorKind]ConnectorDriver
}

// NewConnectorRegistry returns a registry of the drivers, of which each kind can have one.
func NewConnectorRegistry(drivers ...ConnectorDriver) (*ConnectorRegistry, error) {
	registry := &ConnectorRegistry{drivers: make(map[domain.ConnectorKind]ConnectorDriver, len(drivers))}

	for _, driver := range drivers {
		kind := driver.Kind()
		if !kind.Known() {
			return nil, fmt.Errorf("register connector: unknown kind %q", kind)
		}

		if _, taken := registry.drivers[kind]; taken {
			return nil, fmt.Errorf("register connector: two drivers for %q", kind)
		}

		registry.drivers[kind] = driver
	}

	return registry, nil
}

// Driver returns the driver for a kind, if there is one.
func (r *ConnectorRegistry) Driver(kind domain.ConnectorKind) (ConnectorDriver, bool) {
	driver, ok := r.drivers[kind]

	return driver, ok
}

// Kinds lists the kinds that have a driver.
func (r *ConnectorRegistry) Kinds() []domain.ConnectorKind {
	return slices.DeleteFunc(domain.ConnectorKinds(), func(kind domain.ConnectorKind) bool {
		_, ok := r.drivers[kind]

		return !ok
	})
}
