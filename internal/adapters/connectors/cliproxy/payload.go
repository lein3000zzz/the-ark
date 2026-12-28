package cliproxy

import (
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// payload is a snapshot of the proxy. Its fields are what the pages read. A nil is something
// that this version of the proxy does not say.
type payload struct {
	Summary  summary       `json:"summary"`
	InFlight *inFlight     `json:"in_flight"`
	Accounts []*account    `json:"accounts"`
	Quotas   []quotaWindow `json:"quotas"`
	// Models are what the accounts serve, by name.
	Models  []model  `json:"models"`
	Plugins []plugin `json:"plugins"`
	// Switches are settings that are on or off, or nil if this version does not have them.
	Switches map[domain.ProxySwitch]*bool `json:"switches"`
	Usage    usage                        `json:"usage"`
	// Capabilities say what this dashboard may do there.
	Capabilities capabilities `json:"capabilities"`
	// Notes say what could not be read, and why.
	Notes []note `json:"notes"`
}

type summary struct {
	Version string `json:"version"`
	// LatestVersion is the newest release there is, or empty when nobody could tell.
	LatestVersion   string `json:"latest_version"`
	UpdateAvailable bool   `json:"update_available"`
	InFlight        *int64 `json:"in_flight"`

	AccountsTotal    *int `json:"accounts_total"`
	AccountsHealthy  *int `json:"accounts_healthy"`
	AccountsCooldown *int `json:"accounts_cooldown"`
	AccountsError    *int `json:"accounts_error"`
	AccountsDisabled *int `json:"accounts_disabled"`

	// ModelsTotal is how many models the accounts serve, or nil if this version does not say.
	ModelsTotal *int `json:"models_total"`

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

type capabilities struct {
	AllowManagementActions bool `json:"allow_management_actions"`
}

type account struct {
	ID string `json:"id"`
	// AuthIndex is what actions name the account by. Some lists of accounts are without it.
	AuthIndex string `json:"auth_index"`
	// FileName may have parts of it hidden, if they look like a key.
	FileName string `json:"file_name"`
	// RuntimeOnly is for a key from the config of the proxy. While it is off, it is not in the list.
	RuntimeOnly bool   `json:"runtime_only"`
	Provider    string `json:"provider"`
	Label       string `json:"label"`
	Plan        string `json:"plan"`
	Tier        string `json:"tier"`
	TierID      string `json:"tier_id"`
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

	// Priority and Weight are nil unless they were set.
	Priority *int64 `json:"priority"`
	Weight   *int64 `json:"weight"`
	// Recent are the requests of the last hour, in parts of ten minutes, and end with now.
	Recent []bucket `json:"recent_requests"`

	SupportsQuota bool `json:"supports_quota"`
	// QuotaSummary are the balances and limits that are not a part of something.
	QuotaSummary []quotaMetric `json:"quota_summary"`
	// QuotaObservedAt is when the provider was last asked.
	QuotaObservedAt *time.Time `json:"quota_observed_at"`

	// ModelsCount is nil if nobody knows.
	ModelsCount *int `json:"models_count"`
	// ExcludedModels are names of models, or patterns with a star in them.
	ExcludedModels []string `json:"excluded_models"`
}

// quotaMetric is a number that a provider has for an account, such as a balance.
type quotaMetric struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
	// Format is number or currency. Currency is its code, such as EUR.
	Format   string `json:"format"`
	Currency string `json:"currency"`
	// Plugin is the ID of the plugin that said so, or empty.
	Plugin string `json:"plugin"`
}

// model is a model that some of the accounts serve, or leave out.
type model struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"display_name"`
	OwnedBy     string   `json:"owned_by"`
	Providers   []string `json:"providers"`
	// Accounts are the IDs of those that serve it, and AccountsTotal is how many there are.
	Accounts      []string `json:"accounts"`
	AccountsTotal int      `json:"accounts_total"`
	// AvailableCount is how many of them would take a request now.
	AvailableCount int              `json:"available_count"`
	ExcludedBy     []string         `json:"excluded_by"`
	CoolingDown    []coolingAccount `json:"cooling_down"`
}

type coolingAccount struct {
	AccountID string     `json:"account_id"`
	Reason    string     `json:"reason"`
	RetryAt   *time.Time `json:"retry_at"`
}

type plugin struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
	// Enabled is what the config says, and EffectiveEnabled whether it runs.
	Enabled          bool   `json:"enabled"`
	EffectiveEnabled bool   `json:"effective_enabled"`
	Priority         *int64 `json:"priority"`
	SupportsOAuth    bool   `json:"supports_oauth"`
	SupportsQuota    bool   `json:"supports_quota"`
	QuotaProvider    string `json:"quota_provider"`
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
	Group  string `json:"group"`
	Window string `json:"window"`
	// Description is what else the provider says about the window.
	Description string `json:"description"`
	// Plugin is the ID of the plugin that said so, or empty.
	Plugin       string     `json:"plugin"`
	RemainingPct float64    `json:"remaining_pct"`
	ResetsAt     *time.Time `json:"resets_at"`
	// ObservedAt is when the provider last said so.
	ObservedAt *time.Time `json:"observed_at"`
	// ServerTimeOffsetMS is how far the provider's clock, which ResetsAt goes by, is ahead.
	ServerTimeOffsetMS int64 `json:"server_time_offset_ms"`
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
	// Part is accounts, in_flight, usage, api_keys, quotas, models or plugins.
	Part    string `json:"part"`
	Message string `json:"message"`
}
