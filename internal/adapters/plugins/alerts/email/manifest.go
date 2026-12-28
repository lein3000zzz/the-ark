package email

import "github.com/lein3000zzz/the-ark/internal/core/domain"

const (
	// ID is that of the plugin, and the kind of its channels.
	ID = "email"

	pluginVersion = "1.0.0"
)

// Manifest says what the plugin is and can do.
func (c *Channel) Manifest() domain.PluginManifest {
	return domain.PluginManifest{
		ID: ID, Name: "Email", Version: pluginVersion, Category: domain.PluginAlertChannel, Source: domain.PluginBuiltin,
		Description:  "Alerts by mail, through the mail server of The Ark.",
		Capabilities: []domain.PluginCapability{domain.CapabilityAlertSend},
		ConfigSchema: []domain.PluginField{
			{
				Key: "to", Label: "To", Type: domain.FieldString, Placeholder: "you@example.com",
				Help: "Left empty, it is the address of the admin.",
			},
			{
				Key: "subject_prefix", Label: "Start of the subject", Type: domain.FieldString, Default: defaultPrefix,
				Help: "It comes before every subject, for a filter to go by.",
			},
		},
	}
}
