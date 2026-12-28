package cliproxy

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	// The proxy asks the provider each time it is asked for a quota. Providers would not like
	// that every few seconds, so an answer is used for a while.
	quotaFresh = 5 * time.Minute
	// quotaKept is how long an answer is shown when there is no newer one.
	quotaKept = time.Hour
	// quotaRetries is for how long every poll asks again after something was done to an account and
	// there was no answer.
	quotaRetries = time.Minute

	// maxQuotaRequests is how many accounts are asked about at the same time, and maxQuotaFetches
	// how many in one poll. The others come next.
	maxQuotaRequests = 4
	maxQuotaFetches  = 8
	quotaTimeout     = 6 * time.Second

	maxQuotas = 400
	// maxQuotaMetrics is how many balances one answer can have.
	maxQuotaMetrics = 20

	formatNumber   = "number"
	formatCurrency = "currency"

	// minClockSkew is from when on two clocks differ by more than how they were compared.
	minClockSkew = 5 * time.Second
	// maxClockOffset is up to where a difference between two clocks makes sense.
	maxClockOffset = 24 * time.Hour

	// lowQuota is from which percentage on little is left.
	lowQuota = 10
)

// apiQuota is the answer about one account. Its plugins write names in either way.
type apiQuota struct {
	Subscription *struct {
		Plan      string `json:"plan"`
		TierName  string `json:"tierName"`
		TierName2 string `json:"tier_name"`
		TierID    text   `json:"tierId"`
		TierID2   text   `json:"tier_id"`
	} `json:"subscription"`
	Summary apiMetrics `json:"summary"`
	// Offset is how many milliseconds the clock of the provider is ahead of the proxy's.
	Offset  number `json:"serverTimeOffsetMs"`
	Offset2 number `json:"server_time_offset_ms"`
	Groups  []struct {
		DisplayName  string `json:"displayName"`
		DisplayName2 string `json:"display_name"`
		Buckets      []struct {
			Window             string   `json:"window"`
			Description        string   `json:"description"`
			RemainingFraction  *float64 `json:"remainingFraction"`
			RemainingFraction2 *float64 `json:"remaining_fraction"`
			ResetTime          text     `json:"resetTime"`
			ResetTime2         text     `json:"reset_time"`
		} `json:"buckets"`
	} `json:"groups"`
}

// apiMetrics are the balances of an account. Whatever a plugin puts there, the windows still count.
type apiMetrics []quotaMetric

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

// UnmarshalJSON takes those of the metrics that have a name and a number.
func (m *apiMetrics) UnmarshalJSON(raw []byte) error {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil //nolint:nilerr // Something else than a list has no metrics in it.
	}

	for _, one := range list {
		var given struct {
			Key      text     `json:"key"`
			Label    text     `json:"label"`
			Value    *float64 `json:"value"`
			Unit     text     `json:"unit"`
			Format   text     `json:"format"`
			Currency text     `json:"currency"`
		}

		if json.Unmarshal(one, &given) != nil || given.Value == nil || cmp.Or(given.Key, given.Label) == "" || len(*m) >= maxQuotaMetrics {
			continue
		}

		metric := quotaMetric{
			Key: string(cmp.Or(given.Key, given.Label)), Label: string(cmp.Or(given.Label, given.Key)),
			Value: *given.Value, Unit: string(given.Unit), Format: formatNumber,
		}

		// Without a code that means something, it is a number like any other.
		if code := strings.ToUpper(strings.TrimSpace(string(given.Currency))); given.Format == formatCurrency && currencyCode.MatchString(code) {
			metric.Format, metric.Currency = formatCurrency, code
		}

		*m = append(*m, metric)
	}

	return nil
}

// quotaSource is who can be asked about the quota of an account: a plugin, or whoever the proxy
// takes for it if there is no plugin.
type quotaSource struct{ index, plugin string }

type quotaKey struct {
	proxy  refusalKey
	source quotaSource
}

type fetchedQuota struct {
	// at is when there was an answer, and tried when it was last asked for.
	at, tried time.Time
	// due is when something happened that makes the answer an old one, if anything did.
	due time.Time
	quotaAnswer
	// failure is why the last try brought nothing.
	failure string
}

type quotaAnswer struct {
	plan, tier, tierID string
	metrics            []quotaMetric
	windows            []quotaWindow
}

// quotaCache keeps the answers, in memory alone.
type quotaCache struct {
	mu    sync.Mutex
	known map[quotaKey]fetchedQuota
	// expiries counts how often answers were made old.
	expiries int
}

// round is to be taken before a question, and given back with the answer.
func (c *quotaCache) round() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.expiries
}

func newQuotaCache() *quotaCache { return &quotaCache{known: map[quotaKey]fetchedQuota{}} }

func (c *quotaCache) get(key quotaKey) fetchedQuota {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.known[key]
}

// put keeps an answer. One that failed leaves what was known before it. One to a question from
// before answers were made old may be old as well, so it is asked for again.
func (c *quotaCache) put(key quotaKey, round int, given fetchedQuota) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for other, known := range c.known {
		if given.tried.Sub(known.tried) >= quotaKept {
			delete(c.known, other)
		}
	}

	before := c.known[key]
	failed := given.at.IsZero()

	if failed && given.tried.Sub(before.at) < quotaKept {
		given.at, given.quotaAnswer = before.at, before.quotaAnswer
	}

	switch {
	case round != c.expiries:
		given.due = given.tried
	case failed && given.tried.Sub(before.due) < quotaRetries:
		// What it was made old for is still not known.
		given.due = before.due
	}

	c.known[key] = given
}

// expire has the next poll ask again about some accounts, whoever was asked about them.
func (c *quotaCache) expire(proxy refusalKey, now time.Time, indexes map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.expiries++

	for key, known := range c.known {
		if key.proxy == proxy && indexes[key.source.index] {
			known.due = now
			c.known[key] = known
		}
	}
}

// sourcesOf returns who can be asked about an account. Two plugins can know about accounts of the
// same provider, of which the proxy by itself would ask only one.
func (f authFile) sourcesOf(plugins []apiPlugin) []quotaSource {
	index := string(f.AuthIndex)
	if f.Disabled || index == "" {
		return nil
	}

	var found []quotaSource

	for _, one := range plugins {
		if one.EffectiveEnabled && one.SupportsQuota && domain.ValidPluginID(one.ID) &&
			strings.EqualFold(strings.TrimSpace(one.QuotaProvider), f.provider()) {
			found = append(found, quotaSource{index: index, plugin: one.ID})
		}
	}

	if len(found) == 0 && f.SupportsQuota {
		source := quotaSource{index: index}
		if domain.ValidPluginID(f.QuotaPluginID) {
			source.plugin = f.QuotaPluginID
		}

		found = append(found, source)
	}

	return found
}

// quotaSources returns who can be asked about all of the accounts, each of them once.
func quotaSources(files []authFile, plugins []apiPlugin) []quotaSource {
	var (
		all  []quotaSource
		seen = map[quotaSource]bool{}
	)

	for _, file := range files {
		for _, source := range file.sourcesOf(plugins) {
			if !seen[source] {
				seen[source] = true

				all = append(all, source)
			}
		}
	}

	return all
}

// fetchQuotas asks about the accounts that the proxy can ask a provider about, and returns what is
// known of them.
func (d *Driver) fetchQuotas(ctx context.Context, s *session, files []authFile, plugins []apiPlugin) map[quotaSource]fetchedQuota {
	var (
		found = map[quotaSource]fetchedQuota{}
		due   []quotaSource
		proxy = keyOf(s)
	)

	for _, source := range quotaSources(files, plugins) {
		known := d.quotas.get(quotaKey{proxy: proxy, source: source})
		found[source] = known

		if !known.due.IsZero() || s.now.Sub(known.tried) >= quotaFresh {
			due = append(due, source)
		}
	}

	slices.SortStableFunc(due, func(a, b quotaSource) int { return found[a].tried.Compare(found[b].tried) })
	due = due[:min(len(due), maxQuotaFetches)]

	d.askQuotas(ctx, s, due)

	for _, source := range due {
		found[source] = d.quotas.get(quotaKey{proxy: proxy, source: source})
	}

	return found
}

// askQuotas asks whatever is known already, and keeps the answers.
func (d *Driver) askQuotas(ctx context.Context, s *session, sources []quotaSource) {
	proxy := keyOf(s)

	inParallel(ctx, maxQuotaRequests, sources, func(source quotaSource) {
		round := d.quotas.round()
		d.quotas.put(quotaKey{proxy: proxy, source: source}, round, s.fetchQuota(ctx, source))
	})
}

func (s *session) fetchQuota(ctx context.Context, source quotaSource) fetchedQuota {
	ctx, cancel := context.WithTimeout(ctx, quotaTimeout)
	defer cancel()

	var (
		answer  apiQuota
		header  = http.Header{}
		request = s.request(http.MethodPost, managementPath+"/quota/fetch")
	)

	request.Header = header
	request.JSON = source.body()
	err := s.client.Do(ctx, request, &answer)

	// The plugins have an address of their own too, which may be the only one some day.
	if source.plugin != "" && noRoute(err) {
		request = s.request(http.MethodGet, newManagementPath+"/plugins/"+url.PathEscape(source.plugin)+
			"/quota?auth_index="+url.QueryEscape(source.index))
		request.Header = header
		err = s.client.Do(ctx, request, &answer)
	}

	switch {
	case rest.IsStatus(err, http.StatusNotImplemented), rest.IsStatus(err, http.StatusNotFound):
		// There is nobody to ask, which is not a failure.
		return fetchedQuota{at: s.now, tried: s.now}
	case err != nil:
		return fetchedQuota{tried: s.now, failure: s.explain(err)}
	}

	return fetchedQuota{at: s.now, tried: s.now, quotaAnswer: answer.read(source.plugin, s.now, answer.offset(header))}
}

func (q quotaSource) body() map[string]string {
	body := map[string]string{"auth_index": q.index}
	if q.plugin != "" {
		body["plugin_id"] = q.plugin
	}

	return body
}

// offset returns how many milliseconds the clock of the provider is ahead of the one here. The
// proxy compares it with its own, which may be wrong as well.
func (q apiQuota) offset(header http.Header) int64 {
	given := cmp.Or(q.Offset.value, q.Offset2.value)
	if given == nil || *given == 0 {
		return 0
	}

	offset := *given

	if at, err := http.ParseTime(header.Get("Date")); err == nil {
		// The header has whole seconds, and an answer takes a moment.
		if skew := time.Until(at); skew.Abs() >= minClockSkew {
			offset += skew.Milliseconds()
		}
	}

	if offset > maxClockOffset.Milliseconds() || offset < -maxClockOffset.Milliseconds() {
		return 0
	}

	return offset
}

func (q apiQuota) read(plugin string, now time.Time, offset int64) quotaAnswer {
	var found quotaAnswer

	if plan := q.Subscription; plan != nil {
		found.tier, found.tierID = cmp.Or(plan.TierName, plan.TierName2), string(cmp.Or(plan.TierID, plan.TierID2))
		found.plan = cmp.Or(plan.Plan, found.tier, found.tierID)
	}

	for _, metric := range q.Summary {
		metric.Plugin = plugin
		found.metrics = append(found.metrics, metric)
	}

	for _, group := range q.Groups {
		for _, bucket := range group.Buckets {
			left := cmp.Or(bucket.RemainingFraction, bucket.RemainingFraction2)
			if left == nil {
				continue
			}

			window := quotaWindow{
				Group:              cmp.Or(group.DisplayName, group.DisplayName2),
				Window:             cmp.Or(bucket.Window, bucket.Description, "quota"),
				Description:        bucket.Description,
				Plugin:             plugin,
				RemainingPct:       *left * 100,
				ResetsAt:           momentOf(string(cmp.Or(bucket.ResetTime, bucket.ResetTime2))),
				ObservedAt:         &now,
				ServerTimeOffsetMS: offset,
			}

			if window.Description == window.Window {
				window.Description = ""
			}

			found.windows = append(found.windows, window)
		}
	}

	return found
}

// quotasOf puts together what is known of one account. It adds the plan and the balances to the
// account.
func (s *session) quotasOf(file authFile, owner *account, sources []quotaSource, fetched map[quotaSource]fetchedQuota) (
	windows []quotaWindow, failed bool,
) {
	var (
		observed = file.signals()
		// asked is when the last answer came, if there was one.
		asked time.Time
		plan  string
	)

	for _, source := range sources {
		known := fetched[source]
		failed = failed || known.failure != ""
		plan = cmp.Or(plan, known.plan)
		owner.Tier, owner.TierID = cmp.Or(owner.Tier, s.hider.clean(known.tier)), cmp.Or(owner.TierID, s.hider.clean(known.tierID))

		if known.at.After(asked) {
			asked = known.at
		}

		for _, window := range known.windows {
			windows = append(windows, window.at(s.now))
		}

		for _, metric := range known.metrics {
			metric.Key, metric.Label = s.hider.clean(metric.Key), s.hider.clean(metric.Label)
			metric.Unit, metric.Plugin = s.hider.clean(metric.Unit), s.hider.name(metric.Plugin)
			owner.QuotaSummary = append(owner.QuotaSummary, metric)
		}
	}

	if !asked.IsZero() {
		owner.QuotaObservedAt = &asked
	}

	// What was asked for says more, unless it is old and something newer came since.
	outdated := failed && observed.at != nil && observed.at.After(asked)
	if said := observed.windows(s.now); len(windows) == 0 || (outdated && len(said) > 0) {
		windows = said
	}

	owner.Plan = s.hider.clean(cmp.Or(plan, observed.plan()))

	return windows, failed
}

// readQuotas puts together what the providers were asked and what they said by themselves. The
// accounts are in the order of the files.
func (s *session) readQuotas(files []authFile, accounts []*account, plugins []apiPlugin, fetched map[quotaSource]fetchedQuota) (
	[]quotaWindow, string,
) {
	var (
		all      = []quotaWindow{}
		failures []string
	)

	for i, file := range files {
		owner := accounts[i]

		windows, failed := s.quotasOf(file, owner, file.sourcesOf(plugins), fetched)
		if failed {
			failures = append(failures, owner.Label)
		}

		for _, window := range windows {
			window.AccountID, window.Provider, window.Account = owner.ID, owner.Provider, owner.Label
			window.Group, window.Window = s.hider.clean(window.Group), s.hider.clean(window.Window)
			window.Description, window.Plugin = s.hider.clean(window.Description), s.hider.name(window.Plugin)
			window.Disabled = owner.Status == statusDisabled
			all = append(all, window)
		}
	}

	slices.SortStableFunc(all, func(a, b quotaWindow) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(strings.ToLower(a.Account), strings.ToLower(b.Account)),
			cmp.Compare(a.AccountID, b.AccountID), cmp.Compare(a.Plugin, b.Plugin), cmp.Compare(a.Group, b.Group))
	})

	if len(failures) == 0 {
		return all, ""
	}

	return all, fmt.Sprintf("no answer about %s", rest.List(failures))
}

// lowest returns the window of each provider that has the least left, of those in use.
func lowest(quotas []quotaWindow) []lowestQuota {
	found := []lowestQuota{}

	for _, window := range quotas {
		if window.Disabled {
			continue
		}

		one := lowestQuota{
			Provider: window.Provider, Key: "quota." + rest.MetricPart(window.Provider) + ".remaining_pct",
			Account: window.Account, Window: window.name(), RemainingPct: window.RemainingPct, ResetsAt: window.ResetsAt,
		}

		// The quotas are in the order of their providers.
		if last := len(found) - 1; last < 0 || found[last].Provider != one.Provider {
			found = append(found, one)
		} else if one.RemainingPct < found[last].RemainingPct {
			found[last] = one
		}
	}

	return found
}

func (w quotaWindow) name() string { return strings.TrimSpace(w.Group + " " + w.Window) }
