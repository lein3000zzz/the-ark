package grafana

import "github.com/lein3000zzz/the-ark/internal/core/domain"

const (
	// ID is that of the plugin, and the kind of its connectors.
	ID = "grafana"

	pluginVersion = "1.0.0"

	widgetAlerts domain.WidgetKind = "grafana_alerts"
	embedAlerts  domain.EmbedKind  = "grafana_alerts"
	embedMetric  domain.EmbedKind  = "grafana_metric"
)

// Manifest says what the plugin is and can do.
func (d *Driver) Manifest() domain.PluginManifest {
	return domain.PluginManifest{
		ID: ID, Name: "Grafana", Version: pluginVersion, Category: domain.PluginConnector, Source: domain.PluginBuiltin,
		Description: "Alerts, dashboards, and numbers from the data sources of Grafana.",
		Capabilities: []domain.PluginCapability{
			domain.CapabilityPoll, domain.CapabilitySignals, domain.CapabilitySearch, domain.CapabilityEmbeds, domain.CapabilityBadges,
		},
		NavItem: &domain.PluginNavItem{Slug: ID, Label: "Grafana", Icon: "chart-line", Order: 30},
		ConfigSchema: []domain.PluginField{
			{
				Key: "base_url", Label: "Address", Type: domain.FieldURL, Required: true, Placeholder: "https://grafana.example.com",
				Help: "Where Grafana is, with its path if it has one.",
			},
			{
				Key: "tls_skip_verify", Label: "Accept any certificate", Type: domain.FieldBoolean, Default: false,
				Help: "Anyone between here and there could then read the token.",
			},
			{Key: "dashboard_tag", Label: "Only dashboards with the tag", Type: domain.FieldString},
			{Key: "starred_only", Label: "Only starred dashboards", Type: domain.FieldBoolean, Default: false},
			{
				Key: "queries", Label: "Metrics", Type: domain.FieldJSON,
				Help: "A list of up to 12, each with id, title, datasource_uid, expr, unit and legend.",
			},
		},
		SecretSchema: []domain.PluginField{{
			Key: "service_account_token", Label: "Service account token", Type: domain.FieldSecret, Required: true, Placeholder: "glsa_…",
		}},
		WidgetSpecs: []domain.WidgetSpec{{
			Kind: widgetAlerts, Title: "Grafana alerts", Description: "How many alerts are firing or about to, and whether the metrics work.",
			DefaultColSpan: 2, DefaultW: 6, DefaultH: 3, RequiresConnector: true,
		}},
		EmbedSpecs: []domain.EmbedSpec{
			{
				Kind: embedAlerts, Title: "Grafana alerts", Description: "How many alerts are firing or about to.",
				NeedsSource: true, DefaultBadgeLabel: "Grafana", Section: "grafana_alerts",
				ConfigFields: []domain.PluginField{{
					Key: domain.EmbedFieldShowAlertNames, Label: "Show the names of alerts that fire", Type: domain.FieldBoolean,
					Help: "Only their names. Without this there are only numbers.",
				}},
			},
			{
				Kind: embedMetric, Title: "Grafana metric",
				Description: "One of the numbers that a Grafana connector reads, over the last hour.",
				NeedsSource: true, Section: "grafana_metric",
				ConfigFields: []domain.PluginField{{
					Key: domain.EmbedFieldQueryID, Label: "Metric", Type: domain.FieldString, Required: true,
					Help: "The id of a metric of the connector.",
				}},
			},
		},
	}
}
