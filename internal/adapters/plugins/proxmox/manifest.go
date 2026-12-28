package proxmox

import "github.com/lein3000zzz/the-ark/internal/core/domain"

const (
	// ID is that of the plugin, and the kind of its connectors.
	ID = "proxmox"

	pluginVersion = "1.0.0"

	widgetOverview domain.WidgetKind = "proxmox_overview"
	embedOverview  domain.EmbedKind  = "proxmox_overview"

	// ActionPower starts, stops or restarts a guest.
	ActionPower = "power"
)

// Manifest says what the plugin is and can do.
func (d *Driver) Manifest() domain.PluginManifest {
	return domain.PluginManifest{
		ID: ID, Name: "Proxmox", Version: pluginVersion, Category: domain.PluginConnector, Source: domain.PluginBuiltin,
		Description: "Nodes, virtual machines and containers of a Proxmox VE cluster, with live usage.",
		Capabilities: []domain.PluginCapability{
			domain.CapabilityPoll, domain.CapabilitySignals, domain.CapabilitySearch, domain.CapabilityActions,
			domain.CapabilityEmbeds, domain.CapabilityBadges,
		},
		NavItem: &domain.PluginNavItem{Slug: ID, Label: "Proxmox", Icon: "server", Order: 10},
		ConfigSchema: []domain.PluginField{
			{
				Key: "base_url", Label: "Address", Type: domain.FieldURL, Required: true, Placeholder: "https://pve.example.com:8006",
				Help: "Any one node of the cluster, by its name or its address in the LAN or the tailnet.",
			},
			{
				Key: "tls_skip_verify", Label: "Accept any certificate", Type: domain.FieldBoolean, Default: false,
				Help: "Proxmox signs its own unless it was given another. Anyone between here and there could then read the token.",
			},
			{
				Key: "allow_power_actions", Label: "Allow power actions", Type: domain.FieldBoolean, Default: false,
				Help: "Lets this dashboard start and stop guests. The token needs the VM.PowerMgmt right for that.",
			},
		},
		SecretSchema: []domain.PluginField{
			{Key: "token_id", Label: "Token ID", Type: domain.FieldString, Required: true, Placeholder: "ark@pve!dashboard"},
			{Key: "token_secret", Label: "Token secret", Type: domain.FieldSecret, Required: true},
		},
		WidgetSpecs: []domain.WidgetSpec{{
			Kind: widgetOverview, Title: "Proxmox", Description: "Nodes, virtual machines and containers, and how busy they are.",
			DefaultColSpan: 2, DefaultW: 6, DefaultH: 4, RequiresConnector: true,
		}},
		EmbedSpecs: []domain.EmbedSpec{{
			Kind: embedOverview, Title: "Proxmox", Description: "How many nodes and guests are running, and how busy they are.",
			NeedsSource: true, NeedsHistory: true, DefaultBadgeLabel: "Proxmox", Section: "proxmox",
			ConfigFields: []domain.PluginField{{
				Key: domain.EmbedFieldShowNames, Label: "Show the nodes by name", Type: domain.FieldBoolean,
				Help: "Adds each node with its own usage. Without this there are only totals.",
			}},
		}},
		ActionSpecs: []domain.ActionSpec{{
			Name: ActionPower, Label: "Power", Description: "Start, stop, shut down or reboot a virtual machine or a container.",
			Dangerous: true, RequiresConfirm: true, ConfigGate: "allow_power_actions",
		}},
	}
}
