package cliproxy

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// Limits on what is sent to a proxy, and on what is read from its logs.
const (
	MaxProxyLogLines     = 1000
	DefaultProxyLogLines = 200
	// MaxProxyLogText is how much of a file is shown, in bytes.
	MaxProxyLogText = 256 * 1024

	maxProxyName   = 255
	maxProxyCursor = 2048
)

// ProxyAction is what can be done to a CLIProxyAPI.
type ProxyAction string

// What can be done.
const (
	// ProxyRefreshQuota asks the providers anew, whatever was heard from them lately.
	ProxyRefreshQuota ProxyAction = "refresh_quota"
	// ProxyRefreshModels has the proxy load its catalogs of models again.
	ProxyRefreshModels ProxyAction = "refresh_models"
	// ProxyResetCooldown puts an account that waits back into use.
	ProxyResetCooldown ProxyAction = "reset_cooldown"
	// ProxyResetQuota asks the provider itself to start the quota over.
	ProxyResetQuota ProxyAction = "reset_quota"
	// ProxySetCredentialStatus turns an account on or off.
	ProxySetCredentialStatus ProxyAction = "set_credential_status" //nolint:gosec // G101: the name of an action.
	// ProxyVerifyCredential sends a small request through an account.
	ProxyVerifyCredential ProxyAction = "verify_credential" //nolint:gosec // G101: the name of an action.
	// ProxyRefreshCredentials renews the tokens of all accounts.
	ProxyRefreshCredentials ProxyAction = "refresh_credentials" //nolint:gosec // G101: the name of an action.
	// ProxySetSwitch changes one of the settings of the proxy.
	ProxySetSwitch ProxyAction = "set_switch"
)

// Guarded says whether the action changes something, and so has to be allowed in the config of the
// connector. The others only make what is read newer.
func (a ProxyAction) Guarded() bool { return a != ProxyRefreshQuota && a != ProxyRefreshModels }

// ProxySwitch is a setting of a CLIProxyAPI that is on or off.
type ProxySwitch string

// The settings there are.
const (
	ProxySwitchProject      ProxySwitch = "switch_project"
	ProxySwitchPreviewModel ProxySwitch = "switch_preview_model"
	ProxyDebug              ProxySwitch = "debug"
	ProxyRequestLog         ProxySwitch = "request_log"
	ProxyLoggingToFile      ProxySwitch = "logging_to_file"
	ProxyUsageStatistics    ProxySwitch = "usage_statistics_enabled"
)

// ProxySwitches lists the settings there are.
func ProxySwitches() []ProxySwitch {
	return []ProxySwitch{
		ProxySwitchProject, ProxySwitchPreviewModel, ProxyDebug, ProxyRequestLog, ProxyLoggingToFile, ProxyUsageStatistics,
	}
}

var (
	authIndexStructure = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	pluginIDStructure  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	logCursorStructure = regexp.MustCompile(`^[A-Za-z0-9_-]*$`)
	errorLogStructure  = regexp.MustCompile(`^error-[A-Za-z0-9._-]{1,240}\.log$`)
)

// ValidPluginID says whether an ID can be a plugin's. It becomes part of a path, so it must not be
// able to lead anywhere else.
func ValidPluginID(id string) bool {
	return pluginIDStructure.MatchString(id) && !strings.Contains(id, "..")
}

// ValidProxyErrorLog says whether a name can be that of a file with an error in it. It becomes part
// of a path too.
func ValidProxyErrorLog(name string) bool {
	return errorLogStructure.MatchString(name) && !strings.Contains(name, "..")
}

// validCredentialName says whether a name can be that of an account's file. The proxy keeps them all
// in one directory.
func validCredentialName(name string) bool {
	return name != "" && len(name) <= maxProxyName && strings.TrimSpace(name) == name &&
		!strings.ContainsAny(name, `/\`) && !strings.Contains(name, "..") && !strings.ContainsFunc(name, unicode.IsControl)
}

// ProxyCommand is one action on a CLIProxyAPI. What an action has no use for must be empty.
type ProxyCommand struct {
	Action ProxyAction `json:"action"`
	// AuthIndex and Name say which account it is about. Either is enough where one is needed.
	AuthIndex string      `json:"auth_index"`
	Name      string      `json:"name"`
	PluginID  string      `json:"plugin_id"`
	Disabled  *bool       `json:"disabled"`
	Switch    ProxySwitch `json:"key"`
	Value     *bool       `json:"value"`
}

// proxyFields are what a command can have besides its action.
type proxyFields struct {
	index, name, plugin, disabled, value bool
}

// Validate says what is wrong with the command, whatever accounts there are.
func (c ProxyCommand) Validate() error {
	var allowed, needed proxyFields

	switch c.Action {
	case ProxyRefreshQuota:
		allowed.index = true
	case ProxyRefreshModels, ProxyRefreshCredentials:
	case ProxyResetCooldown:
		allowed.index, needed.index = true, true
	case ProxyResetQuota:
		allowed.index, allowed.plugin, needed.index = true, true, true
	case ProxySetCredentialStatus:
		allowed.index, allowed.name, allowed.disabled, needed.name, needed.disabled = true, true, true, true, true
	case ProxyVerifyCredential:
		allowed.index, allowed.name, needed.name = true, true, true
	case ProxySetSwitch:
		allowed.value, needed.value = true, true
	default:
		return domain.Invalid("there is no such action")
	}

	return c.check(allowed, needed)
}

func (c ProxyCommand) check(allowed, needed proxyFields) error {
	switch {
	case (c.AuthIndex != "" && !allowed.index) || (c.Name != "" && !allowed.name):
		return domain.Invalid("this action is not about one account")
	case c.PluginID != "" && !allowed.plugin:
		return domain.Invalid("this action is not about a plugin")
	case c.Disabled != nil && !allowed.disabled:
		return domain.Invalid("this action does not turn an account on or off")
	case (c.Switch != "" || c.Value != nil) && !allowed.value:
		return domain.Invalid("this action does not change a setting")
	case needed.index && c.AuthIndex == "":
		return domain.Invalid("auth_index is needed, to say which account")
	case needed.name && c.AuthIndex == "" && c.Name == "":
		return domain.Invalid("auth_index or name is needed, to say which account")
	case needed.disabled && c.Disabled == nil:
		return domain.Invalid("disabled is needed, to say whether to turn the account off")
	case needed.value && !slices.Contains(ProxySwitches(), c.Switch):
		return domain.Invalid("there is no such setting")
	case needed.value && c.Value == nil:
		return domain.Invalid("value is needed, to say whether to turn the setting on")
	case c.AuthIndex != "" && !authIndexStructure.MatchString(c.AuthIndex):
		return domain.Invalid("auth_index may only have letters, digits, dashes and underscores")
	case c.Name != "" && !validCredentialName(c.Name):
		return domain.Invalid("the name must be that of a file, without a path")
	case c.PluginID != "" && !ValidPluginID(c.PluginID):
		return domain.Invalid("the plugin's ID may only have letters, digits, dots, dashes and underscores")
	default:
		return nil
	}
}

// ProxyOutcome is what came of an action.
type ProxyOutcome struct {
	// Account is the one it was about, as the pages call it.
	Account string
	// Message is what else there is to say, or empty.
	Message string
}

// ProxyLogQuery is which part of a proxy's log to read.
type ProxyLogQuery struct {
	// Cursor is where the last answer ended. Without it, the end of the log is read.
	Cursor string `json:"cursor"`
	Limit  int    `json:"limit"`
}

// Validate says what is wrong with the query.
func (q ProxyLogQuery) Validate() error {
	switch {
	case len(q.Cursor) > maxProxyCursor || !logCursorStructure.MatchString(q.Cursor):
		return domain.Invalid("the cursor is not one that came with an answer")
	case q.Limit < 1 || q.Limit > MaxProxyLogLines:
		return domain.Invalid("the limit must be from 1 to %d lines", MaxProxyLogLines)
	default:
		return nil
	}
}

// ProxyLogs is a part of a proxy's log, without the credentials in it.
type ProxyLogs struct {
	// Enabled is false if the proxy does not write its log to a file, so that there is none.
	Enabled    bool     `json:"logging_to_file"`
	Lines      []string `json:"lines"`
	NextCursor string   `json:"next_cursor"`
	// Reset says that the log does not go on from the cursor, so this is the end of it instead.
	Reset bool `json:"cursor_reset"`
}

// ProxyErrorLog is a file that the proxy has written about a request that failed.
type ProxyErrorLog struct {
	Name       string    `json:"name"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modified_at"`
}

// ProxyErrorText is what is in such a file, without the credentials.
type ProxyErrorText struct {
	Name string `json:"name"`
	Text string `json:"text"`
	// Truncated says that the middle of it was left out.
	Truncated bool `json:"truncated"`
}
