package cliproxy

import "github.com/lein3000zzz/the-ark/internal/core/domain"

const (
	// ID is that of the plugin, and the kind of its connectors.
	ID = "cliproxy"

	pluginVersion = "1.0.0"

	widgetOverview domain.WidgetKind = "cliproxy_overview"
	embedOverview  domain.EmbedKind  = "cliproxy_overview"

	// ActionManage looks after the proxy. Which of several things to do is one of its parameters.
	ActionManage = "manage"

	// QueryLogs reads the log of the proxy.
	QueryLogs = "logs"
	// QueryErrorLogs lists the files about requests that failed.
	QueryErrorLogs = "error_logs"
	// QueryErrorLog reads one of them.
	QueryErrorLog = "error_log"
)

// Manifest says what the plugin is and can do.
func (d *Driver) Manifest() domain.PluginManifest {
	return domain.PluginManifest{
		ID: ID, Name: "CLIProxy", Version: pluginVersion, Category: domain.PluginConnector, Source: domain.PluginBuiltin,
		Description: "Quotas, models, accounts and logs of a CLIProxyAPI.",
		Capabilities: []domain.PluginCapability{
			domain.CapabilityPoll, domain.CapabilitySignals, domain.CapabilitySearch, domain.CapabilityActions, domain.CapabilityQueries,
			domain.CapabilityEmbeds, domain.CapabilityBadges,
		},
		NavItem: &domain.PluginNavItem{Slug: ID, Label: "CLIProxy", Icon: "terminal", Order: 40},
		ConfigSchema: []domain.PluginField{
			{
				Key: "base_url", Label: "Address", Type: domain.FieldURL, Required: true, Placeholder: "http://proxy.example.com:8317",
				Help: "Where clients reach it, without /v1.",
			},
			{
				Key: "tls_skip_verify", Label: "Accept any certificate", Type: domain.FieldBoolean, Default: false,
				Help: "Anyone between here and there could then read the key, which may change everything about the proxy.",
			},
			{
				Key: "allow_management_actions", Label: "Allow management actions", Type: domain.FieldBoolean, Default: false,
				Help: "Lets this dashboard turn accounts on and off, reset quotas and cooldowns, renew tokens and change settings of the proxy.",
			},
		},
		SecretSchema: []domain.PluginField{{
			Key: "management_key", Label: "Management key", Type: domain.FieldSecret, Required: true, Help: "Not one of the keys that clients use.",
		}},
		WidgetSpecs: []domain.WidgetSpec{{
			Kind: widgetOverview, Title: "CLIProxy", Description: "Requests, accounts, and the quotas that have the least left.",
			DefaultColSpan: 2, DefaultW: 6, DefaultH: 4, RequiresConnector: true,
		}},
		EmbedSpecs: []domain.EmbedSpec{{
			Kind: embedOverview, Title: "CLIProxy", Description: "Requests in flight, healthy accounts, and what is left of the quotas.",
			NeedsSource: true, DefaultBadgeLabel: "CLIProxy", Section: "cliproxy",
		}},
		ActionSpecs: []domain.ActionSpec{{
			Name: ActionManage, Label: "Manage", Description: "Look after the accounts, the quotas and the settings of the proxy.",
			Dangerous: true, ConfigGate: "allow_management_actions",
		}},
		QuerySpecs: []domain.QuerySpec{
			{Name: QueryLogs, Label: "Log", Description: "The end of the log, or what came after a cursor."},
			{Name: QueryErrorLogs, Label: "Error logs", Description: "The files about requests that failed, the newest first."},
			{Name: QueryErrorLog, Label: "Error log", Description: "One of those files."},
		},
	}
}
