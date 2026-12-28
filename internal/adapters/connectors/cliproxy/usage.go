package cliproxy

import (
	"cmp"
	"context"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
)

const (
	keyOfClient   = "client"
	keyOfProvider = "provider"

	maxModels = 100
	maxKeys   = 100
)

// statistics is what older versions, before 6.10, count for every key and model. Newer ones only
// have a queue of requests, and reading that would take them away from whoever collects them.
type statistics struct {
	Usage *struct {
		TotalRequests int64 `json:"total_requests"`
		SuccessCount  int64 `json:"success_count"`
		FailureCount  int64 `json:"failure_count"`
		TotalTokens   int64 `json:"total_tokens"`
		APIs          map[string]struct {
			TotalRequests int64 `json:"total_requests"`
			TotalTokens   int64 `json:"total_tokens"`
			Models        map[string]struct {
				TotalRequests int64           `json:"total_requests"`
				TotalTokens   int64           `json:"total_tokens"`
				Details       []requestDetail `json:"details"`
			} `json:"models"`
		} `json:"apis"`
	} `json:"usage"`
	FailedRequests int64 `json:"failed_requests"`
}

type requestDetail struct {
	Timestamp rest.Time `json:"timestamp"`
	Tokens    struct {
		Input     int64 `json:"input_tokens"`
		Output    int64 `json:"output_tokens"`
		Reasoning int64 `json:"reasoning_tokens"`
		Cached    int64 `json:"cached_tokens"`
	} `json:"tokens"`
	Failed bool `json:"failed"`
}

// keyCounts are the keys that the proxy uses itself, by provider and then by address|key.
type keyCounts map[string]map[string]struct {
	Success        int64    `json:"success"`
	Failed         int64    `json:"failed"`
	RecentRequests []bucket `json:"recent_requests"`
}

func (s *session) fetchKeyCounts(ctx context.Context) (*keyCounts, error) {
	return optional[keyCounts](ctx, s, managementPath+"/api-key-usage", newManagementPath+"/observability/usage/api-keys")
}

// secrets are the keys in there, none of which may be stored.
func (s *statistics) secrets(providers map[string]bool) []string {
	var found []string

	if s == nil || s.Usage == nil {
		return nil
	}

	for name := range s.Usage.APIs {
		if !isPublic(name, providers) {
			found = append(found, name)
		}
	}

	return found
}

// isPublic says whether requests were counted under something else than a key.
func isPublic(name string, providers map[string]bool) bool {
	return name == unknown || providers[strings.ToLower(name)] || isEndpoint(name)
}

func (k keyCounts) secrets() []string {
	var found []string

	for _, keys := range k {
		for composite := range keys {
			_, key := splitKey(composite)
			found = append(found, key)
		}
	}

	return found
}

// splitKey takes address|key apart. What has no address in front is all key.
func splitKey(composite string) (address, key string) {
	address, key, ok := strings.Cut(composite, "|")
	if !ok {
		return "", composite
	}

	return address, key
}

func hostOf(address string) string {
	parsed, err := url.Parse(address)
	if err != nil {
		return ""
	}

	return parsed.Host
}

// count adds up requests, some of which are of the last hour.
type count struct{ requests, failed, recent, recentFailed int64 }

// readUsage puts the counts together. A nil source is one that the proxy does not have.
func (s *session) readUsage(files []authFile, filesKnown bool, stats *statistics, keys *keyCounts) usage {
	found := usage{Models: []modelUsage{}, Keys: []keyUsage{}}

	var total count

	for _, file := range files {
		// Those that are a key and no more are in the other list too.
		if keys != nil && file.RuntimeOnly && file.AccountType == accountTypeKey {
			continue
		}

		recent, recentFailed := recentOf(file.RecentRequests)
		total.requests += file.Success + file.Failed
		total.failed += file.Failed
		total.recent += recent
		total.recentFailed += recentFailed
	}

	if keys != nil {
		found.Keys = s.providerKeys(*keys, &total)
	}

	known := filesKnown || keys != nil

	// Without the setting for it, older versions have statistics too, but with nothing in them.
	if stats != nil && stats.Usage != nil && (stats.Usage.TotalRequests > 0 || !known) {
		recent := s.fromStatistics(*stats, &found, files)
		total.requests, total.failed = stats.Usage.TotalRequests, max(stats.Usage.FailureCount, stats.FailedRequests)

		if total.recent == 0 {
			total.recent, total.recentFailed = recent.recent, recent.recentFailed
		}

		known = true
	}

	if known {
		found.RequestsTotal, found.RequestsFailed = &total.requests, &total.failed
		found.ErrorRatePct = rate(total.failed, total.requests)
		found.Recent = &recentUsage{
			Requests: total.recent, Failed: total.recentFailed, ErrorRatePct: rate(total.recentFailed, total.recent),
		}
	}

	return found
}

// rate is how many of some requests failed, in percent, or nil if there were none.
func rate(failed, requests int64) *float64 {
	if requests <= 0 {
		return nil
	}

	share := rest.Percent(float64(failed), float64(requests))

	return &share
}

func (s *session) providerKeys(counts keyCounts, total *count) []keyUsage {
	var (
		found = []keyUsage{}
		names = masks{}
	)

	for _, provider := range slices.Sorted(maps.Keys(counts)) {
		for _, composite := range slices.Sorted(maps.Keys(counts[provider])) {
			address, key := splitKey(composite)
			one := counts[provider][composite]
			requests := one.Success + one.Failed
			recent, recentFailed := recentOf(one.RecentRequests)

			total.requests += requests
			total.failed += one.Failed
			total.recent += recent
			total.recentFailed += recentFailed

			found = append(found, keyUsage{
				Name: names.mask(key), Kind: keyOfProvider, Provider: s.hider.clean(provider), Host: s.hider.clean(hostOf(address)),
				Requests: requests, Failed: one.Failed, ErrorRatePct: rest.Percent(float64(one.Failed), float64(requests)),
			})
		}
	}

	return topKeys(found)
}

func topKeys(keys []keyUsage) []keyUsage {
	slices.SortStableFunc(keys, func(a, b keyUsage) int { return cmp.Compare(b.Requests, a.Requests) })

	return keys[:min(len(keys), maxKeys)]
}

// fromStatistics adds the models, the keys of clients and the tokens. It returns the last hour.
func (s *session) fromStatistics(stats statistics, found *usage, files []authFile) count {
	var (
		sums                             count
		input, output, cached, reasoning int64
		models                           = map[string]*modelUsage{}
		names                            = masks{}
		providers                        = providersOf(files)
		hourAgo                          = s.now.Add(-time.Hour)
		clients                          []keyUsage
	)

	for _, name := range slices.Sorted(maps.Keys(stats.Usage.APIs)) {
		api := stats.Usage.APIs[name]
		tokens := api.TotalTokens
		client := keyUsage{Kind: keyOfClient, Requests: api.TotalRequests, TokensTotal: &tokens}

		if client.Name = s.hider.clean(name); !isPublic(name, providers) {
			client.Name = names.mask(name)
		}

		for model, counted := range api.Models {
			one := models[model]
			if one == nil {
				one = &modelUsage{Model: s.hider.name(model)}
				models[model] = one
			}

			one.Requests += counted.TotalRequests
			one.TokensTotal += counted.TotalTokens

			for _, detail := range counted.Details {
				recent := detail.Timestamp.Time != nil && detail.Timestamp.After(hourAgo)
				one.TokensInput += detail.Tokens.Input
				one.TokensOutput += detail.Tokens.Output
				one.TokensCached += detail.Tokens.Cached
				reasoning += detail.Tokens.Reasoning

				if recent {
					sums.recent++
				}

				if detail.Failed {
					one.Failed++
					client.Failed++

					if recent {
						sums.recentFailed++
					}
				}
			}
		}

		client.ErrorRatePct = rest.Percent(float64(client.Failed), float64(client.Requests))
		clients = append(clients, client)
	}

	for _, name := range slices.Sorted(maps.Keys(models)) {
		one := models[name]
		one.ErrorRatePct = rest.Percent(float64(one.Failed), float64(one.Requests))
		input, output, cached = input+one.TokensInput, output+one.TokensOutput, cached+one.TokensCached
		found.Models = append(found.Models, *one)
	}

	slices.SortStableFunc(found.Models, func(a, b modelUsage) int { return cmp.Compare(b.Requests, a.Requests) })
	found.Models = found.Models[:min(len(found.Models), maxModels)]
	found.Keys = append(topKeys(clients), found.Keys...)

	tokens := stats.Usage.TotalTokens
	found.TokensTotal, found.TokensInput, found.TokensOutput = &tokens, &input, &output
	found.TokensCached, found.TokensReasoning = &cached, &reasoning

	return sums
}

func providersOf(files []authFile) map[string]bool {
	found := map[string]bool{}
	for _, file := range files {
		found[file.provider()] = true
	}

	return found
}
