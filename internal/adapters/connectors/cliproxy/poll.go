package cliproxy

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
	"github.com/lein3000zzz/the-ark/internal/core/ports"
)

const (
	// detailTimeout is for everything after the first answer.
	detailTimeout = 12 * time.Second

	// highErrorRate is from which percentage on too many requests fail, given that there are
	// enough of them to say so.
	highErrorRate = 20
	enough        = 10

	topModels = 10

	partAccounts = "accounts"
	partInFlight = "in_flight"
	partUsage    = "usage"
	partKeys     = "api_keys"
	partQuotas   = "quotas"
	partModels   = "models"
	partPlugins  = "plugins"

	// maxSnapshot is from which size on, in bytes, models are left out of a snapshot. One of them is
	// stored with every poll.
	maxSnapshot = 700 * 1024
)

// answers is everything the proxy said. A nil is what this version of it does not have.
type answers struct {
	files      []authFile
	filesKnown bool
	inFlight   *apiInFlight
	stats      *statistics
	keys       *keyCounts
	plugins    *apiPlugins
	quotas     map[quotaSource]fetchedQuota
	models     catalog
	switches   map[domain.ProxySwitch]*bool
	latest     string
	notes      []note
}

type apiInFlight struct {
	InFlight        *int64           `json:"in_flight"`
	OldestStartedAt rest.Time        `json:"oldest_started_at"`
	ByProvider      map[string]int64 `json:"by_provider"`
}

// Poll reads the accounts, and then whatever else this version of the proxy says.
func (d *Driver) Poll(ctx context.Context, cfg, secret json.RawMessage) (ports.PollResult, error) {
	s, list, err := d.begin(ctx, cfg, secret)
	if err != nil {
		return ports.PollResult{}, err
	}

	given := answers{files: list.files, filesKnown: list.known}
	if list.failure != nil {
		given.notes = append(given.notes, note{Part: partAccounts, Message: s.explain(list.failure)})
	}

	if err := d.collect(ctx, s, &given); err != nil {
		return ports.PollResult{}, err
	}

	if err := ctx.Err(); err != nil {
		return ports.PollResult{}, err
	}

	if !given.filesKnown && given.inFlight == nil && given.stats == nil && given.keys == nil {
		return ports.PollResult{}, fmt.Errorf("list accounts: %w", list.failure)
	}

	found := s.read(given)
	found.Summary.setVersions(list.version, given.latest)

	// Before anything is left out, which may be what is wrong.
	status, reason := assess(found)
	found.Accounts = found.Accounts[:min(len(found.Accounts), maxAccounts)]
	found.Quotas = found.Quotas[:min(len(found.Quotas), maxQuotas)]

	raw, err := found.encode()
	if err != nil {
		return ports.PollResult{}, err
	}

	return ports.PollResult{
		Status: status, Reason: reason, LatencyMS: list.latency, Payload: raw, Samples: samples(found),
	}, nil
}

// encode writes the snapshot, and leaves out the last of the models if it would be too large.
func (p payload) encode() (json.RawMessage, error) {
	for _, one := range p.Accounts {
		one.Models = one.Models[:min(len(one.Models), maxModelCooldowns)]
	}

	all := len(p.Models)
	p.Models = p.Models[:min(all, maxCatalog)]

	for {
		raw, err := json.Marshal(p)
		if err != nil {
			return nil, fmt.Errorf("encode snapshot: %w", err)
		}

		if len(raw) <= maxSnapshot || len(p.Models) == 0 {
			return raw, nil
		}

		p.Models = p.Models[:len(p.Models)/2]
	}
}

// optional asks for something that a version of the proxy may not have, or have in another place. It
// is nil if it is in none of them.
func optional[T any](ctx context.Context, s *session, paths ...string) (*T, error) {
	for _, path := range paths {
		var answer T

		if err := s.get(ctx, path, &answer); err == nil {
			return &answer, nil
		} else if !rest.IsStatus(err, http.StatusNotFound) {
			return nil, err
		}
	}

	return nil, nil
}

// collect asks for the rest at once. Its error is a key that was refused after all.
func (d *Driver) collect(ctx context.Context, s *session, given *answers) error {
	ctx, cancel := rest.WithTimeout(ctx, detailTimeout)
	defer cancel()

	var (
		group                                      sync.WaitGroup
		inFlightErr, statsErr, keysErr, pluginsErr error
	)

	group.Go(func() {
		given.inFlight, inFlightErr = optional[apiInFlight](ctx, s, newManagementPath+"/observability/requests/in-flight")
	})
	group.Go(func() { given.stats, statsErr = optional[statistics](ctx, s, managementPath+"/usage") })
	group.Go(func() { given.keys, keysErr = s.fetchKeyCounts(ctx) })
	group.Go(func() {
		// The plugins say who can be asked about the quotas.
		given.plugins, pluginsErr = s.fetchPlugins(ctx)
		given.quotas = d.fetchQuotas(ctx, s, given.files, given.plugins.list())
	})
	group.Go(func() { given.models = d.fetchModels(ctx, s, given.files) })
	group.Go(func() { given.switches = s.fetchSwitches(ctx) })
	group.Go(func() { given.latest = d.fetchLatest(ctx, s) })
	group.Wait()

	for _, part := range []struct {
		name string
		err  error
	}{{partInFlight, inFlightErr}, {partUsage, statsErr}, {partKeys, keysErr}, {partPlugins, pluginsErr}} {
		if rest.IsStatus(part.err, http.StatusUnauthorized) {
			return fmt.Errorf("the management key was not accepted: %w", part.err)
		}

		if part.err != nil {
			given.notes = append(given.notes, note{Part: part.name, Message: s.explain(part.err)})
		}
	}

	if given.models.failures > 0 {
		given.notes = append(given.notes, note{
			Part: partModels, Message: fmt.Sprintf("no answer about %s: %s", rest.Count(given.models.failures, "account"), given.models.failure),
		})
	}

	return nil
}

func (s *session) explain(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "no answer in time"
	}

	return s.hider.clean(err.Error())
}

// learn takes note of every key in the answers, as an error of one part may quote a key from another.
func (s *session) learn(files []authFile, stats *statistics, counts *keyCounts) {
	var (
		keys []string
		// Some systems want a key, but not a certain one, and are then given their own name for it.
		providers = providersOf(files)
	)

	for _, file := range files {
		keys = append(keys, file.ownKey())
	}

	keys = append(keys, stats.secrets(providersOf(files))...)

	if counts != nil {
		keys = append(keys, counts.secrets()...)

		for provider := range *counts {
			providers[strings.ToLower(provider)] = true
		}
	}

	s.hider = s.hider.with(slices.DeleteFunc(keys, func(key string) bool { return providers[strings.ToLower(key)] }))
}

// read turns the answers into a snapshot.
func (s *session) read(given answers) payload {
	s.learn(given.files, given.stats, given.keys)

	found := payload{
		Usage: s.readUsage(given.files, given.filesKnown, given.stats, given.keys), Notes: []note{},
		Plugins: s.readPlugins(given.plugins.list()), Switches: given.switches,
		Capabilities: capabilities{AllowManagementActions: s.config.AllowManagementActions},
	}

	for _, one := range given.notes {
		found.Notes = append(found.Notes, note{Part: one.Part, Message: s.hider.clean(one.Message)})
	}

	accounts := s.readAccounts(given.files)
	quotas, failure := s.readQuotas(given.files, accounts, given.plugins.list(), given.quotas)

	if failure != "" {
		found.Notes = append(found.Notes, note{Part: partQuotas, Message: failure})
	}

	if given.filesKnown {
		found.Summary.count(accounts)
	}

	found.Models = s.readModels(given.files, accounts, given.models)
	found.Summary.countModels(accounts, found.Models)

	slices.SortStableFunc(accounts, compareAccounts)

	found.Accounts = accounts
	found.Summary.LowestQuotas = lowest(quotas)
	found.Quotas = quotas

	if flight := given.inFlight; flight != nil && flight.InFlight != nil {
		found.InFlight = &inFlight{Total: *flight.InFlight, OldestStartedAt: flight.OldestStartedAt.Time, ByProvider: map[string]int64{}}
		for provider, number := range flight.ByProvider {
			found.InFlight.ByProvider[s.hider.clean(provider)] += number
		}

		found.Summary.InFlight = flight.InFlight
	}

	found.Summary.RequestsTotal, found.Summary.RequestsFailed = found.Usage.RequestsTotal, found.Usage.RequestsFailed
	found.Summary.ErrorRatePct, found.Summary.TokensTotal = found.Usage.ErrorRatePct, found.Usage.TokensTotal

	if found.Usage.Recent != nil {
		found.Summary.RecentErrorRatePct = found.Usage.Recent.ErrorRatePct
	}

	return found
}

// assess calls the proxy degraded when some of its accounts do not work or soon will not, or too
// many requests fail. What failed long ago does not count.
func assess(found payload) (domain.Status, string) {
	var (
		problems []string
		sum      = found.Summary
		named    = func(status string) string {
			var names []string

			for _, one := range found.Accounts {
				if one.Status == status {
					names = append(names, one.Label)
				}
			}

			return rest.List(names)
		}
	)

	for _, one := range found.Notes {
		if one.Part == partAccounts {
			problems = append(problems, "the accounts cannot be read: "+one.Message)
		}
	}

	if sum.AccountsError != nil && *sum.AccountsError > 0 {
		problems = append(problems, fmt.Sprintf("%s with an error: %s", rest.Count(*sum.AccountsError, "account"), named(statusError)))
	}

	if sum.AccountsCooldown != nil && *sum.AccountsCooldown > 0 {
		problems = append(problems, fmt.Sprintf("%s cooling down: %s", rest.Count(*sum.AccountsCooldown, "account"), named(statusCooldown)))
	}

	var low []string

	for _, one := range found.Quotas {
		if one.RemainingPct < lowQuota && !one.Disabled {
			low = append(low, fmt.Sprintf("%s %s (%.0f%% left)", one.Account, one.name(), one.RemainingPct))
		}
	}

	if len(low) > 0 {
		problems = append(problems, "quota almost used up: "+rest.List(low))
	}

	if recent := found.Usage.Recent; recent != nil && recent.Requests >= enough && *recent.ErrorRatePct >= highErrorRate {
		problems = append(problems, fmt.Sprintf("%.0f%% of the requests of the last hour failed", *recent.ErrorRatePct))
	}

	if len(problems) == 0 {
		return domain.StatusOK, ""
	}

	return domain.StatusDegraded, strings.Join(problems, "; ")
}

func samples(found payload) []domain.MetricSample {
	var (
		all []domain.MetricSample
		sum = found.Summary
	)

	for _, one := range []struct {
		key   string
		value *int
	}{
		{"accounts_total", sum.AccountsTotal},
		{"accounts_healthy", sum.AccountsHealthy},
		{"accounts_cooldown", sum.AccountsCooldown},
		{"accounts_error", sum.AccountsError},
	} {
		// Nothing is not the same as zero.
		if one.value != nil {
			all = append(all, domain.MetricSample{Key: one.key, Value: float64(*one.value)})
		}
	}

	for _, one := range []struct {
		key   string
		value *int64
	}{
		{"in_flight", sum.InFlight},
		{"requests_total", sum.RequestsTotal},
		{"requests_failed", sum.RequestsFailed},
		{"tokens_total", sum.TokensTotal},
	} {
		if one.value != nil {
			all = append(all, domain.MetricSample{Key: one.key, Value: float64(*one.value)})
		}
	}

	for _, one := range []struct {
		key   string
		value *float64
	}{
		{"error_rate_pct", sum.ErrorRatePct},
		{"recent_error_rate_pct", sum.RecentErrorRatePct},
	} {
		if one.value != nil {
			all = append(all, domain.MetricSample{Key: one.key, Value: *one.value})
		}
	}

	for _, one := range sum.LowestQuotas {
		all = append(all, domain.MetricSample{Key: one.Key, Value: one.RemainingPct})
	}

	return all
}

// SearchItems lists the accounts and the models, those that are used the most even if no account is
// known to serve them.
func (d *Driver) SearchItems(snapshot json.RawMessage, connector domain.Connector) []domain.SearchItem {
	var known payload
	if err := json.Unmarshal(snapshot, &known); err != nil {
		return nil
	}

	page := "/cliproxy?connector=" + connector.ID.String()
	items := make([]domain.SearchItem, 0, len(known.Accounts)+len(known.Models)+topModels)
	listed := make(map[string]bool, len(known.Models))

	for _, one := range known.Accounts {
		items = append(items, domain.SearchItem{
			Kind:     "account",
			Title:    cmp.Or(one.Label, one.ID),
			Subtitle: fmt.Sprintf("%s, %s · %s", one.Provider, one.Status, connector.Name),
			URL:      page + "&account=" + url.QueryEscape(one.ID),
			Keywords: []string{"cliproxy", one.Provider, one.Plan},
		})
	}

	for _, one := range known.Models {
		listed[strings.ToLower(one.ID)] = true

		items = append(items, domain.SearchItem{
			Kind:     "model",
			Title:    one.ID,
			Subtitle: one.describe() + " · " + connector.Name,
			URL:      page + "&tab=models&q=" + url.QueryEscape(one.ID),
			Keywords: append([]string{"cliproxy", one.DisplayName, one.OwnedBy}, one.Providers...),
		})
	}

	for _, one := range known.Usage.Models[:min(len(known.Usage.Models), topModels)] {
		if listed[strings.ToLower(one.Model)] {
			continue
		}

		items = append(items, domain.SearchItem{
			Kind:     "model",
			Title:    one.Model,
			Subtitle: rest.Count(int(one.Requests), "request") + " · " + connector.Name,
			URL:      page + "&model=" + url.QueryEscape(one.Model),
			Keywords: []string{"cliproxy"},
		})
	}

	return items
}

// describe says how many accounts a request for the model could go to.
func (m model) describe() string {
	switch {
	case m.AccountsTotal == 0:
		return "excluded"
	case m.AvailableCount == 0 && len(m.CoolingDown) > 0:
		return "cooling down"
	default:
		return fmt.Sprintf("%d of %s available", m.AvailableCount, rest.Count(m.AccountsTotal, "account"))
	}
}
