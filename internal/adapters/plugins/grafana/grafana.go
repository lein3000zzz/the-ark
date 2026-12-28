// Package grafana connects to Grafana: its alerts, its dashboards, and numbers from its data
// sources.
package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	maxQueries    = 12
	maxExpression = 4000
	maxTag        = 100
	maxSourceUID  = 100
	maxUnit       = 20
	maxLegend     = 200

	databaseOK = "ok"
)

var (
	_ ports.ConnectorPlugin   = (*Driver)(nil)
	_ ports.ConnectorEndpoint = (*Driver)(nil)
	_ ports.SignalExtractor   = (*Driver)(nil)
	_ ports.EmbedSanitizer    = (*Driver)(nil)
	_ ports.BadgeRenderer     = (*Driver)(nil)

	// queryID becomes a part of a metric's key.
	queryID = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

	errNotGrafana = errors.New("this is not the API of Grafana: check the address")
	errNoData     = errors.New("it answered without the data")
)

// Driver talks to Grafana.
type Driver struct {
	clients *rest.Clients
	now     func() time.Time
}

// New returns a Driver, whose connections go through a proxy if there is one.
func New(proxy *url.URL) *Driver {
	return &Driver{clients: rest.NewClients(proxy), now: time.Now}
}

// settings is the config as it is written.
type settings struct {
	BaseURL       string            `json:"base_url"`
	TLSSkipVerify bool              `json:"tls_skip_verify"`
	DashboardTag  string            `json:"dashboard_tag"`
	StarredOnly   bool              `json:"starred_only"`
	Queries       []json.RawMessage `json:"queries"`
}

type config struct {
	baseURL       string
	tlsSkipVerify bool
	dashboardTag  string
	starredOnly   bool
	queries       []query
}

// query is a number to read from one of Grafana's data sources.
type query struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	DatasourceUID string `json:"datasource_uid"`
	Expr          string `json:"expr"`
	Unit          string `json:"unit"`
	Legend        string `json:"legend"`
}

type secret struct {
	ServiceAccountToken string `json:"service_account_token"`
}

func parseConfig(raw json.RawMessage) (config, error) {
	var given settings
	if err := rest.Decode(raw, "config", &given); err != nil {
		return config{}, err
	}

	base, err := rest.BaseURL(given.BaseURL)
	if err != nil {
		return config{}, err
	}

	tag := strings.TrimSpace(given.DashboardTag)
	if !isLine(tag, maxTag) {
		return config{}, domain.Invalid("dashboard_tag must be at most %d characters, on one line", maxTag)
	}

	if len(given.Queries) > maxQueries {
		return config{}, domain.Invalid("there can be at most %d queries", maxQueries)
	}

	cfg := config{
		baseURL: base, tlsSkipVerify: given.TLSSkipVerify, dashboardTag: tag, starredOnly: given.StarredOnly,
		queries: make([]query, 0, len(given.Queries)),
	}
	taken := map[string]bool{}

	for i, raw := range given.Queries {
		parsed, err := parseQuery(raw, fmt.Sprintf("query %d", i+1))
		if err != nil {
			return config{}, err
		}

		if taken[parsed.ID] {
			return config{}, domain.Invalid("two queries have the id %q", parsed.ID)
		}

		taken[parsed.ID] = true
		cfg.queries = append(cfg.queries, parsed)
	}

	return cfg, nil
}

// parseQuery reads one query by itself, as a misspelt field in it has to be refused as well.
func parseQuery(raw json.RawMessage, what string) (query, error) {
	var given query
	if err := rest.Decode(raw, what, &given); err != nil {
		return query{}, err
	}

	if !queryID.MatchString(given.ID) {
		return query{}, domain.Invalid("the id of %s must have 1 to 64 of a-z, 0-9, _ and -", what)
	}

	var err error
	if given.Title, err = domain.NormalizeName(given.Title); err != nil {
		return query{}, domain.Invalid("the title of %s must have 1 to %d characters, on one line", what, domain.MaxNameLength)
	}

	given.DatasourceUID = strings.TrimSpace(given.DatasourceUID)
	given.Unit = strings.TrimSpace(given.Unit)
	given.Legend = strings.TrimSpace(given.Legend)

	switch {
	case given.DatasourceUID == "" || !isLine(given.DatasourceUID, maxSourceUID):
		return query{}, domain.Invalid("the datasource_uid of %s must have 1 to %d characters, on one line", what, maxSourceUID)
	case strings.TrimSpace(given.Expr) == "" || len(given.Expr) > maxExpression:
		return query{}, domain.Invalid("the expr of %s must have 1 to %d characters", what, maxExpression)
	case !isLine(given.Unit, maxUnit):
		return query{}, domain.Invalid("the unit of %s must be at most %d characters, on one line", what, maxUnit)
	case !isLine(given.Legend, maxLegend):
		return query{}, domain.Invalid("the legend of %s must be at most %d characters, on one line", what, maxLegend)
	}

	return given, nil
}

func isLine(text string, longest int) bool {
	return utf8.RuneCountInString(text) <= longest && !strings.ContainsFunc(text, unicode.IsControl)
}

func parseSecret(raw json.RawMessage) (secret, error) {
	var given secret
	if err := rest.Decode(raw, "secret", &given); err != nil {
		return secret{}, err
	}

	return given, rest.Credential("service_account_token", given.ServiceAccountToken)
}

// ValidateConfig wants the address, and queries that are complete.
func (d *Driver) ValidateConfig(raw json.RawMessage) error {
	_, err := parseConfig(raw)

	return err
}

// ValidateSecret wants the token of a service account.
func (d *Driver) ValidateSecret(raw json.RawMessage) error {
	_, err := parseSecret(raw)

	return err
}

// Endpoint is the address and whether its certificate is checked. What is read there does not
// change who gets the token.
func (d *Driver) Endpoint(raw json.RawMessage) string {
	cfg, err := parseConfig(raw)
	if err != nil {
		// Something that cannot be read leads nowhere else than itself.
		return string(raw)
	}

	return fmt.Sprintf("%s tls_skip_verify=%t", cfg.baseURL, cfg.tlsSkipVerify)
}

// session is a config and a secret, ready for requests.
type session struct {
	client *rest.Client
	config config
	token  string
	now    time.Time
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
		client: d.clients.For(cfg.tlsSkipVerify), config: cfg, token: given.ServiceAccountToken, now: d.now(),
	}, nil
}

func (s *session) request(method, path string, body any) rest.Request {
	return rest.Request{
		Method:        method,
		URL:           s.config.baseURL + path,
		Authorization: "Bearer " + s.token,
		Secrets:       []string{s.token},
		JSON:          body,
	}
}

func (s *session) get(ctx context.Context, path string, into any) error {
	return s.client.Do(ctx, s.request(http.MethodGet, path, nil), into)
}

// clean makes a text from Grafana fit for a snapshot, which nobody looks for the token in.
func (s *session) clean(text string) string {
	return domain.CleanReason(rest.Hide(text, []string{s.token}))
}

type health struct {
	Database string `json:"database"`
	Version  string `json:"version"`
}

// health needs no token, and gets none.
func (s *session) health(ctx context.Context) (health, *int, error) {
	var found health

	start := time.Now()

	err := s.client.Do(ctx, rest.Request{Method: http.MethodGet, URL: s.config.baseURL + "/api/health"}, &found)

	switch {
	case rest.IsStatus(err, http.StatusServiceUnavailable):
		return health{}, nil, fmt.Errorf("it is up, but not healthy: %w", err)
	case err != nil:
		return health{}, nil, err
	case found.Database == "":
		return health{}, nil, errNotGrafana
	}

	found.Version, found.Database = s.clean(found.Version), s.clean(found.Database)

	return found, rest.Milliseconds(start), nil
}

func refused(err error) error {
	return fmt.Errorf("the service account token was not accepted: %w", err)
}

// Test asks for the version, and for the organisation of the token.
func (d *Driver) Test(ctx context.Context, cfg, secret json.RawMessage) (ports.TestResult, error) {
	s, err := d.open(cfg, secret)
	if err != nil {
		return ports.TestResult{}, err
	}

	found, latency, err := s.health(ctx)
	if err != nil {
		return ports.TestResult{}, err
	}

	name := strings.TrimSpace("Grafana " + found.Version)

	var org struct {
		Name string `json:"name"`
	}

	err = s.get(ctx, "/api/org", &org)

	switch {
	case rest.IsStatus(err, http.StatusUnauthorized):
		return ports.TestResult{}, refused(err)
	case rest.IsStatus(err, http.StatusForbidden):
		// It knows the token, which is what counts.
		return ports.TestResult{Message: name + ", which accepts the token", LatencyMS: latency}, nil
	case err != nil:
		return ports.TestResult{}, fmt.Errorf("read the organisation: %w", err)
	case org.Name == "":
		return ports.TestResult{}, fmt.Errorf("read the organisation: %w", errNotGrafana)
	}

	return ports.TestResult{Message: fmt.Sprintf("%s, organisation %s", name, org.Name), LatencyMS: latency}, nil
}
