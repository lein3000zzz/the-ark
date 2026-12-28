// Package tailscale connects to a tailnet through the API of its control server.
package tailscale

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	defaultBaseURL = "https://api.tailscale.com"
	apiPath        = "/api/v2"

	authOAuth  = "oauth"
	authAPIKey = "api_key"

	defaultWarnDays = 14
	minWarnDays     = 1
	maxWarnDays     = 90

	maxTailnet = 253
)

var (
	_ ports.ConnectorPlugin   = (*Driver)(nil)
	_ ports.ConnectorEndpoint = (*Driver)(nil)
	_ ports.SignalExtractor   = (*Driver)(nil)
	_ ports.EmbedSanitizer    = (*Driver)(nil)
	_ ports.BadgeRenderer     = (*Driver)(nil)

	// tailnetName is -, a domain, an organisation, or the mail address of a single user. It
	// becomes part of a path, so it must not be able to lead anywhere else.
	tailnetName = regexp.MustCompile(`^(?:-|[A-Za-z0-9](?:[A-Za-z0-9.@_+-]*[A-Za-z0-9])?)$`)
)

// Driver talks to the API of Tailscale, or of a control server that has the same one.
type Driver struct {
	client *rest.Client
	tokens *tokens
	now    func() time.Time
}

// New returns a Driver, whose connections go through a proxy if there is one.
func New(proxy *url.URL) *Driver {
	return &Driver{client: rest.NewClient(proxy, false), tokens: newTokens(), now: time.Now}
}

type config struct {
	Tailnet        string `json:"tailnet"`
	AuthMode       string `json:"auth_mode"`
	BaseURL        string `json:"base_url"`
	ExpiryWarnDays *int   `json:"expiry_warn_days"`
}

func (c config) warnDays() int {
	if c.ExpiryWarnDays == nil {
		return defaultWarnDays
	}

	return *c.ExpiryWarnDays
}

type secret struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	APIKey       string `json:"api_key"`
}

// mode is what the credentials are for.
func (s secret) mode() string {
	if s.APIKey != "" {
		return authAPIKey
	}

	return authOAuth
}

func parseConfig(raw json.RawMessage) (config, error) {
	var cfg config
	if err := rest.Decode(raw, "config", &cfg); err != nil {
		return config{}, err
	}

	if len(cfg.Tailnet) > maxTailnet || !tailnetName.MatchString(cfg.Tailnet) {
		return config{}, domain.Invalid(
			"tailnet must be the tailnet's name, such as example.com, or - for the one the credentials belong to")
	}

	switch cfg.AuthMode {
	case "":
		cfg.AuthMode = authOAuth
	case authOAuth, authAPIKey:
	default:
		return config{}, domain.Invalid("auth_mode must be one of oauth and api_key")
	}

	if cfg.BaseURL == "" {
		cfg.BaseURL = defaultBaseURL
	}

	var err error
	if cfg.BaseURL, err = rest.BaseURL(cfg.BaseURL); err != nil {
		return config{}, err
	}

	if days := cfg.warnDays(); days < minWarnDays || days > maxWarnDays {
		return config{}, domain.Invalid("expiry_warn_days must be from %d to %d", minWarnDays, maxWarnDays)
	}

	return cfg, nil
}

func parseSecret(raw json.RawMessage) (secret, error) {
	var given secret
	if err := rest.Decode(raw, "secret", &given); err != nil {
		return secret{}, err
	}

	if given.APIKey != "" {
		if given.ClientID != "" || given.ClientSecret != "" {
			return secret{}, domain.Invalid("enter either an API key or an OAuth client, not both")
		}

		return given, rest.Credential("api_key", given.APIKey)
	}

	if given == (secret{}) {
		return secret{}, domain.Invalid("client_id and client_secret are needed, or api_key")
	}

	if err := rest.Credential("client_id", given.ClientID); err != nil {
		return secret{}, err
	}

	return given, rest.Credential("client_secret", given.ClientSecret)
}

// ValidateConfig wants the tailnet.
func (d *Driver) ValidateConfig(raw json.RawMessage) error {
	_, err := parseConfig(raw)

	return err
}

// ValidateSecret wants an OAuth client or an API key. Which of them is right depends on the
// config, and is checked when they are used.
func (d *Driver) ValidateSecret(raw json.RawMessage) error {
	_, err := parseSecret(raw)

	return err
}

// Endpoint is the address, the tailnet and the kind of credentials.
func (d *Driver) Endpoint(raw json.RawMessage) string {
	cfg, err := parseConfig(raw)
	if err != nil {
		// Something that cannot be read leads nowhere else than itself.
		return string(raw)
	}

	return fmt.Sprintf("%s tailnet=%s auth_mode=%s", cfg.BaseURL, cfg.Tailnet, cfg.AuthMode)
}

// Test counts the devices.
func (d *Driver) Test(ctx context.Context, rawConfig, rawSecret json.RawMessage) (ports.TestResult, error) {
	cfg, given, err := open(rawConfig, rawSecret)
	if err != nil {
		return ports.TestResult{}, err
	}

	found, latency, err := d.devices(ctx, cfg, given)
	if err != nil {
		return ports.TestResult{}, err
	}

	return ports.TestResult{Message: "Tailnet with " + rest.Count(len(found), "device"), LatencyMS: latency}, nil
}

func open(rawConfig, rawSecret json.RawMessage) (config, secret, error) {
	cfg, err := parseConfig(rawConfig)
	if err != nil {
		return config{}, secret{}, err
	}

	given, err := parseSecret(rawSecret)
	if err != nil {
		return config{}, secret{}, err
	}

	if given.mode() != cfg.AuthMode {
		return config{}, secret{}, domain.Invalid(
			"the saved credentials are for %s, but the connector uses %s: enter them again", given.mode(), cfg.AuthMode)
	}

	return cfg, given, nil
}

// devices lists what is on the tailnet, and says how long that took. A token that was refused
// may have been revoked before its time, so it is worth another one, once.
func (d *Driver) devices(ctx context.Context, cfg config, given secret) ([]apiDevice, *int, error) {
	bearer, cached, err := d.bearer(ctx, cfg, given)
	if err != nil {
		return nil, nil, err
	}

	found, latency, err := d.list(ctx, cfg, bearer)
	if !cached || !rest.IsStatus(err, http.StatusUnauthorized) {
		return found, latency, err
	}

	d.tokens.drop(cfg, given, bearer)

	if bearer, _, err = d.bearer(ctx, cfg, given); err != nil {
		return nil, nil, err
	}

	return d.list(ctx, cfg, bearer)
}

func (d *Driver) list(ctx context.Context, cfg config, bearer string) ([]apiDevice, *int, error) {
	var answer struct {
		Devices *[]apiDevice `json:"devices"`
	}

	start := time.Now()

	err := d.client.Do(ctx, rest.Request{
		Method:        http.MethodGet,
		URL:           cfg.BaseURL + apiPath + "/tailnet/" + url.PathEscape(cfg.Tailnet) + "/devices?fields=all",
		Authorization: "Bearer " + bearer,
		Secrets:       []string{bearer},
	}, &answer)
	if err != nil {
		return nil, nil, fmt.Errorf("list devices: %w", err)
	}

	if answer.Devices == nil {
		return nil, nil, fmt.Errorf("list devices: %w", errNoDevices)
	}

	return *answer.Devices, rest.Milliseconds(start), nil
}
