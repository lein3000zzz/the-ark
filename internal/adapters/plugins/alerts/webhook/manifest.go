package webhook

import "github.com/lein3000zzz/the-ark/internal/core/domain"

const (
	// ID is that of the plugin, and the kind of its channels.
	ID = "webhook"

	pluginVersion = "1.0.0"
)

// Manifest says what the plugin is and can do.
func (c *Channel) Manifest() domain.PluginManifest {
	return domain.PluginManifest{
		ID: ID, Name: "Webhook", Version: pluginVersion, Category: domain.PluginAlertChannel, Source: domain.PluginBuiltin,
		Description:  "Alerts as JSON, posted to an address of yours.",
		Capabilities: []domain.PluginCapability{domain.CapabilityAlertSend},
		ConfigSchema: []domain.PluginField{
			{
				Key: "timeout_sec", Label: "Timeout (seconds)", Type: domain.FieldNumber, Default: defaultTimeoutSec,
				Help: "How long the other side has to answer, from 1 to 30.",
			},
			{
				Key: "allow_insecure_tls", Label: "Accept any certificate", Type: domain.FieldBoolean, Default: false,
				Help: "Only for a server of your own with a certificate that it made itself.",
			},
		},
		SecretSchema: []domain.PluginField{
			{
				Key: "url", Label: "Address", Type: domain.FieldURL, Required: true, Secret: true,
				Placeholder: "https://hooks.example.com/ark", Help: "It is kept like a password, as such addresses often are one.",
			},
			{
				Key: "signing_secret", Label: "Signing secret", Type: domain.FieldSecret,
				Help: "With one, every request has an X-Ark-Signature-256 header to check that it is from here.",
			},
		},
	}
}
