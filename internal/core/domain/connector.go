package domain

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

// MaxConnectors is how many connectors there can be.
const MaxConnectors = 50

// ConnectorKind is the system a connector talks to: the ID of the plugin that knows how.
type ConnectorKind string

// Valid says whether it can be the kind of a connector at all. Whether there is a plugin for it is up
// to the registry.
func (k ConnectorKind) Valid() bool { return ValidSlug(string(k)) }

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
// in the config is up to the connector's plugin.
func (c Connector) Normalize() (Connector, error) {
	if !c.Kind.Valid() {
		return Connector{}, Invalid("%q is not a kind of connector", c.Kind)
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
