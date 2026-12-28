package cliproxy

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
)

const (
	statusActive   = "active"
	statusCooldown = "cooldown"
	statusDisabled = "disabled"
	statusError    = "error"

	accountTypeKey = "api_key"
	unknown        = "unknown"

	maxAccounts       = 200
	maxModelCooldowns = 20

	// bucketLength is the time that each number of recent requests is for.
	bucketLength = 10 * time.Minute
	// recentBuckets make up an hour.
	recentBuckets = int(time.Hour / bucketLength)
)

// text is a text that some versions write as a number.
type text string

// UnmarshalJSON takes texts and numbers.
func (t *text) UnmarshalJSON(raw []byte) error {
	var value string
	if json.Unmarshal(raw, &value) == nil {
		*t = text(value)

		return nil
	}

	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		*t = text(number)
	}

	return nil
}

// number is a whole number that some versions write as a text, or nil if there is none.
type number struct{ value *int64 }

// UnmarshalJSON takes numbers and texts. What is neither is no number.
func (n *number) UnmarshalJSON(raw []byte) error {
	var written text
	if err := written.UnmarshalJSON(raw); err != nil {
		return err
	}

	if value, err := strconv.ParseInt(strings.TrimSpace(string(written)), 10, 64); err == nil {
		n.value = &value
	}

	return nil
}

// bucket is how many requests there were in some minutes. A list of them ends with now.
type bucket struct {
	Success int64 `json:"success"`
	Failed  int64 `json:"failed"`
}

// authFile is an account, which the proxy keeps in a file.
type authFile struct {
	ID            string `json:"id"`
	AuthIndex     text   `json:"auth_index"`
	Name          string `json:"name"`
	Type          string `json:"type"`
	Provider      string `json:"provider"`
	Label         string `json:"label"`
	Email         string `json:"email"`
	AccountType   string `json:"account_type"`
	Account       string `json:"account"`
	Status        string `json:"status"`
	StatusMessage string `json:"status_message"`
	Disabled      bool   `json:"disabled"`
	Unavailable   bool   `json:"unavailable"`
	RuntimeOnly   bool   `json:"runtime_only"`
	Success       int64  `json:"success"`
	Failed        int64  `json:"failed"`

	RecentRequests []bucket  `json:"recent_requests"`
	NextRetryAfter rest.Time `json:"next_retry_after"`
	UpdatedAt      rest.Time `json:"updated_at"`
	LastRefresh    rest.Time `json:"last_refresh"`
	ModTime        rest.Time `json:"modtime"`

	Cooldowns []struct {
		// Scope is credential for all of it, or model.
		Scope    string    `json:"scope"`
		ModelKey string    `json:"model_key"`
		Reason   string    `json:"reason"`
		RetryAt  rest.Time `json:"retry_at"`
	} `json:"cooldowns"`

	Quota         observation            `json:"quota"`
	ModelQuotas   map[string]observation `json:"model_quotas"`
	SupportsQuota bool                   `json:"supports_quota"`
	// QuotaPluginID is who would be asked. Only newer versions say so.
	QuotaPluginID string `json:"quota_plugin_id"`

	Priority       number `json:"priority"`
	Weight         number `json:"weight"`
	ExcludedModels texts  `json:"excluded_models"`
}

func (f authFile) provider() string {
	return strings.ToLower(strings.TrimSpace(cmp.Or(f.Provider, f.Type, unknown)))
}

// id is what links lead to. The index stays the same for as long as the account does.
func (f authFile) id() string { return cmp.Or(string(f.AuthIndex), f.ID, f.Name) }

// ownKey is the key that the account consists of, if it is no more than that. Older versions send
// it along.
func (f authFile) ownKey() string {
	if f.AccountType == accountTypeKey {
		return f.Account
	}

	return ""
}

func (f authFile) label(names masks) string {
	if key := f.ownKey(); key != "" {
		return names.mask(key)
	}

	return cmp.Or(strings.TrimSpace(f.Email), strings.TrimSpace(f.Account), strings.TrimSpace(f.Label),
		strings.TrimSuffix(f.Name, ".json"), f.ID, "Account")
}

// describe says how an account is doing, with all of the models that pause. The error of a cooldown that is over is an old one: the
// account gets the next request, and may well work.
func (f authFile) describe(h hider, names masks, now time.Time) account {
	described := account{
		ID: h.clean(f.id()), Provider: h.clean(f.provider()), Label: h.clean(f.label(names)),
		Status: statusActive, Models: []modelCooldown{}, Requests: f.Success + f.Failed, Failed: f.Failed,
		UpdatedAt: cmp.Or(f.UpdatedAt.Time, f.LastRefresh.Time, f.ModTime.Time),
		AuthIndex: h.clean(string(f.AuthIndex)), FileName: h.clean(f.Name), RuntimeOnly: f.RuntimeOnly,
		Priority: f.Priority.value, Weight: f.Weight.value, SupportsQuota: f.SupportsQuota,
		Recent:       append([]bucket{}, f.RecentRequests[max(0, len(f.RecentRequests)-recentBuckets):]...),
		QuotaSummary: []quotaMetric{}, ExcludedModels: []string{},
	}

	var (
		retry  = f.NextRetryAfter.Time
		reason string
		// paused is that the proxy itself says that all of the account waits.
		paused bool
	)

	for _, cooldown := range f.Cooldowns {
		if cooldown.RetryAt.Time != nil && !cooldown.RetryAt.After(now) {
			continue
		}

		cause := strings.ReplaceAll(h.clean(cooldown.Reason), "_", " ")

		switch {
		case cooldown.Scope != "model":
			paused, reason, retry = true, cause, cmp.Or(cooldown.RetryAt.Time, retry)
		default:
			described.Models = append(described.Models, modelCooldown{
				Model: h.name(cooldown.ModelKey), Reason: cause, RetryAt: cooldown.RetryAt.Time,
			})
		}
	}

	waiting := retry != nil && retry.After(now)
	over := retry != nil && !waiting
	failing := f.Unavailable || strings.EqualFold(f.Status, statusError)

	switch {
	case f.Disabled || strings.EqualFold(f.Status, statusDisabled):
		described.Status = statusDisabled
	case paused || (failing && waiting):
		described.Status, described.RetryAt = statusCooldown, retry
	case failing && !over:
		described.Status = statusError
	case strings.EqualFold(f.Status, "pending"):
		// Such as for a second factor.
		described.Status, reason = statusError, "waiting for someone to finish signing in"
	}

	if described.Status != statusActive {
		described.Message = cmp.Or(h.clean(message(f.StatusMessage)), reason)
	}

	return described
}

func compareAccounts(a, b *account) int {
	return cmp.Or(cmp.Compare(a.Provider, b.Provider), cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)),
		cmp.Compare(a.ID, b.ID))
}

// count adds the accounts to the summary.
func (s *summary) count(accounts []*account) {
	var healthy, cooldown, failed, disabled int

	for _, one := range accounts {
		switch one.Status {
		case statusActive:
			healthy++
		case statusCooldown:
			cooldown++
		case statusDisabled:
			disabled++
		default:
			failed++
		}
	}

	total := len(accounts)
	s.AccountsTotal, s.AccountsHealthy, s.AccountsCooldown, s.AccountsError, s.AccountsDisabled =
		&total, &healthy, &cooldown, &failed, &disabled
}

// recentOf adds up the last hour.
func recentOf(buckets []bucket) (requests, failed int64) {
	for _, one := range buckets[max(0, len(buckets)-recentBuckets):] {
		requests += one.Success + one.Failed
		failed += one.Failed
	}

	return requests, failed
}

// readAccounts describes the files, one by one. Keys that begin alike get their numbers in a steady
// order, whatever that of the files is.
func (s *session) readAccounts(files []authFile) []*account {
	order := make([]int, len(files))
	for i := range files {
		order[i] = i
	}

	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(files[a].id(), files[b].id()) })

	names := masks{}
	accounts := make([]*account, len(files))

	for _, i := range order {
		described := files[i].describe(s.hider, names, s.now)
		accounts[i] = &described
	}

	return accounts
}
