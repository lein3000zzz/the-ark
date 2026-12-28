package domain

import (
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
)

// MaxConnectors is how many connectors there can be.
const MaxConnectors = 50

// ConnectorKind is the system a connector talks to.
type ConnectorKind string

// The systems there are connectors for.
const (
	ConnectorProxmox   ConnectorKind = "proxmox"
	ConnectorTailscale ConnectorKind = "tailscale"
	ConnectorGrafana   ConnectorKind = "grafana"
	ConnectorCLIProxy  ConnectorKind = "cliproxy"
)

// ConnectorKinds lists them.
func ConnectorKinds() []ConnectorKind {
	return []ConnectorKind{ConnectorProxmox, ConnectorTailscale, ConnectorGrafana, ConnectorCLIProxy}
}

// Known says whether there is such a kind.
func (k ConnectorKind) Known() bool { return slices.Contains(ConnectorKinds(), k) }

// ErrConnectorFailed is wrapped with why a system did not answer, which is for the admin
// alone.
var ErrConnectorFailed = errors.New("the connector failed")

// Connector is one system The Ark reads from.
type Connector struct {
	ID      uuid.UUID
	Kind    ConnectorKind
	Name    string
	Enabled bool
	// Config is where the system is and what to read, without credentials.
	Config json.RawMessage
	// SealedSecret is the credentials, encrypted, or empty. It never leaves the server.
	SealedSecret    string
	PollIntervalSec int
	LastStatus      Status
	LastError       string
	LastPolledAt    *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// HasSecret says whether credentials are saved.
func (c Connector) HasSecret() bool { return c.SealedSecret != "" }

// Normalize returns the connector ready to be stored, or says what is wrong with it. What is
// in the config is up to the connector's driver.
func (c Connector) Normalize() (Connector, error) {
	if !c.Kind.Known() {
		return Connector{}, Invalid("the connector must be one of proxmox, tailscale, grafana and cliproxy")
	}

	var err error

	if c.Name, err = NormalizeName(c.Name); err != nil {
		return Connector{}, err
	}

	if c.PollIntervalSec == 0 {
		c.PollIntervalSec = DefaultConnectorIntervalSec
	}

	if err := validInterval(c.PollIntervalSec); err != nil {
		return Connector{}, err
	}

	if c.Config, err = normalizeObject(c.Config, "the connector's config"); err != nil {
		return Connector{}, err
	}

	return c, nil
}
