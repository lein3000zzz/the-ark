// Package cliproxy connects to CLIProxyAPI through its management API: the accounts it uses, what
// is left of their quotas, and how many requests go through it.
package cliproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// managementPath is where every version has its management API.
	managementPath = "/v0/management"
	// newManagementPath is where newer versions have more of it.
	newManagementPath = "/v8/management"

	versionHeader = "X-CPA-VERSION"
)

var (
	_ ports.ConnectorDriver   = (*Driver)(nil)
	_ ports.ConnectorEndpoint = (*Driver)(nil)

	errNotProxy = errors.New("this is not the management API of CLIProxyAPI: check the address")
)

// Driver talks to CLIProxyAPI.
type Driver struct {
	clients *rest.Clients
	refused *refusals
	quotas  *quotaCache
	now     func() time.Time
}

// New returns a Driver, whose connections go through a proxy if there is one.
func New(proxy *url.URL) *Driver {
	return &Driver{clients: rest.NewClients(proxy), refused: newRefusals(), quotas: newQuotaCache(), now: time.Now}
}

type config struct {
	BaseURL       string `json:"base_url"`
	TLSSkipVerify bool   `json:"tls_skip_verify"`
}

type secret struct {
	ManagementKey string `json:"management_key"`
}

func parseConfig(raw json.RawMessage) (config, error) {
	var cfg config
	if err := rest.Decode(raw, "config", &cfg); err != nil {
		return config{}, err
	}

	var err error
	if cfg.BaseURL, err = rest.BaseURL(cfg.BaseURL); err != nil {
		return config{}, err
	}

	return cfg, nil
}

func parseSecret(raw json.RawMessage) (secret, error) {
	var given secret
	if err := rest.Decode(raw, "secret", &given); err != nil {
		return secret{}, err
	}

	return given, rest.Credential("management_key", given.ManagementKey)
}

// Kind is cliproxy.
func (d *Driver) Kind() domain.ConnectorKind { return domain.ConnectorCLIProxy }

// ValidateConfig wants the address.
func (d *Driver) ValidateConfig(raw json.RawMessage) error {
	_, err := parseConfig(raw)

	return err
}

// ValidateSecret wants the management key.
func (d *Driver) ValidateSecret(raw json.RawMessage) error {
	_, err := parseSecret(raw)

	return err
}

// Endpoint is the address and whether its certificate is checked.
func (d *Driver) Endpoint(raw json.RawMessage) string {
	cfg, err := parseConfig(raw)
	if err != nil {
		// Something that cannot be read leads nowhere else than itself.
		return string(raw)
	}

	return fmt.Sprintf("%s tls_skip_verify=%t", cfg.BaseURL, cfg.TLSSkipVerify)
}

// session is a config and a secret, ready for requests.
type session struct {
	client *rest.Client
	config config
	key    string
	now    time.Time
	hider  hider
}

func (d *Driver) open(rawConfig, rawSecret json.RawMessage) (*session, error) {
	cfg, err := parseConfig(rawConfig)
	if err != nil {
		return nil, err
	}

	given, err := parseSecret(rawSecret)
	if err != nil {
		return nil, err
	}

	return &session{
		client: d.clients.For(cfg.TLSSkipVerify), config: cfg, key: given.ManagementKey, now: d.now(),
		hider: hider{given.ManagementKey},
	}, nil
}

func (s *session) request(method, path string) rest.Request {
	return rest.Request{
		Method:        method,
		URL:           s.config.BaseURL + path,
		Authorization: "Bearer " + s.key,
		Secrets:       []string{s.key},
	}
}

func (s *session) get(ctx context.Context, path string, into any) error {
	return s.client.Do(ctx, s.request(http.MethodGet, path), into)
}

// first asks the one question that decides whether to ask the others: the proxy shuts out an
// address for half an hour after five wrong keys, which must not all be spent on one poll. It
// returns the version, if the proxy says so.
func (d *Driver) first(ctx context.Context, s *session, path string, into any) (version string, latency *int, err error) {
	header, start := http.Header{}, time.Now()
	request := s.request(http.MethodGet, path)
	request.Header = header

	err = s.client.Do(ctx, request, into)

	switch {
	case rest.IsStatus(err, http.StatusUnauthorized):
		d.refused.add(s)

		return "", nil, fmt.Errorf("the management key was not accepted: %w", err)
	case rest.IsStatus(err, http.StatusNotFound):
		return "", nil, fmt.Errorf("its management API is off or somewhere else, which needs a management key in its settings: %w", err)
	case err != nil:
		return "", nil, err
	}

	d.refused.drop(s)

	return s.hider.clean(strings.TrimPrefix(header.Get(versionHeader), "v")), rest.Milliseconds(start), nil
}

// Test asks for a single setting, which takes the management key.
func (d *Driver) Test(ctx context.Context, cfg, secret json.RawMessage) (ports.TestResult, error) {
	s, err := d.open(cfg, secret)
	if err != nil {
		return ports.TestResult{}, err
	}

	var answer struct {
		Enabled *bool `json:"usage-statistics-enabled"`
	}

	version, latency, err := d.first(ctx, s, managementPath+"/usage-statistics-enabled", &answer)
	if err != nil {
		return ports.TestResult{}, err
	}

	if answer.Enabled == nil {
		return ports.TestResult{}, errNotProxy
	}

	statistics := "off"
	if *answer.Enabled {
		statistics = "on"
	}

	return ports.TestResult{
		Message:   strings.TrimSpace("CLIProxyAPI "+version) + ", which accepts the key, with usage statistics " + statistics,
		LatencyMS: latency,
	}, nil
}
