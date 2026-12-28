package tailscale

import "github.com/lein3000zzz/the-ark/internal/core/domain"

const (
	// ID is that of the plugin, and the kind of its connectors.
	ID = "tailscale"

	pluginVersion = "1.0.0"

	widgetOverview domain.WidgetKind = "tailscale_overview"
	embedOverview  domain.EmbedKind  = "tailscale_overview"
)

// Manifest says what the plugin is and can do.
func (d *Driver) Manifest() domain.PluginManifest {
	return domain.PluginManifest{
		ID: ID, Name: "Tailscale", Version: pluginVersion, Category: domain.PluginConnector, Source: domain.PluginBuiltin,
		Description: "The devices on a tailnet, exit nodes, and keys that expire.",
		Capabilities: []domain.PluginCapability{
			domain.CapabilityPoll, domain.CapabilitySignals, domain.CapabilitySearch, domain.CapabilityEmbeds, domain.CapabilityBadges,
		},
		NavItem: &domain.PluginNavItem{Slug: ID, Label: "Tailscale", Icon: "network", Order: 20},
		ConfigSchema: []domain.PluginField{
			{
				Key: "tailnet", Label: "Tailnet", Type: domain.FieldString, Required: true, Default: "-",
				Help: "A dash is the one that the credentials belong to.",
			},
			{
				Key: "auth_mode", Label: "Sign in with", Type: domain.FieldSelect, Default: authOAuth,
				Options: []domain.FieldOption{{Value: authOAuth, Label: "OAuth client"}, {Value: authAPIKey, Label: "API key"}},
			},
			{
				Key: "base_url", Label: "Address of the API", Type: domain.FieldURL, Placeholder: defaultBaseURL,
				Help: "Only for a control server of your own.",
			},
			{
				Key: "expiry_warn_days", Label: "Warn before (days)", Type: domain.FieldNumber, Default: defaultWarnDays,
				Help: "How early a key counts as expiring soon.",
			},
		},
		SecretSchema: []domain.PluginField{
			{Key: "client_id", Label: "Client ID", Type: domain.FieldString, Help: "For an OAuth client."},
			{Key: "client_secret", Label: "Client secret", Type: domain.FieldSecret, Placeholder: "tskey-client-…", Help: "For an OAuth client."},
			{
				Key: "api_key", Label: "API key", Type: domain.FieldSecret, Placeholder: "tskey-api-…",
				Help: "Instead of an OAuth client. It lasts 90 days at most.",
			},
		},
		WidgetSpecs: []domain.WidgetSpec{{
			Kind: widgetOverview, Title: "Tailscale", Description: "How many devices are online, and whose keys expire.",
			DefaultColSpan: 2, DefaultW: 6, DefaultH: 3, RequiresConnector: true,
		}},
		EmbedSpecs: []domain.EmbedSpec{{
			Kind: embedOverview, Title: "Tailscale", Description: "How many devices are online, and whether keys expire.",
			NeedsSource: true, NeedsHistory: true, DefaultBadgeLabel: "Tailscale", Section: "tailscale",
		}},
	}
}
