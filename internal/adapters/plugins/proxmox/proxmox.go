// Package proxmox connects to Proxmox VE: a whole cluster through any one of its nodes.
package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const apiPath = "/api2/json"

var (
	_ ports.ConnectorPlugin   = (*Driver)(nil)
	_ ports.ConnectorEndpoint = (*Driver)(nil)
	_ ports.SignalExtractor   = (*Driver)(nil)
	_ ports.EmbedSanitizer    = (*Driver)(nil)
	_ ports.BadgeRenderer     = (*Driver)(nil)
	_ ports.ActionExecutor    = (*Driver)(nil)
	_ ports.ActionDescriber   = (*Driver)(nil)

	// tokenID is user@realm!name. A slash or an equals sign would end it early.
	tokenID = regexp.MustCompile(`^[^\s:/!=]+@[A-Za-z][A-Za-z0-9._-]*![A-Za-z][A-Za-z0-9._-]*$`)

	taskID = regexp.MustCompile(`^UPID:[!-~]{1,250}$`)
)

// Driver talks to Proxmox VE.
type Driver struct{ clients *rest.Clients }

// New returns a Driver, whose connections go through a proxy if there is one.
func New(proxy *url.URL) *Driver {
	return &Driver{clients: rest.NewClients(proxy)}
}

type config struct {
	BaseURL           string `json:"base_url"`
	TLSSkipVerify     bool   `json:"tls_skip_verify"`
	AllowPowerActions bool   `json:"allow_power_actions"`
}

type secret struct {
	TokenID     string `json:"token_id"`
	TokenSecret string `json:"token_secret"`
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
	var token secret
	if err := rest.Decode(raw, "secret", &token); err != nil {
		return secret{}, err
	}

	if err := rest.Credential("token_id", token.TokenID); err != nil {
		return secret{}, err
	}

	if !tokenID.MatchString(token.TokenID) {
		return secret{}, domain.Invalid("token_id must look like user@realm!name")
	}

	if err := rest.Credential("token_secret", token.TokenSecret); err != nil {
		return secret{}, err
	}

	return token, nil
}

// ValidateConfig wants the address.
func (d *Driver) ValidateConfig(raw json.RawMessage) error {
	_, err := parseConfig(raw)

	return err
}

// ValidateSecret wants an API token.
func (d *Driver) ValidateSecret(raw json.RawMessage) error {
	_, err := parseSecret(raw)

	return err
}

// Endpoint is the address and whether its certificate is checked: without that check, anyone in
// between can be given the token.
func (d *Driver) Endpoint(raw json.RawMessage) string {
	cfg, err := parseConfig(raw)
	if err != nil {
		// Something that cannot be read leads nowhere else than itself.
		return string(raw)
	}

	return fmt.Sprintf("%s tls_skip_verify=%t", cfg.BaseURL, cfg.TLSSkipVerify)
}

// PowerAllowed says whether the config has power actions turned on.
func (d *Driver) PowerAllowed(raw json.RawMessage) bool {
	cfg, err := parseConfig(raw)

	return err == nil && cfg.AllowPowerActions
}

// session is a config and a secret, ready for requests.
type session struct {
	client *rest.Client
	config config
	token  secret
}

func (d *Driver) open(rawConfig, rawSecret json.RawMessage) (*session, error) {
	cfg, err := parseConfig(rawConfig)
	if err != nil {
		return nil, err
	}

	token, err := parseSecret(rawSecret)
	if err != nil {
		return nil, err
	}

	return &session{
		client: d.clients.For(cfg.TLSSkipVerify),
		config: cfg,
		token:  token,
	}, nil
}

func ask[T any](ctx context.Context, s *session, method, path string) (T, error) {
	var answer struct {
		Data T `json:"data"`
	}

	err := s.client.Do(ctx, rest.Request{
		Method:        method,
		URL:           s.config.BaseURL + apiPath + path,
		Authorization: "PVEAPIToken=" + s.token.TokenID + "=" + s.token.TokenSecret,
		Secrets:       []string{s.token.TokenSecret},
	}, &answer)
	if errors.Is(err, rest.ErrCertificate) {
		return answer.Data, fmt.Errorf("%w. Proxmox makes its own: give it a real one, or accept any certificate", err)
	}

	return answer.Data, err
}

type version struct {
	Version string `json:"version"`
	Release string `json:"release"`
	RepoID  string `json:"repoid"`
}

// Test asks for the version.
func (d *Driver) Test(ctx context.Context, cfg, secret json.RawMessage) (ports.TestResult, error) {
	s, err := d.open(cfg, secret)
	if err != nil {
		return ports.TestResult{}, err
	}

	start := time.Now()

	found, err := ask[version](ctx, s, http.MethodGet, "/version")
	if err != nil {
		return ports.TestResult{}, err
	}

	if found.Version == "" {
		return ports.TestResult{}, errors.New("this is not the API of Proxmox VE: check the address")
	}

	return ports.TestResult{
		Message:   fmt.Sprintf("Proxmox VE %s, release %s", found.Version, found.Release),
		LatencyMS: rest.Milliseconds(start),
	}, nil
}

// Power tells a node to do something with a guest, and returns the ID of the task.
func (d *Driver) Power(
	ctx context.Context, cfg, secret json.RawMessage, command PowerCommand,
) (string, error) {
	// Checked here too, as all of it goes into the path.
	if err := command.Validate(); err != nil {
		return "", err
	}

	s, err := d.open(cfg, secret)
	if err != nil {
		return "", err
	}

	if !s.config.AllowPowerActions {
		return "", errPowerOff
	}

	upid, err := ask[string](ctx, s, http.MethodPost, fmt.Sprintf("/nodes/%s/%s/%s/status/%s",
		url.PathEscape(command.Node), command.Kind, strconv.Itoa(command.VMID), command.Action))
	if err != nil {
		return "", err
	}

	// Goes into the audit log as it is, so it must not be just anything.
	if !taskID.MatchString(upid) {
		return "", errors.New("it did not say which task does this, so it may not have been done")
	}

	return upid, nil
}
