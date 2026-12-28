package cliproxy

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
)

const (
	// The proxy asks the provider each time it is asked for a quota. Providers would not like
	// that every few seconds, so an answer is used for a while.
	quotaFresh = 5 * time.Minute
	// quotaKept is how long an answer is shown when there is no newer one.
	quotaKept = time.Hour

	// maxQuotaRequests is how many accounts are asked about at the same time, and maxQuotaFetches
	// how many in one poll. The others come next.
	maxQuotaRequests = 4
	maxQuotaFetches  = 8
	quotaTimeout     = 6 * time.Second

	maxQuotas = 400

	// lowQuota is from which percentage on little is left.
	lowQuota = 10
)

// apiQuota is the answer about one account. Its plugins write names in either way.
type apiQuota struct {
	Subscription *struct {
		Plan      string `json:"plan"`
		TierName  string `json:"tierName"`
		TierName2 string `json:"tier_name"`
	} `json:"subscription"`
	Groups []struct {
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

type quotaKey struct {
	proxy refusalKey
	index string
}

type fetchedQuota struct {
	// at is when there was an answer, and tried when it was last asked for.
	at, tried time.Time
	plan      string
	windows   []quotaWindow
	// failure is why the last try brought nothing.
	failure string
}

// quotaCache keeps the answers, in memory alone.
type quotaCache struct {
	mu    sync.Mutex
	known map[quotaKey]fetchedQuota
}

func newQuotaCache() *quotaCache { return &quotaCache{known: map[quotaKey]fetchedQuota{}} }

func (c *quotaCache) get(key quotaKey) fetchedQuota {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.known[key]
}

// put keeps an answer. One that failed leaves what was known before it.
func (c *quotaCache) put(key quotaKey, given fetchedQuota) {
	c.mu.Lock()
	defer c.mu.Unlock()

	for other, known := range c.known {
		if given.tried.Sub(known.tried) >= quotaKept {
			delete(c.known, other)
		}
	}

	if before := c.known[key]; given.at.IsZero() && given.tried.Sub(before.at) < quotaKept {
		given.at, given.plan, given.windows = before.at, before.plan, before.windows
	}

	c.known[key] = given
}

// fetchQuotas asks about the accounts that the proxy can ask a provider about, and returns what is
// known of them by their index.
func (d *Driver) fetchQuotas(ctx context.Context, s *session, files []authFile) map[string]fetchedQuota {
	var (
		found = map[string]fetchedQuota{}
		due   []string
		proxy = keyOf(s)
	)

	for _, file := range files {
		index := string(file.AuthIndex)
		if !file.SupportsQuota || file.Disabled || index == "" {
			continue
		}

		found[index] = d.quotas.get(quotaKey{proxy: proxy, index: index})

		if s.now.Sub(found[index].tried) >= quotaFresh {
			due = append(due, index)
		}
	}

	slices.SortStableFunc(due, func(a, b string) int { return found[a].tried.Compare(found[b].tried) })
	due = slices.Compact(due)
	due = due[:min(len(due), maxQuotaFetches)]

	var (
		group sync.WaitGroup
		free  = make(chan struct{}, maxQuotaRequests)
	)

	for _, index := range due {
		group.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()

			// Not even asked for, so it is still due.
			if ctx.Err() != nil {
				return
			}

			d.quotas.put(quotaKey{proxy: proxy, index: index}, s.fetchQuota(ctx, index))
		})
	}

	group.Wait()

	for _, index := range due {
		found[index] = d.quotas.get(quotaKey{proxy: proxy, index: index})
	}

	return found
}

func (s *session) fetchQuota(ctx context.Context, index string) fetchedQuota {
	ctx, cancel := context.WithTimeout(ctx, quotaTimeout)
	defer cancel()

	var answer apiQuota

	request := s.request(http.MethodPost, managementPath+"/quota/fetch")
	request.JSON = map[string]string{"auth_index": index}

	err := s.client.Do(ctx, request, &answer)

	switch {
	case rest.IsStatus(err, http.StatusNotImplemented), rest.IsStatus(err, http.StatusNotFound):
		// There is nobody to ask, which is not a failure.
		return fetchedQuota{at: s.now, tried: s.now}
	case err != nil:
		return fetchedQuota{tried: s.now, failure: s.explain(err)}
	}

	found := fetchedQuota{at: s.now, tried: s.now}
	if plan := answer.Subscription; plan != nil {
		found.plan = cmp.Or(plan.Plan, plan.TierName, plan.TierName2)
	}

	for _, group := range answer.Groups {
		for _, bucket := range group.Buckets {
			left := cmp.Or(bucket.RemainingFraction, bucket.RemainingFraction2)
			if left == nil {
				continue
			}

			found.windows = append(found.windows, quotaWindow{
				Group:        cmp.Or(group.DisplayName, group.DisplayName2),
				Window:       cmp.Or(bucket.Window, bucket.Description, "quota"),
				RemainingPct: *left * 100,
				ResetsAt:     momentOf(string(cmp.Or(bucket.ResetTime, bucket.ResetTime2))),
				ObservedAt:   &found.at,
			})
		}
	}

	return found
}

// readQuotas puts together what the providers were asked and what they said by themselves. It adds
// the plan to the accounts, which are in the order of the files.
func (s *session) readQuotas(files []authFile, accounts []account, fetched map[string]fetchedQuota) ([]quotaWindow, string) {
	var (
		all      = []quotaWindow{}
		failures []string
		byID     = map[string]*account{}
	)

	for i := range accounts {
		byID[accounts[i].ID] = &accounts[i]
	}

	for _, file := range files {
		owner := byID[s.hider.clean(file.id())]
		if owner == nil {
			continue
		}

		known, observed := fetched[string(file.AuthIndex)], file.signals()
		windows := make([]quotaWindow, 0, len(known.windows))

		for _, window := range known.windows {
			windows = append(windows, window.at(s.now))
		}

		// What was asked for says more, unless it is old and something newer came since.
		outdated := known.failure != "" && observed.at != nil && observed.at.After(known.at)
		if said := observed.windows(s.now); len(windows) == 0 || (outdated && len(said) > 0) {
			windows = said
		}

		if known.failure != "" {
			failures = append(failures, owner.Label)
		}

		owner.Plan = s.hider.clean(cmp.Or(known.plan, observed.plan()))

		for _, window := range windows {
			window.AccountID, window.Provider, window.Account = owner.ID, owner.Provider, owner.Label
			window.Group, window.Window = s.hider.clean(window.Group), s.hider.clean(window.Window)
			window.Disabled = owner.Status == statusDisabled
			all = append(all, window)
		}
	}

	slices.SortStableFunc(all, func(a, b quotaWindow) int {
		return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(strings.ToLower(a.Account), strings.ToLower(b.Account)),
			cmp.Compare(a.AccountID, b.AccountID), cmp.Compare(a.Group, b.Group))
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
