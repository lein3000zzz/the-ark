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
)

// answers is everything the proxy said. A nil is what this version of it does not have.
type answers struct {
	files      []authFile
	filesKnown bool
	inFlight   *apiInFlight
	stats      *statistics
	keys       *keyCounts
	quotas     map[string]fetchedQuota
	notes      []note
}

type apiInFlight struct {
	InFlight        *int64           `json:"in_flight"`
	OldestStartedAt rest.Time        `json:"oldest_started_at"`
	ByProvider      map[string]int64 `json:"by_provider"`
}

// Poll reads the accounts, and then whatever else this version of the proxy says.
func (d *Driver) Poll(ctx context.Context, cfg, secret json.RawMessage) (ports.PollResult, error) {
	s, err := d.open(cfg, secret)
	if err != nil {
		return ports.PollResult{}, err
	}

	if until, paused := d.refused.get(s); paused {
		return ports.PollResult{}, fmt.Errorf("the management key was not accepted. It is tried again at %s UTC, as the proxy "+
			"shuts out an address after five wrong ones: enter the right one, or test the connection to try now",
			until.UTC().Format("15:04"))
	}

	var (
		given answers
		list  struct {
			Files *[]authFile `json:"files"`
		}
	)

	version, latency, err := d.first(ctx, s, managementPath+"/auth-files", &list)

	var failure *rest.StatusError

	switch {
	case errors.As(err, &failure) && failure.Code >= http.StatusInternalServerError:
		// It is there, and the rest of it may well work.
		given.notes = append(given.notes, note{Part: partAccounts, Message: s.explain(err)})
	case err != nil:
		return ports.PollResult{}, err
	case list.Files == nil:
		return ports.PollResult{}, errNotProxy
	default:
		given.files, given.filesKnown = *list.Files, true
	}

	if err := d.collect(ctx, s, &given); err != nil {
		return ports.PollResult{}, err
	}

	if err := ctx.Err(); err != nil {
		return ports.PollResult{}, err
	}

	if !given.filesKnown && given.inFlight == nil && given.stats == nil && given.keys == nil {
		return ports.PollResult{}, fmt.Errorf("list accounts: %w", err)
	}

	found := s.read(given)
	found.Summary.Version = version

	// Before anything is left out, which may be what is wrong.
	status, reason := assess(found)
	found.Accounts = found.Accounts[:min(len(found.Accounts), maxAccounts)]
	found.Quotas = found.Quotas[:min(len(found.Quotas), maxQuotas)]

	raw, err := json.Marshal(found)
	if err != nil {
		return ports.PollResult{}, fmt.Errorf("encode snapshot: %w", err)
	}

	return ports.PollResult{
		Status: status, Reason: reason, LatencyMS: latency, Payload: raw, Samples: samples(found),
	}, nil
}

// optional asks for something that a version of the proxy may not have, which is nil then.
func optional[T any](ctx context.Context, s *session, path string) (*T, error) {
	var answer T

	err := s.get(ctx, path, &answer)

	switch {
	case rest.IsStatus(err, http.StatusNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	default:
		return &answer, nil
	}
}

// collect asks for the rest at once. Its error is a key that was refused after all.
func (d *Driver) collect(ctx context.Context, s *session, given *answers) error {
	ctx, cancel := rest.WithTimeout(ctx, detailTimeout)
	defer cancel()

	var (
		group                          sync.WaitGroup
		inFlightErr, statsErr, keysErr error
	)

	group.Go(func() {
		given.inFlight, inFlightErr = optional[apiInFlight](ctx, s, newManagementPath+"/observability/requests/in-flight")
	})
	group.Go(func() { given.stats, statsErr = optional[statistics](ctx, s, managementPath+"/usage") })
	group.Go(func() { given.keys, keysErr = optional[keyCounts](ctx, s, managementPath+"/api-key-usage") })
	group.Go(func() { given.quotas = d.fetchQuotas(ctx, s, given.files) })
	group.Wait()

	for _, part := range []struct {
		name string
		err  error
	}{{partInFlight, inFlightErr}, {partUsage, statsErr}, {partKeys, keysErr}} {
		if rest.IsStatus(part.err, http.StatusUnauthorized) {
			return fmt.Errorf("the management key was not accepted: %w", part.err)
		}

		if part.err != nil {
			given.notes = append(given.notes, note{Part: part.name, Message: s.explain(part.err)})
		}
	}

	return nil
}

func (s *session) explain(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "no answer in time"
	}

	return s.hider.clean(err.Error())
}

// read turns the answers into a snapshot. Before that it learns every key in them, as an error of
// one part may quote a key from another.
func (s *session) read(given answers) payload {
	var keys []string

	for _, file := range given.files {
		keys = append(keys, file.ownKey())
	}

	keys = append(keys, given.stats.secrets(providersOf(given.files))...)

	if given.keys != nil {
		keys = append(keys, given.keys.secrets()...)
	}

	// Some systems want a key, but not a certain one, and are then given their own name for it.
	providers := providersOf(given.files)

	if given.keys != nil {
		for provider := range *given.keys {
			providers[strings.ToLower(provider)] = true
		}
	}

	s.hider = s.hider.with(slices.DeleteFunc(keys, func(key string) bool { return providers[strings.ToLower(key)] }))

	found := payload{Usage: s.readUsage(given.files, given.filesKnown, given.stats, given.keys), Notes: []note{}}

	for _, one := range given.notes {
		found.Notes = append(found.Notes, note{Part: one.Part, Message: s.hider.clean(one.Message)})
	}

	accounts := s.readAccounts(given.files)
	quotas, failure := s.readQuotas(given.files, accounts, given.quotas)

	if failure != "" {
		found.Notes = append(found.Notes, note{Part: partQuotas, Message: failure})
	}

	if given.filesKnown {
		found.Summary.count(accounts)
	}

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

// SearchItems lists the accounts, and the models that are used the most.
func (d *Driver) SearchItems(snapshot json.RawMessage, connector domain.Connector) []domain.SearchItem {
	var known payload
	if err := json.Unmarshal(snapshot, &known); err != nil {
		return nil
	}

	page := "/cliproxy?connector=" + connector.ID.String()
	items := make([]domain.SearchItem, 0, len(known.Accounts)+topModels)

	for _, one := range known.Accounts {
		items = append(items, domain.SearchItem{
			Kind:     "account",
			Title:    cmp.Or(one.Label, one.ID),
			Subtitle: fmt.Sprintf("%s, %s · %s", one.Provider, one.Status, connector.Name),
			URL:      page + "&account=" + url.QueryEscape(one.ID),
			Keywords: []string{"cliproxy", one.Provider, one.Plan},
		})
	}

	for _, one := range known.Usage.Models[:min(len(known.Usage.Models), topModels)] {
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
