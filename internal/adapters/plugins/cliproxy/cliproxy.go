// Package cliproxy connects to CLIProxyAPI through its management API: the accounts it uses, what
// is left of their quotas, the models they serve, and how many requests go through it. If the
// connector allows it, it also looks after the proxy.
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

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// managementPath is where versions up to now have their management API. It is going to go away in
	// favour of the newer one, so whatever is read there is looked for in both places.
	managementPath = "/v0/management"
	// newManagementPath is where newer versions have all of it.
	newManagementPath = "/v8/management"

	versionHeader = "X-CPA-VERSION"
)

var (
	_ ports.ConnectorPlugin   = (*Driver)(nil)
	_ ports.ConnectorEndpoint = (*Driver)(nil)
	_ ports.SignalExtractor   = (*Driver)(nil)
	_ ports.EmbedSanitizer    = (*Driver)(nil)
	_ ports.BadgeRenderer     = (*Driver)(nil)
	_ ports.ActionExecutor    = (*Driver)(nil)
	_ ports.ActionDescriber   = (*Driver)(nil)
	_ ports.QueryExecutor     = (*Driver)(nil)

	errNotProxy = errors.New("this is not the management API of CLIProxyAPI: check the address")
	errTooOld   = errors.New("this version of the proxy cannot do that")
)

// Driver talks to CLIProxyAPI.
type Driver struct {
	clients *rest.Clients
	refused *refusals
	quotas  *quotaCache
	models  *modelCache
	latest  *versionCache
	now     func() time.Time
}

// New returns a Driver, whose connections go through a proxy if there is one.
func New(proxy *url.URL) *Driver {
	return &Driver{
		clients: rest.NewClients(proxy), refused: newRefusals(), quotas: newQuotaCache(), models: newModelCache(),
		latest: newVersionCache(), now: time.Now,
	}
}

type config struct {
	BaseURL       string `json:"base_url"`
	TLSSkipVerify bool   `json:"tls_skip_verify"`
	// AllowManagementActions is off unless it says otherwise, as in configs from before it.
	AllowManagementActions bool `json:"allow_management_actions"`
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

// Endpoint is the address and whether its certificate is checked. What may be done there says
// nothing about who gets the key.
func (d *Driver) Endpoint(raw json.RawMessage) string {
	cfg, err := parseConfig(raw)
	if err != nil {
		// Something that cannot be read leads nowhere else than itself.
		return string(raw)
	}

	return fmt.Sprintf("%s tls_skip_verify=%t", cfg.BaseURL, cfg.TLSSkipVerify)
}

// ManagementAllowed says whether the config has management actions turned on.
func (d *Driver) ManagementAllowed(raw json.RawMessage) bool {
	cfg, err := parseConfig(raw)

	return err == nil && cfg.AllowManagementActions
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

// noRoute says whether an answer means that this version of the proxy has no such address. When it
// has, and does not know what it was asked about, it says so in JSON.
func noRoute(err error) bool {
	var status *rest.StatusError
	if !errors.As(err, &status) || status.Code != http.StatusNotFound {
		return false
	}

	var body struct {
		Error string `json:"error"`
	}

	return json.Unmarshal(status.Body, &body) != nil || body.Error == ""
}

// either sends a request to where newer versions have something or, if there is nothing, to where
// older ones do. An empty path is one that those versions do not have.
func (s *session) either(ctx context.Context, method, newer, older string, body, into any) error {
	for _, path := range []string{newer, older} {
		if path == "" {
			continue
		}

		request := s.request(method, path)
		request.JSON = body

		if err := s.client.Do(ctx, request, into); !noRoute(err) {
			return err
		}
	}

	return errTooOld
}

// first asks the one question that decides whether to ask the others: the proxy shuts out an
// address for half an hour after five wrong keys, which must not all be spent on one poll. The
// question may be in several places, as a place that does not exist takes no key. It returns the
// version, if the proxy says so.
func (d *Driver) first(ctx context.Context, s *session, paths []string, into any) (version string, latency *int, err error) {
	var (
		header = http.Header{}
		start  time.Time
	)

	for _, path := range paths {
		start = time.Now()
		request := s.request(http.MethodGet, path)
		request.Header = header

		if err = s.client.Do(ctx, request, into); !noRoute(err) {
			break
		}
	}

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

// listing is what the proxy answers first.
type listing struct {
	files []authFile
	// known says whether the files could be read. If not, failure says why.
	known   bool
	failure error
	version string
	latency *int
}

// begin opens a session with the list of accounts, which takes the management key. A list that the
// proxy cannot make is no error, as the rest of it may well work.
func (d *Driver) begin(ctx context.Context, cfg, secret json.RawMessage) (*session, listing, error) {
	s, err := d.open(cfg, secret)
	if err != nil {
		return nil, listing{}, err
	}

	if until, paused := d.refused.get(s); paused {
		return nil, listing{}, fmt.Errorf("the management key was not accepted. It is tried again at %s UTC, as the proxy "+
			"shuts out an address after five wrong ones: enter the right one, or test the connection to try now",
			until.UTC().Format("15:04"))
	}

	var (
		found listing
		list  struct {
			Files *[]authFile `json:"files"`
		}
		failure *rest.StatusError
	)

	found.version, found.latency, err = d.first(ctx, s,
		[]string{managementPath + "/auth-files", newManagementPath + "/credentials"}, &list)

	switch {
	case errors.As(err, &failure) && failure.Code >= http.StatusInternalServerError:
		found.failure = err
	case err != nil:
		return nil, listing{}, err
	case list.Files == nil:
		return nil, listing{}, errNotProxy
	default:
		found.files, found.known = *list.Files, true
	}

	return s, found, nil
}

// Test asks for the accounts, which takes the management key, and for a setting.
func (d *Driver) Test(ctx context.Context, cfg, secret json.RawMessage) (ports.TestResult, error) {
	s, err := d.open(cfg, secret)
	if err != nil {
		return ports.TestResult{}, err
	}

	var answer map[string]any

	version, latency, err := d.first(ctx, s, []string{
		switchPlaces[ProxyUsageStatistics].older, newManagementPath + "/credentials?page=1&page_size=1",
	}, &answer)
	if err != nil {
		return ports.TestResult{}, err
	}

	enabled, ok := answer["usage-statistics-enabled"].(bool)

	if _, listed := answer["files"]; listed {
		if value := s.fetchSwitch(ctx, ProxyUsageStatistics); value != nil {
			enabled, ok = *value, true
		}
	}

	if !ok {
		return ports.TestResult{}, errNotProxy
	}

	statistics := "off"
	if enabled {
		statistics = "on"
	}

	return ports.TestResult{
		Message:   strings.TrimSpace("CLIProxyAPI "+version) + ", which accepts the key, with usage statistics " + statistics,
		LatencyMS: latency,
	}, nil
}
