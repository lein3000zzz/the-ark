package pluginsdk

import (
	"encoding/json"
	"time"
)

// Category is what a plugin is for.
type Category string

// What a plugin can be for.
const (
	CategoryConnector    Category = "connector"
	CategoryAlertChannel Category = "alert_channel"
	CategoryWidget       Category = "widget"
)

// Capability is something a plugin can do. One that it does not claim is not asked of it.
type Capability string

// What a plugin can do.
const (
	CapabilityPoll      Capability = "poll"
	CapabilitySignals   Capability = "signals"
	CapabilitySearch    Capability = "search"
	CapabilityActions   Capability = "actions"
	CapabilityQueries   Capability = "queries"
	CapabilityEmbeds    Capability = "embeds"
	CapabilityBadges    Capability = "badges"
	CapabilityUIBlocks  Capability = "ui_blocks"
	CapabilityAlertSend Capability = "alert_send"
)

// Permission is something that a plugin has to be allowed to do before it runs. A bundle asks for them in
// its ark-plugin.json.
type Permission string

// What can be allowed.
const (
	// PermissionNetworkOutbound is for a plugin that connects to the internet.
	PermissionNetworkOutbound Permission = "network:outbound"
	// PermissionNetworkPrivate is for one that connects to machines at home or on the tailnet.
	PermissionNetworkPrivate Permission = "network:private"
	// PermissionSecretsRead is needed for a secret schema. Without it, every secret is empty.
	PermissionSecretsRead Permission = "secrets:read"
	// PermissionActionsExecute is needed for actions.
	PermissionActionsExecute Permission = "actions:execute"
	// PermissionEmbedsPublic is needed for embeds and badges, which strangers see.
	PermissionEmbedsPublic Permission = "embeds:public"
)

// Status is how something is doing. It is also the tone of what is shown.
type Status string

// How something can be doing.
const (
	StatusUnknown  Status = "unknown"
	StatusOK       Status = "ok"
	StatusDegraded Status = "degraded"
	StatusError    Status = "error"
)

// Manifest is what a plugin says about itself. The Ark goes by it alone: the forms, the navigation, the
// widgets and the embeds are made from it.
type Manifest struct {
	// ID must be the id in ark-plugin.json.
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Category    Category `json:"category"`

	Capabilities []Capability `json:"capabilities"`
	// NavItem is an entry in the navigation, or nil for none.
	NavItem *NavItem `json:"nav_item,omitempty"`

	// ConfigSchema has the fields of a config, which is shown and exported as it is.
	ConfigSchema []Field `json:"config_schema"`
	// SecretSchema has the fields of a secret, which is stored encrypted and never shown again.
	SecretSchema []Field `json:"secret_schema"`

	WidgetSpecs []WidgetSpec `json:"widget_specs"`
	EmbedSpecs  []EmbedSpec  `json:"embed_specs"`
	ActionSpecs []ActionSpec `json:"action_specs"`
	QuerySpecs  []QuerySpec  `json:"query_specs"`
}

// NavItem is an entry in the navigation of the dashboard.
type NavItem struct {
	Slug  string `json:"slug"`
	Label string `json:"label"`
	// Icon is the name of one that The Ark has, such as activity, cloud, database, globe or server.
	Icon string `json:"icon"`
	// Order is where it goes: the lowest comes first. The plugins that come with The Ark have 10 to 40.
	Order int `json:"order"`
}

// FieldType is what goes into a field, and how a form asks for it.
type FieldType string

// What can go into a field.
const (
	FieldString   FieldType = "string"
	FieldNumber   FieldType = "number"
	FieldBoolean  FieldType = "boolean"
	FieldURL      FieldType = "url"
	FieldSelect   FieldType = "select"
	FieldSecret   FieldType = "secret"
	FieldTextarea FieldType = "textarea"
	FieldJSON     FieldType = "json"
)

// Field describes a field well enough to make a form of it.
type Field struct {
	Key         string        `json:"key"`
	Label       string        `json:"label"`
	Type        FieldType     `json:"type"`
	Required    bool          `json:"required"`
	Default     any           `json:"default,omitempty"`
	Help        string        `json:"help,omitempty"`
	Options     []FieldOption `json:"options,omitempty"`
	Placeholder string        `json:"placeholder,omitempty"`
	// Secret is for a credential, and only allowed in the secret schema.
	Secret bool `json:"secret"`
}

// FieldOption is one of the values of a select.
type FieldOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// WidgetSpec is a kind of widget for the overview. Begin the kind with the ID of the plugin, as no two
// plugins can have the same one.
type WidgetSpec struct {
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// DefaultColSpan is how many of four columns a new one takes, and DefaultW and DefaultH its size in
	// cells of the grid of twelve columns. All of them have a default.
	DefaultColSpan int `json:"default_col_span"`
	DefaultW       int `json:"default_w"`
	DefaultH       int `json:"default_h"`
	// RequiresConnector says that there is nothing to show before the plugin has a connector.
	RequiresConnector bool `json:"requires_connector"`
}

// EmbedSpec is a kind of embed, which strangers see. The same goes for its kind as for that of a widget.
type EmbedSpec struct {
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Description string `json:"description"`
	// NeedsSource says that an embed is about one connector. It has to be true.
	NeedsSource bool `json:"needs_source"`
	// DefaultBadgeLabel is the left side of its badge. Empty is the title.
	DefaultBadgeLabel string  `json:"default_badge_label"`
	ConfigFields      []Field `json:"config_fields"`
	// NeedsHistory says that the last hour is needed to show it, and not only the last poll.
	NeedsHistory bool `json:"needs_history,omitempty"`
}

// ActionSpec is something a plugin can do with what a connector leads to.
type ActionSpec struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	// Dangerous says that it can break something.
	Dangerous       bool `json:"dangerous"`
	RequiresConfirm bool `json:"requires_confirm"`
	// ConfigGate is the switch in the config that has to be on for it, or empty.
	ConfigGate string `json:"config_gate,omitempty"`
}

// QuerySpec is something a plugin can look up. It is read each time, and not stored.
type QuerySpec struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Connector is what an admin has set up with the plugin. There are no credentials in it.
type Connector struct {
	ID     string          `json:"id"`
	Name   string          `json:"name"`
	Config json.RawMessage `json:"config"`
}

// Snapshot is what a poll brought.
type Snapshot struct {
	Status    Status `json:"status"`
	LatencyMS *int   `json:"latency_ms,omitempty"`
	// Payload is that of the PollResult. It is missing in the snapshots of the last hour.
	Payload    json.RawMessage    `json:"payload,omitempty"`
	Metrics    map[string]float64 `json:"metrics,omitempty"`
	RecordedAt time.Time          `json:"recorded_at"`
}

// TestResult is how a connection that works looks.
type TestResult struct {
	// Message says what answered, such as its name and version.
	Message   string `json:"message"`
	LatencyMS *int   `json:"latency_ms,omitempty"`
}

// PollResult is what a system said.
type PollResult struct {
	Status Status `json:"status"`
	// Reason says why the status is not ok.
	Reason    string `json:"reason,omitempty"`
	LatencyMS *int   `json:"latency_ms,omitempty"`
	// Payload is a JSON object of at most 1 MiB. Everything that is shown later is made from it.
	Payload json.RawMessage `json:"payload,omitempty"`
	// Samples are the numbers to keep over time. The latency is added to them by itself.
	Samples []Sample `json:"samples,omitempty"`
}

// Sample is one number of a poll.
type Sample struct {
	Key   string  `json:"key"`
	Value float64 `json:"value"`
}

// SearchItem is one thing that the command palette can find.
type SearchItem struct {
	Kind     string `json:"kind"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	// URL is a path of the dashboard, or an http or https address.
	URL string `json:"url,omitempty"`
	// Keywords are found too, but not shown.
	Keywords []string `json:"keywords,omitempty"`
}

// SignalKind is what the value of a signal means.
type SignalKind string

// What a value can mean.
const (
	// SignalNumeric is a number to compare with a threshold.
	SignalNumeric SignalKind = "numeric"
	// SignalState is 1 for something that is as it should be, and 0 for something that is not.
	SignalState SignalKind = "state"
	// SignalExpiry is about something that ends at the time of the signal.
	SignalExpiry SignalKind = "expiry"
)

// Signal is one thing about a connector that alert rules can look at.
type Signal struct {
	// Key says what it is about, such as node.online. It is the same for all entities.
	Key string `json:"key"`
	// Entity is the one thing among several that it is about, or empty for the connector as a whole.
	Entity      string     `json:"entity,omitempty"`
	EntityLabel string     `json:"entity_label,omitempty"`
	Label       string     `json:"label,omitempty"`
	Unit        string     `json:"unit,omitempty"`
	Kind        SignalKind `json:"kind"`
	Value       float64    `json:"value"`
	// Timestamp is when it ends, for an expiry.
	Timestamp *time.Time `json:"timestamp,omitempty"`
}

// EmbedConfig is what an embed shows, and what it may give away. Everything that is off here has to stay
// hidden.
type EmbedConfig struct {
	BadgeLabel     string `json:"badge_label,omitempty"`
	GroupName      string `json:"group_name,omitempty"`
	QueryID        string `json:"query_id,omitempty"`
	ShowNames      bool   `json:"show_names,omitempty"`
	ShowLinks      bool   `json:"show_links,omitempty"`
	ShowAlertNames bool   `json:"show_alert_names,omitempty"`
	// Fields are those of the spec that are not named above.
	Fields map[string]any `json:"fields,omitempty"`
}

// EmbedView is what strangers may see of a connector. Put it together field by field from what may be
// public, and never pass on a payload.
type EmbedView struct {
	// Status is how it is doing, or empty for that of the last poll.
	Status Status `json:"status,omitempty"`
	// Data is an object, or nil while nothing is known.
	Data   json.RawMessage `json:"data,omitempty"`
	Blocks []Block         `json:"blocks,omitempty"`
}

// Badge is the most important thing about an embed in a few words.
type Badge struct {
	// Label is the left side. Empty is the usual one of the kind.
	Label string `json:"label,omitempty"`
	Value string `json:"value"`
	// Tone is the status whose colour it has. Empty is that of the embed.
	Tone Status `json:"tone,omitempty"`
}

// ActionRequest is something to do with what a connector leads to.
type ActionRequest struct {
	Action string `json:"action"`
	// Params are what else the action needs, as an object.
	Params    json.RawMessage `json:"params,omitempty"`
	Connector Connector       `json:"connector"`
	Config    json.RawMessage `json:"config,omitempty"`
	// Secret is empty in DescribeAction.
	Secret json.RawMessage `json:"secret,omitempty"`
	// Snapshot is what was read last, or nil if that was before the connector was changed.
	Snapshot *Snapshot `json:"snapshot,omitempty"`
}

// ActionResult is what came of an action.
type ActionResult struct {
	Message string `json:"message,omitempty"`
	// Data is what else came of it, as an object.
	Data json.RawMessage `json:"data,omitempty"`
	// Details go into the audit log.
	Details map[string]any `json:"details,omitempty"`
	// Pending says that it was accepted and goes on by itself.
	Pending bool `json:"pending,omitempty"`
}

// ActionDescription is what a request is about, before anything is done.
type ActionDescription struct {
	// Details go into the audit log.
	Details map[string]any `json:"details,omitempty"`
	// Harmless says that it only makes what is read newer. A paused connector takes it too.
	Harmless bool `json:"harmless,omitempty"`
	// OffReason is what to say when the config does not allow it.
	OffReason string `json:"off_reason,omitempty"`
	// Refusal is why it cannot be done as things are: an InvalidError or ErrNotRead.
	Refusal error `json:"-"`
}

// QueryRequest is something to look up.
type QueryRequest struct {
	Query     string          `json:"query"`
	Params    json.RawMessage `json:"params,omitempty"`
	Connector Connector       `json:"connector"`
	Config    json.RawMessage `json:"config,omitempty"`
	Secret    json.RawMessage `json:"secret,omitempty"`
}

// QueryResult is what was found.
type QueryResult struct {
	// Data is an object.
	Data json.RawMessage `json:"data"`
}

// AlertEvent is what a message is about.
type AlertEvent string

// What a message can be about.
const (
	AlertFire    AlertEvent = "fire"
	AlertResolve AlertEvent = "resolve"
	// AlertRenotify is about an incident that goes on.
	AlertRenotify AlertEvent = "renotify"
	// AlertDigest is what was held back during quiet hours.
	AlertDigest AlertEvent = "digest"
	AlertTest   AlertEvent = "test"
)

// AlertSeverity is how bad it is.
type AlertSeverity string

// How bad it can be.
const (
	SeverityWarning  AlertSeverity = "warning"
	SeverityCritical AlertSeverity = "critical"
)

// AlertRefs is what a channel said about a message, such as its number, to refer to it later.
type AlertRefs map[string]string

// AlertMessage is what a channel tells people.
type AlertMessage struct {
	Event    AlertEvent    `json:"event"`
	Severity AlertSeverity `json:"severity"`
	// Title says it all on one line, and Text on several.
	Title string      `json:"title"`
	Text  string      `json:"text"`
	Items []AlertItem `json:"items,omitempty"`
	// URL leads to where it can be looked at, or is empty.
	URL string    `json:"url,omitempty"`
	At  time.Time `json:"at"`
}

// AlertItem is one incident in a message.
type AlertItem struct {
	IncidentID string        `json:"incident_id"`
	Event      AlertEvent    `json:"event"`
	Severity   AlertSeverity `json:"severity"`
	Title      string        `json:"title"`
	Place      string        `json:"place,omitempty"`
	Detail     string        `json:"detail,omitempty"`
	StartedAt  time.Time     `json:"started_at"`
	ResolvedAt *time.Time    `json:"resolved_at,omitempty"`
	// Instant is for something that happened, and does not go on.
	Instant bool `json:"instant,omitempty"`
	// Refs is what the channel said when it was told that this began.
	Refs AlertRefs `json:"refs,omitempty"`
}
