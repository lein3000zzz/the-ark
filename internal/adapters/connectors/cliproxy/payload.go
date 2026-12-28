package cliproxy

import "time"

// payload is a snapshot of the proxy. Its fields are what the pages read. A nil is something
// that this version of the proxy does not say.
type payload struct {
	Summary  summary       `json:"summary"`
	InFlight *inFlight     `json:"in_flight"`
	Accounts []account     `json:"accounts"`
	Quotas   []quotaWindow `json:"quotas"`
	Usage    usage         `json:"usage"`
	// Notes say what could not be read, and why.
	Notes []note `json:"notes"`
}

type summary struct {
	Version  string `json:"version"`
	InFlight *int64 `json:"in_flight"`

	AccountsTotal    *int `json:"accounts_total"`
	AccountsHealthy  *int `json:"accounts_healthy"`
	AccountsCooldown *int `json:"accounts_cooldown"`
	AccountsError    *int `json:"accounts_error"`
	AccountsDisabled *int `json:"accounts_disabled"`

	// The numbers of requests and tokens are since the proxy was started.
	RequestsTotal  *int64   `json:"requests_total"`
	RequestsFailed *int64   `json:"requests_failed"`
	ErrorRatePct   *float64 `json:"error_rate_pct"`
	TokensTotal    *int64   `json:"tokens_total"`
	// RecentErrorRatePct is of the last hour, or nil without a request in it.
	RecentErrorRatePct *float64 `json:"recent_error_rate_pct"`

	// LowestQuotas has the window of each provider that has the least left.
	LowestQuotas []lowestQuota `json:"lowest_quotas"`
}

type lowestQuota struct {
	Provider     string     `json:"provider"`
	Key          string     `json:"key"`
	Account      string     `json:"account"`
	Window       string     `json:"window"`
	RemainingPct float64    `json:"remaining_pct"`
	ResetsAt     *time.Time `json:"resets_at"`
}

type inFlight struct {
	Total           int64            `json:"total"`
	OldestStartedAt *time.Time       `json:"oldest_started_at"`
	ByProvider      map[string]int64 `json:"by_provider"`
}

type account struct {
	ID       string `json:"id"`
	Provider string `json:"provider"`
	Label    string `json:"label"`
	Plan     string `json:"plan"`
	// Status is active, cooldown, disabled or error.
	Status  string `json:"status"`
	Message string `json:"message"`
	// RetryAt is when it is tried again.
	RetryAt *time.Time `json:"retry_at"`
	// Models are those that pause while the account goes on with the others.
	Models    []modelCooldown `json:"model_cooldowns"`
	Requests  int64           `json:"requests"`
	Failed    int64           `json:"failed"`
	UpdatedAt *time.Time      `json:"updated_at"`
}

type modelCooldown struct {
	Model   string     `json:"model"`
	Reason  string     `json:"reason"`
	RetryAt *time.Time `json:"retry_at"`
}

// quotaWindow is what is left of an account's quota for some time, such as five hours.
type quotaWindow struct {
	AccountID string `json:"account_id"`
	Provider  string `json:"provider"`
	Account   string `json:"account"`
	// Group is what it is a limit on, or empty for everything.
	Group        string     `json:"group"`
	Window       string     `json:"window"`
	RemainingPct float64    `json:"remaining_pct"`
	ResetsAt     *time.Time `json:"resets_at"`
	// ObservedAt is when the provider last said so.
	ObservedAt *time.Time `json:"observed_at"`
	// Renewed says that the window has ended since, so that all of the next one is left.
	Renewed bool `json:"renewed"`
	// Disabled says that the account is not used, so that nothing depends on this.
	Disabled bool `json:"disabled"`
}

type usage struct {
	RequestsTotal  *int64   `json:"requests_total"`
	RequestsFailed *int64   `json:"requests_failed"`
	ErrorRatePct   *float64 `json:"error_rate_pct"`

	TokensTotal     *int64 `json:"tokens_total"`
	TokensInput     *int64 `json:"tokens_input"`
	TokensOutput    *int64 `json:"tokens_output"`
	TokensCached    *int64 `json:"tokens_cached"`
	TokensReasoning *int64 `json:"tokens_reasoning"`

	Recent *recentUsage `json:"recent"`
	Models []modelUsage `json:"models"`
	Keys   []keyUsage   `json:"api_keys"`
}

// recentUsage is about the last hour.
type recentUsage struct {
	Requests     int64    `json:"requests"`
	Failed       int64    `json:"failed"`
	ErrorRatePct *float64 `json:"error_rate_pct"`
}

type modelUsage struct {
	Model        string  `json:"model"`
	Requests     int64   `json:"requests"`
	Failed       int64   `json:"failed"`
	ErrorRatePct float64 `json:"error_rate_pct"`
	TokensTotal  int64   `json:"tokens_total"`
	TokensInput  int64   `json:"tokens_input"`
	TokensOutput int64   `json:"tokens_output"`
	TokensCached int64   `json:"tokens_cached"`
}

type keyUsage struct {
	// Name is the start of the key, never all of it.
	Name string `json:"name"`
	// Kind is client for a key that the proxy gave out, and provider for one that it uses itself.
	Kind         string  `json:"kind"`
	Provider     string  `json:"provider"`
	Host         string  `json:"host"`
	Requests     int64   `json:"requests"`
	Failed       int64   `json:"failed"`
	ErrorRatePct float64 `json:"error_rate_pct"`
	// TokensTotal is nil for the keys of providers, whose tokens nobody counts.
	TokensTotal *int64 `json:"tokens_total"`
}

type note struct {
	// Part is accounts, in_flight, usage, api_keys or quotas.
	Part    string `json:"part"`
	Message string `json:"message"`
}
