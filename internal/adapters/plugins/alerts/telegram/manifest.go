package telegram

import "github.com/lein3000zzz/the-ark/internal/core/domain"

const (
	// ID is that of the plugin, and the kind of its channels.
	ID = "telegram"

	pluginVersion = "1.0.0"
)

// Manifest says what the plugin is and can do.
func (c *Channel) Manifest() domain.PluginManifest {
	return domain.PluginManifest{
		ID: ID, Name: "Telegram", Version: pluginVersion, Category: domain.PluginAlertChannel, Source: domain.PluginBuiltin,
		Description:  "Alerts in a chat with a bot, which can be muted from there.",
		Capabilities: []domain.PluginCapability{domain.CapabilityAlertSend},
		ConfigSchema: []domain.PluginField{{
			Key: "mode", Label: "Get answers by", Type: domain.FieldSelect, Default: modePolling,
			Options: []domain.FieldOption{{Value: modePolling, Label: "Asking Telegram"}, {Value: modeWebhook, Label: "Webhook"}},
			Help:    "A webhook needs The Ark to be reachable from the internet, at an address that begins with https.",
		}},
		SecretSchema: []domain.PluginField{{
			Key: "bot_token", Label: "Bot token", Type: domain.FieldSecret, Required: true, Secret: true,
			Placeholder: "123456789:AA…",
			Help:        "Make a bot of its own for this with @BotFather, as only one program can read a bot's messages.",
		}},
	}
}
