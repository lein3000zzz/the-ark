package cliproxy

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
)

const (
	// The proxy knows the models of an account without asking anyone, but it takes a request for
	// each account.
	modelsFresh = 5 * time.Minute
	// modelsKept is how long an answer is shown when there is no newer one.
	modelsKept = time.Hour

	// maxModelRequests is how many accounts are asked about at the same time, and maxModelFetches
	// how many in one poll. The others come next.
	maxModelRequests = 4
	maxModelFetches  = 32
	modelTimeout     = 5 * time.Second

	maxCatalog = 1000
	// maxModelAccounts is how many accounts are named for one model. All of them are counted.
	maxModelAccounts = 50
	maxExcluded      = 100
)

// apiModel is a model that an account serves.
type apiModel struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	OwnedBy     string `json:"owned_by"`
	Type        string `json:"type"`
}

type modelKey struct {
	proxy refusalKey
	// name is that of the account's file, or empty for what holds for all of the proxy.
	name string
}

// fetchedModels is what an account serves, or for all of the proxy what is left out.
type fetchedModels struct {
	// at is when there was an answer, and tried when it was last asked for.
	at, tried time.Time
	models    []apiModel
	excluded  map[string][]string
	// missing says that this version of the proxy does not tell.
	missing bool
	failure string
}

// modelCache keeps the answers, in memory alone.
type modelCache struct {
	mu    sync.Mutex
	known map[modelKey]fetchedModels
	// drops counts how often something was forgotten.
	drops int
}

// round is to be taken before a question, and given back with the answer.
func (c *modelCache) round() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.drops
}

func newModelCache() *modelCache { return &modelCache{known: map[modelKey]fetchedModels{}} }

func (c *modelCache) get(key modelKey) fetchedModels {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.known[key]
}

// put keeps an answer. One that failed leaves what was known before it. One to a question from
// before something was forgotten is as old as that, and is not kept.
func (c *modelCache) put(key modelKey, round int, given fetchedModels) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if round != c.drops {
		return
	}

	for other, known := range c.known {
		if given.tried.Sub(known.tried) >= modelsKept {
			delete(c.known, other)
		}
	}

	if before := c.known[key]; given.at.IsZero() && given.tried.Sub(before.at) < modelsKept {
		given.at, given.models, given.excluded = before.at, before.models, before.excluded
	}

	c.known[key] = given
}

// drop forgets the answers of a proxy, so that the next poll asks again.
func (c *modelCache) drop(proxy refusalKey) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.drops++

	maps.DeleteFunc(c.known, func(key modelKey, _ fetchedModels) bool { return key.proxy == proxy })
}

// modelNames returns the name to ask about each account by. Several accounts can come from one
// file, and are then told apart by their IDs.
func modelNames(files []authFile) []string {
	counts, names := map[string]int{}, make([]string, len(files))

	for _, file := range files {
		counts[file.Name]++
	}

	for i, file := range files {
		if names[i] = file.Name; names[i] == "" || counts[names[i]] > 1 {
			names[i] = cmp.Or(file.ID, file.Name)
		}
	}

	return names
}

// catalog is what is known of the models. A nil in models is an account nothing is known of.
type catalog struct {
	// models has one entry for each file.
	models []*fetchedModels
	// excluded has the patterns that hold for all accounts of a provider that someone signed in to.
	excluded map[string][]string
	failures int
	failure  string
}

// fetchModels asks which models each account serves.
func (d *Driver) fetchModels(ctx context.Context, s *session, files []authFile) catalog {
	var (
		proxy   = keyOf(s)
		names   = modelNames(files)
		general = d.models.get(modelKey{proxy: proxy})
		found   = catalog{models: make([]*fetchedModels, len(files))}
	)

	if general.tried.IsZero() || s.now.Sub(general.tried) >= modelsFresh {
		round := d.models.round()
		d.models.put(modelKey{proxy: proxy}, round, s.fetchExcluded(ctx))
		general = d.models.get(modelKey{proxy: proxy})
	}

	found.excluded = general.excluded

	due := map[string]time.Time{}

	for i, file := range files {
		if file.Disabled || names[i] == "" {
			continue
		}

		known := d.models.get(modelKey{proxy: proxy, name: names[i]})
		if known.tried.IsZero() || s.now.Sub(known.tried) >= modelsFresh {
			due[names[i]] = known.tried
		}
	}

	d.askModels(ctx, s, proxy, due)

	for i, file := range files {
		if file.Disabled || names[i] == "" {
			continue
		}

		known := d.models.get(modelKey{proxy: proxy, name: names[i]})
		if known.failure != "" {
			found.failures++
			found.failure = known.failure
		}

		if !known.at.IsZero() && !known.missing {
			found.models[i] = &known
		}
	}

	return found
}

// askModels asks about the accounts that were asked about the longest ago.
func (d *Driver) askModels(ctx context.Context, s *session, proxy refusalKey, due map[string]time.Time) {
	names := slices.SortedFunc(maps.Keys(due), func(a, b string) int {
		return cmp.Or(due[a].Compare(due[b]), strings.Compare(a, b))
	})
	names = names[:min(len(names), maxModelFetches)]

	if len(names) == 0 {
		return
	}

	// The first one says whether this version has an answer at all.
	round := d.models.round()
	first := s.fetchModels(ctx, names[0])
	d.models.put(modelKey{proxy: proxy, name: names[0]}, round, first)

	if first.missing {
		for name := range due {
			d.models.put(modelKey{proxy: proxy, name: name}, round, first)
		}

		return
	}

	inParallel(ctx, maxModelRequests, names[1:], func(name string) {
		d.models.put(modelKey{proxy: proxy, name: name}, round, s.fetchModels(ctx, name))
	})
}

// inParallel does something for each of the items, a few at a time, until the time is over.
func inParallel[T any](ctx context.Context, most int, items []T, do func(T)) {
	var (
		group sync.WaitGroup
		free  = make(chan struct{}, most)
	)

	for _, item := range items {
		group.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()

			// Not even begun, so it is still due.
			if ctx.Err() == nil {
				do(item)
			}
		})
	}

	group.Wait()
}

func (s *session) fetchModels(ctx context.Context, name string) fetchedModels {
	ctx, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()

	var answer struct {
		Models []apiModel `json:"models"`
	}

	query := "?name=" + url.QueryEscape(name)
	err := s.either(ctx, http.MethodGet, newManagementPath+"/credentials/models"+query,
		managementPath+"/auth-files/models"+query, nil, &answer)

	switch {
	case err == nil:
		return fetchedModels{at: s.now, tried: s.now, models: answer.Models}
	case errors.Is(err, errTooOld):
		return fetchedModels{at: s.now, tried: s.now, missing: true}
	default:
		return fetchedModels{tried: s.now, failure: s.explain(err)}
	}
}

// fetchExcluded reads which models are left out for all accounts of a provider. What a single
// account leaves out is only in its file, next to its credentials, and is not read.
func (s *session) fetchExcluded(ctx context.Context) fetchedModels {
	ctx, cancel := context.WithTimeout(ctx, modelTimeout)
	defer cancel()

	var (
		answer struct {
			Excluded map[string]texts `json:"oauth-excluded-models"`
		}
		known = &answer.Excluded
	)

	err := s.get(ctx, managementPath+"/oauth-excluded-models", &answer)
	if noRoute(err) {
		// Here it is the setting itself, and nothing if there is none.
		err = s.get(ctx, newManagementPath+"/config/oauth/excluded-models", known)
	}

	if err != nil && !rest.IsStatus(err, http.StatusNotFound) {
		return fetchedModels{tried: s.now, failure: s.explain(err)}
	}

	excluded := make(map[string][]string, len(*known))
	for provider, patterns := range *known {
		excluded[strings.ToLower(strings.TrimSpace(provider))] = patterns
	}

	return fetchedModels{at: s.now, tried: s.now, excluded: excluded}
}

// texts is a list of texts. What else is in its place is no list.
type texts []string

// UnmarshalJSON takes lists of texts.
func (t *texts) UnmarshalJSON(raw []byte) error {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		*t = list
	}

	return nil
}

// excludedOf returns the patterns that an account leaves out, those of its own before those of its
// provider.
func (s *session) excludedOf(file authFile, general map[string][]string) []string {
	patterns := []string(file.ExcludedModels)
	if len(patterns) == 0 && file.AccountType != accountTypeKey {
		patterns = general[file.provider()]
	}

	found := []string{}

	for _, pattern := range patterns {
		if pattern = s.hider.name(pattern); pattern != "" && !slices.Contains(found, pattern) && len(found) < maxExcluded {
			found = append(found, pattern)
		}
	}

	return found
}

// matches says whether a name fits a pattern, in which a star stands for anything.
func matches(pattern, name string) bool {
	pattern, name = strings.ToLower(pattern), strings.ToLower(name)
	parts := strings.Split(pattern, "*")

	if len(parts) == 1 {
		return pattern == name
	}

	name, ok := strings.CutPrefix(name, parts[0])
	if !ok {
		return false
	}

	for _, part := range parts[1 : len(parts)-1] {
		_, after, ok := strings.Cut(name, part)
		if !ok {
			return false
		}

		name = after
	}

	return strings.HasSuffix(name, parts[len(parts)-1])
}

// directory puts the models of all accounts together, by their names in small letters.
type directory map[string]*model

func (d directory) of(name string) *model {
	key := strings.ToLower(name)

	if d[key] == nil {
		d[key] = &model{ID: name, Providers: []string{}, Accounts: []string{}, ExcludedBy: []string{}, CoolingDown: []coolingAccount{}}
	}

	return d[key]
}

func (m *model) servedBy(one *account) {
	m.AccountsTotal++

	if len(m.Accounts) < maxModelAccounts {
		m.Accounts = append(m.Accounts, one.ID)
	}

	if !slices.Contains(m.Providers, one.Provider) {
		m.Providers = append(m.Providers, one.Provider)
	}
}

func (m *model) cools(one *account, reason string, retryAt *time.Time) {
	if len(m.CoolingDown) < maxModelAccounts {
		m.CoolingDown = append(m.CoolingDown, coolingAccount{AccountID: one.ID, Reason: reason, RetryAt: retryAt})
	}
}

// readModels turns what each account serves around, into who serves each model. The accounts are in
// the order of the files, and get their numbers.
func (s *session) readModels(files []authFile, accounts []*account, known catalog) []model {
	all, clean := directory{}, s.namer()

	for i, file := range files {
		one := accounts[i]
		one.ExcludedModels = s.excludedOf(file, known.excluded)

		if one.Status == statusDisabled {
			continue
		}

		serves := namesOf(known.models[i], clean)
		if serves != nil {
			count := len(serves)
			one.ModelsCount = &count
		}

		pauses := pausesOf(one.Models, serves)

		// Versions that do not say what an account serves still say which of it waits.
		for name := range pauses {
			if serves == nil {
				serves = map[string]apiModel{}
			}

			if _, ok := serves[name]; !ok && known.models[i] == nil {
				serves[name] = apiModel{ID: pauses[name].Model}
			}
		}

		for _, name := range slices.Sorted(maps.Keys(serves)) {
			entry := all.of(serves[name].ID)
			entry.DisplayName = cmp.Or(entry.DisplayName, serves[name].DisplayName)
			entry.OwnedBy = cmp.Or(entry.OwnedBy, serves[name].OwnedBy)
			entry.servedBy(one)

			pause, paused := pauses[name]

			switch {
			case one.Status == statusCooldown:
				// Not its own words, which would be repeated for each of its models.
				entry.cools(one, "the whole account waits", one.RetryAt)
			case one.Status == statusActive && paused:
				entry.cools(one, pause.Reason, pause.RetryAt)
			case one.Status == statusActive:
				entry.AvailableCount++
			}
		}
	}

	all.exclude(accounts)

	found := make([]model, 0, len(all))
	for _, name := range slices.Sorted(maps.Keys(all)) {
		slices.Sort(all[name].Providers)
		found = append(found, *all[name])
	}

	return found
}

// namer returns hider.name with a memory, as many accounts serve the same models.
func (s *session) namer() func(string) string {
	known := map[string]string{}

	return func(text string) string {
		clean, ok := known[text]
		if !ok {
			clean = s.hider.name(text)
			known[text] = clean
		}

		return clean
	}
}

// namesOf returns the models of one account by their names in small letters, fit for a snapshot, or
// nil if nobody knows them.
func namesOf(fetched *fetchedModels, clean func(string) string) map[string]apiModel {
	if fetched == nil {
		return nil
	}

	found := make(map[string]apiModel, len(fetched.models))

	for _, one := range fetched.models {
		if name := clean(one.ID); name != "" {
			found[strings.ToLower(name)] = apiModel{
				ID: name, DisplayName: clean(one.DisplayName), OwnedBy: clean(cmp.Or(one.OwnedBy, one.Type)),
			}
		}
	}

	return found
}

// pausesOf returns the models that wait by the names that the account serves them under, which may
// have a prefix that the cooldown does not.
func pausesOf(pauses []modelCooldown, serves map[string]apiModel) map[string]modelCooldown {
	found := make(map[string]modelCooldown, len(pauses))

	for _, pause := range pauses {
		name := strings.ToLower(pause.Model)

		if _, ok := serves[name]; !ok {
			for other := range serves {
				if strings.HasSuffix(other, "/"+name) {
					found[other] = pause
				}
			}
		}

		found[name] = pause
	}

	return found
}

// leftOutBy says whether an account leaves out a model. A pattern with a star in it says nothing about
// the models of other providers.
func (m *model) leftOutBy(one *account) bool {
	return slices.ContainsFunc(one.ExcludedModels, func(pattern string) bool {
		return matches(pattern, m.ID) && (!strings.Contains(pattern, "*") || slices.Contains(m.Providers, one.Provider))
	})
}

// exclude adds who leaves out which model. A pattern without a star names a model that perhaps
// nobody serves.
func (d directory) exclude(accounts []*account) {
	for _, one := range accounts {
		if one.Status == statusDisabled {
			continue
		}

		for _, pattern := range one.ExcludedModels {
			if !strings.Contains(pattern, "*") {
				entry := d.of(pattern)
				if entry.AccountsTotal == 0 && !slices.Contains(entry.Providers, one.Provider) {
					entry.Providers = append(entry.Providers, one.Provider)
				}
			}
		}

		for _, entry := range d {
			if len(entry.ExcludedBy) < maxModelAccounts && !slices.Contains(entry.Accounts, one.ID) && entry.leftOutBy(one) {
				entry.ExcludedBy = append(entry.ExcludedBy, one.ID)
			}
		}
	}
}

// countModels adds the models to the summary, unless there is no account whose models are known.
func (s *summary) countModels(accounts []*account, models []model) {
	total := 0

	for _, one := range models {
		if one.AccountsTotal > 0 {
			total++
		}
	}

	if slices.ContainsFunc(accounts, func(one *account) bool { return one.ModelsCount != nil }) {
		s.ModelsTotal = &total
	}
}
