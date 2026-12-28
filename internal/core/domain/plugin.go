package domain

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// SlugPattern is what the names of plugins, and of the widgets and embeds they bring, look like. They
// become parts of paths and keys.
const SlugPattern = `^[a-z][a-z0-9_-]{1,31}$`

// Limits on what a plugin says about itself.
const (
	maxPluginText    = 500
	maxPluginVersion = 40
	maxPluginFields  = 60
	maxPluginSpecs   = 40
	maxFieldOptions  = 100
)

var (
	slug = regexp.MustCompile(SlugPattern)
	// fieldKey is the name of a field in a config or a secret.
	fieldKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

// reservedPlugins are names that already stand for something else: the first part of an entry in the
// audit log, or a page of the dashboard.
var reservedPlugins = []string{
	"api", "auth", "badge", "bookmark", "connector", "embed", "embeds", "login", "plugin", "plugins", "settings", "setup", "system",
}

// ValidSlug says whether a name can be that of a plugin, or of a kind of something it brings.
func ValidSlug(name string) bool { return slug.MatchString(name) }

// PluginCategory is what a plugin is for.
type PluginCategory string

// What a plugin can be for.
const (
	PluginConnector    PluginCategory = "connector"
	PluginAlertChannel PluginCategory = "alert_channel"
	PluginWidget       PluginCategory = "widget"
)

// PluginSource is where a plugin comes from.
type PluginSource string

// Where a plugin can come from.
const (
	PluginBuiltin  PluginSource = "builtin"
	PluginExternal PluginSource = "external"
)

// PluginCapability is something a plugin can do. One that it does not claim is not asked of it.
type PluginCapability string

// What a plugin can do.
const (
	CapabilityPoll      PluginCapability = "poll"
	CapabilitySignals   PluginCapability = "signals"
	CapabilitySearch    PluginCapability = "search"
	CapabilityActions   PluginCapability = "actions"
	CapabilityQueries   PluginCapability = "queries"
	CapabilityEmbeds    PluginCapability = "embeds"
	CapabilityBadges    PluginCapability = "badges"
	CapabilityUIBlocks  PluginCapability = "ui_blocks"
	CapabilityAlertSend PluginCapability = "alert_send"
)

// PluginCapabilities lists them.
func PluginCapabilities() []PluginCapability {
	return []PluginCapability{
		CapabilityPoll, CapabilitySignals, CapabilitySearch, CapabilityActions, CapabilityQueries, CapabilityEmbeds,
		CapabilityBadges, CapabilityUIBlocks, CapabilityAlertSend,
	}
}

// PluginManifest is what a plugin says about itself. The core, the API and the pages go by it alone,
// so none of them has to know any plugin by name.
type PluginManifest struct {
	ID          string         `json:"id" pattern:"^[a-z][a-z0-9_-]{1,31}$"`
	Name        string         `json:"name"`
	Version     string         `json:"version"`
	Description string         `json:"description"`
	Category    PluginCategory `json:"category" enum:"connector,alert_channel,widget"`
	Source      PluginSource   `json:"source" enum:"builtin,external"`

	Capabilities []PluginCapability `json:"capabilities" nullable:"false" enum:"poll,signals,search,actions,queries,embeds,badges,ui_blocks,alert_send"`
	NavItem      *PluginNavItem     `json:"nav_item,omitempty" doc:"Its entry in the navigation. Missing if it has none"`

	ConfigSchema []PluginField `json:"config_schema" nullable:"false" doc:"The fields of a config, which is shown and exported as it is"`
	SecretSchema []PluginField `json:"secret_schema" nullable:"false" doc:"The fields of a secret, which is never shown again"`

	WidgetSpecs []WidgetSpec `json:"widget_specs" nullable:"false"`
	EmbedSpecs  []EmbedSpec  `json:"embed_specs" nullable:"false"`
	ActionSpecs []ActionSpec `json:"action_specs" nullable:"false"`
	QuerySpecs  []QuerySpec  `json:"query_specs" nullable:"false"`
}

// PluginNavItem is an entry in the navigation of the dashboard.
type PluginNavItem struct {
	// Slug is the path of the page of a plugin that comes with The Ark. The page of any other is
	// below /plugins.
	Slug  string `json:"slug" pattern:"^[a-z][a-z0-9_-]{1,31}$"`
	Label string `json:"label"`
	Icon  string `json:"icon" doc:"The name of an icon. An unknown one is shown as a plug"`
	Order int    `json:"order" doc:"The lowest comes first"`
}

// WidgetSpec is a kind of widget for the overview.
type WidgetSpec struct {
	Kind           WidgetKind `json:"kind" pattern:"^[a-z][a-z0-9_-]{1,31}$"`
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	DefaultColSpan int        `json:"default_col_span" minimum:"1" maximum:"4" doc:"How many of the four columns a new one takes"`
	DefaultW       int        `json:"default_w" minimum:"2" maximum:"12" doc:"How many of the twelve columns of the grid a new one takes"`
	DefaultH       int        `json:"default_h" minimum:"2" maximum:"12" doc:"How many rows of the grid a new one takes"`
	// RequiresConnector says that there is nothing to show before the plugin has a connector.
	RequiresConnector bool `json:"requires_connector"`
}

// EmbedSpec is a kind of embed.
type EmbedSpec struct {
	Kind        EmbedKind `json:"kind" pattern:"^[a-z][a-z0-9_-]{1,31}$"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	// NeedsSource says that an embed is about one bookmark, or one connector of the plugin.
	NeedsSource       bool          `json:"needs_source" doc:"Whether it is about one bookmark or connector"`
	DefaultBadgeLabel string        `json:"default_badge_label" doc:"The left side of its badge. Empty is the title of the embed"`
	ConfigFields      []PluginField `json:"config_fields" nullable:"false" doc:"What can be set besides the label of the badge"`

	// NeedsHistory says that the last hour is needed to show it, and not only the last poll.
	NeedsHistory bool `json:"-"`
	// Section is where the data of an embed is in what strangers get, for the kinds that are older
	// than plugins. Everything else is in plugin_data.
	Section string `json:"-"`
}

// ActionSpec is something a plugin can do with what a connector leads to.
type ActionSpec struct {
	Name            string `json:"name" pattern:"^[a-z][a-z0-9_-]{1,31}$"`
	Label           string `json:"label"`
	Description     string `json:"description"`
	Dangerous       bool   `json:"dangerous" doc:"Whether it can break something"`
	RequiresConfirm bool   `json:"requires_confirm" doc:"Whether a request has to say that it was confirmed"`
	ConfigGate      string `json:"config_gate,omitempty" doc:"The field of the config that has to be on for it"`
}

// QuerySpec is something a plugin can look up. It is read each time, and not stored.
type QuerySpec struct {
	Name        string `json:"name" pattern:"^[a-z][a-z0-9_-]{1,31}$"`
	Label       string `json:"label"`
	Description string `json:"description"`
}

// Has says whether the plugin claims to be able to do something.
func (m PluginManifest) Has(capability PluginCapability) bool {
	return slices.Contains(m.Capabilities, capability)
}

// Action finds an action by its name.
func (m PluginManifest) Action(name string) (ActionSpec, bool) {
	at := slices.IndexFunc(m.ActionSpecs, func(spec ActionSpec) bool { return spec.Name == name })
	if at < 0 {
		return ActionSpec{}, false
	}

	return m.ActionSpecs[at], true
}

// HasQuery says whether there is a query of that name.
func (m PluginManifest) HasQuery(name string) bool {
	return slices.ContainsFunc(m.QuerySpecs, func(spec QuerySpec) bool { return spec.Name == name })
}

// Page is where the dashboard shows the plugin.
func (m PluginManifest) Page() string {
	if m.Source == PluginBuiltin && m.NavItem != nil {
		return "/" + m.NavItem.Slug
	}

	return "/plugins/" + m.ID
}

// Normalize returns a copy of the manifest that is safe to go by, or says what is wrong with it. It
// comes from somebody else's code.
func (m PluginManifest) Normalize() (PluginManifest, error) {
	if !ValidSlug(m.ID) {
		return PluginManifest{}, Invalid("the id of a plugin must match %s", SlugPattern)
	}

	if slices.Contains(reservedPlugins, m.ID) {
		return PluginManifest{}, Invalid("the id %q is taken", m.ID)
	}

	var err error

	if m.Name, err = NormalizeName(m.Name); err != nil {
		return PluginManifest{}, Invalid("its name must have 1 to %d characters, on one line", MaxNameLength)
	}

	if m.Version = strings.TrimSpace(m.Version); len(m.Version) > maxPluginVersion || !cleanLine(m.Version) {
		return PluginManifest{}, Invalid("its version must have at most %d characters, on one line", maxPluginVersion)
	}

	if m.Description, err = pluginText(m.Description, "its description"); err != nil {
		return PluginManifest{}, err
	}

	if !slices.Contains([]PluginCategory{PluginConnector, PluginAlertChannel, PluginWidget}, m.Category) {
		return PluginManifest{}, Invalid("there are no plugins of the category %q", m.Category)
	}

	if m.Source != PluginBuiltin && m.Source != PluginExternal {
		return PluginManifest{}, Invalid("a plugin is builtin or external")
	}

	for _, normalize := range []func(*PluginManifest) error{
		(*PluginManifest).normalizeCapabilities, (*PluginManifest).normalizeNavItem, (*PluginManifest).normalizeSchemas,
		(*PluginManifest).normalizeWidgets, (*PluginManifest).normalizeEmbeds, (*PluginManifest).normalizeCommands,
	} {
		if err := normalize(&m); err != nil {
			return PluginManifest{}, err
		}
	}

	return m, nil
}

func (m *PluginManifest) normalizeCapabilities() error {
	m.Capabilities = append([]PluginCapability{}, m.Capabilities...)

	for i, capability := range m.Capabilities {
		if !slices.Contains(PluginCapabilities(), capability) || slices.Contains(m.Capabilities[:i], capability) {
			return Invalid("the capability %q is unknown, or there twice", capability)
		}
	}

	for _, claim := range []struct {
		made       bool
		capability PluginCapability
	}{
		{len(m.EmbedSpecs) > 0, CapabilityEmbeds}, {len(m.ActionSpecs) > 0, CapabilityActions}, {len(m.QuerySpecs) > 0, CapabilityQueries},
	} {
		if claim.made && !m.Has(claim.capability) {
			return Invalid("it needs the capability %q for what it brings", claim.capability)
		}
	}

	return nil
}

func (m *PluginManifest) normalizeNavItem() error {
	if m.NavItem == nil {
		return nil
	}

	item := *m.NavItem

	if !ValidSlug(item.Slug) || slices.Contains(reservedPlugins, item.Slug) {
		return Invalid("the path %q is not one for the page of a plugin", item.Slug)
	}

	var err error
	if item.Label, err = NormalizeName(item.Label); err != nil {
		return InvalidIn("its entry in the navigation", err)
	}

	if item.Icon != "" && !ValidSlug(item.Icon) {
		return Invalid("the icon of its entry in the navigation must be the name of one")
	}

	m.NavItem = &item

	return nil
}

func (m *PluginManifest) normalizeSchemas() error {
	var err error

	if m.ConfigSchema, err = normalizeFields(m.ConfigSchema, "config"); err != nil {
		return err
	}

	for _, field := range m.ConfigSchema {
		if field.Secret {
			return Invalid("the field %q is a secret, which does not belong in the config", field.Key)
		}
	}

	if m.SecretSchema, err = normalizeFields(m.SecretSchema, "secret"); err != nil {
		return err
	}

	for i := range m.SecretSchema {
		// None of it is to be shown.
		m.SecretSchema[i].Default = nil
	}

	return nil
}

func (m *PluginManifest) normalizeWidgets() error {
	if len(m.WidgetSpecs) > maxPluginSpecs {
		return Invalid("it brings more than %d kinds of widgets", maxPluginSpecs)
	}

	specs := make([]WidgetSpec, 0, len(m.WidgetSpecs))

	for _, spec := range m.WidgetSpecs {
		what := "the widget " + string(spec.Kind)

		if !ValidSlug(string(spec.Kind)) || slices.ContainsFunc(specs, func(other WidgetSpec) bool { return other.Kind == spec.Kind }) {
			return Invalid("%q is not a kind of widget, or there twice", spec.Kind)
		}

		var err error
		if spec.Title, spec.Description, err = titled(what, spec.Title, spec.Description); err != nil {
			return err
		}

		if spec.DefaultColSpan == 0 {
			spec.DefaultColSpan = MinColSpan
		}

		if err := ValidateColSpan(spec.DefaultColSpan); err != nil {
			return InvalidIn(what, err)
		}

		spec.DefaultW, spec.DefaultH = spec.GridSize()
		specs = append(specs, spec)
	}

	m.WidgetSpecs = specs

	return nil
}

func (m *PluginManifest) normalizeEmbeds() error {
	if len(m.EmbedSpecs) > maxPluginSpecs {
		return Invalid("it brings more than %d kinds of embeds", maxPluginSpecs)
	}

	specs := make([]EmbedSpec, 0, len(m.EmbedSpecs))

	for _, spec := range m.EmbedSpecs {
		what := "the embed " + string(spec.Kind)

		if !ValidSlug(string(spec.Kind)) || slices.ContainsFunc(specs, func(other EmbedSpec) bool { return other.Kind == spec.Kind }) {
			return Invalid("%q is not a kind of embed, or there twice", spec.Kind)
		}

		var err error
		if spec.Title, spec.Description, err = titled(what, spec.Title, spec.Description); err != nil {
			return err
		}

		if !spec.NeedsSource {
			return Invalid("%s must be about a connector, as there is nothing else of a plugin to show", what)
		}

		if utf8.RuneCountInString(spec.DefaultBadgeLabel) > MaxBadgeLabel || !cleanLine(spec.DefaultBadgeLabel) {
			return Invalid("the label of the badge of %s must have at most %d characters, on one line", what, MaxBadgeLabel)
		}

		if spec.ConfigFields, err = normalizeFields(spec.ConfigFields, what); err != nil {
			return err
		}

		for _, field := range spec.ConfigFields {
			if field.Secret {
				return Invalid("the field %q of %s is a secret, which does not belong there", field.Key, what)
			}

			if !fitsEmbedConfig(field) {
				return Invalid("the field %q of %s cannot be of the type %s", field.Key, what, field.Type)
			}
		}

		if spec.Section != "" && (m.Source != PluginBuiltin || !ValidSlug(spec.Section)) {
			return Invalid("%s cannot have a section of its own", what)
		}

		specs = append(specs, spec)
	}

	m.EmbedSpecs = specs

	return nil
}

func (m *PluginManifest) normalizeCommands() error {
	if len(m.ActionSpecs) > maxPluginSpecs || len(m.QuerySpecs) > maxPluginSpecs {
		return Invalid("it brings more than %d actions or queries", maxPluginSpecs)
	}

	actions := make([]ActionSpec, 0, len(m.ActionSpecs))

	for _, spec := range m.ActionSpecs {
		what := "the action " + spec.Name

		if !ValidSlug(spec.Name) || slices.ContainsFunc(actions, func(other ActionSpec) bool { return other.Name == spec.Name }) {
			return Invalid("%q is not the name of an action, or there twice", spec.Name)
		}

		var err error
		if spec.Label, spec.Description, err = titled(what, spec.Label, spec.Description); err != nil {
			return err
		}

		if spec.ConfigGate != "" && !slices.ContainsFunc(m.ConfigSchema, func(field PluginField) bool {
			return field.Key == spec.ConfigGate && field.Type == FieldBoolean
		}) {
			return Invalid("%s depends on %q, which is no switch of the config", what, spec.ConfigGate)
		}

		actions = append(actions, spec)
	}

	queries := make([]QuerySpec, 0, len(m.QuerySpecs))

	for _, spec := range m.QuerySpecs {
		if !ValidSlug(spec.Name) || slices.ContainsFunc(queries, func(other QuerySpec) bool { return other.Name == spec.Name }) {
			return Invalid("%q is not the name of a query, or there twice", spec.Name)
		}

		var err error
		if spec.Label, spec.Description, err = titled("the query "+spec.Name, spec.Label, spec.Description); err != nil {
			return err
		}

		queries = append(queries, spec)
	}

	m.ActionSpecs, m.QuerySpecs = actions, queries

	return nil
}

func titled(what, title, description string) (cleanTitle, cleanDescription string, err error) {
	if cleanTitle, err = NormalizeName(title); err != nil {
		return "", "", InvalidIn(what, err)
	}

	if cleanDescription, err = pluginText(description, "the description of "+what); err != nil {
		return "", "", err
	}

	return cleanTitle, cleanDescription, nil
}

func pluginText(text, what string) (string, error) {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > maxPluginText || !cleanLine(text) {
		return "", Invalid("%s must have at most %d characters, on one line", what, maxPluginText)
	}

	return text, nil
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

// Signal is one thing about a connector that someone may want to be told of. Signals are made from
// a snapshot when they are asked for, and not stored.
type Signal struct {
	// Key says what it is about, such as node.online. It is the same for all entities.
	Key string
	// Entity is the one thing among several that it is about, such as a node, or empty for the
	// connector as a whole. It stays the same from poll to poll.
	Entity string
	// EntityLabel is what people call the entity.
	EntityLabel string
	// Label is what people call the key.
	Label string
	Unit  string
	Kind  SignalKind
	Value float64
	// Timestamp is when it ends, for an expiry. Its value is then the days that are left, which is less
	// than 0 once it is over.
	Timestamp *time.Time
}

// Valid says whether the signal can be gone by.
func (s Signal) Valid() bool {
	switch s.Kind {
	case SignalNumeric:
	case SignalState:
		if s.Value != 0 && s.Value != 1 {
			return false
		}
	case SignalExpiry:
		if s.Timestamp == nil {
			return false
		}
	default:
		return false
	}

	return s.Key != "" && len(s.Key) <= maxPluginText && cleanLine(s.Key) && cleanLine(s.Entity) && finite(s.Value)
}

// SignalOf is 1 for what is true and 0 for what is not, as the value of a state.
func SignalOf(is bool) float64 {
	if is {
		return 1
	}

	return 0
}

// PluginActionRequest is something to do with what a connector leads to.
type PluginActionRequest struct {
	Action string
	// Params are what else the action needs, as an object. What is in it is up to the plugin.
	Params json.RawMessage
	// Connector is without its credentials.
	Connector Connector
	Config    json.RawMessage
	Secret    json.RawMessage
	// Snapshot is what was read last, or nil if that was before the connector was changed: it may then
	// be about another system.
	Snapshot *Snapshot
}

// PluginActionResult is what came of an action. A plugin may return one along with an error, to say
// what the action was about.
type PluginActionResult struct {
	// Message is what there is to say, or empty.
	Message string
	// Data is what else came of it, as an object. What is in it is up to the plugin.
	Data json.RawMessage
	// Details go into the audit log. They must not have credentials in them.
	Details map[string]any
	// Pending says that it was accepted and goes on by itself, so that nobody knows yet how it ends.
	Pending bool
}

// PluginActionDescription is what a request is about, before anything is done.
type PluginActionDescription struct {
	// AuditAction is what the audit log calls it, for actions that are older than plugins. It has to
	// begin with the ID of the plugin.
	AuditAction string
	// Details go into the audit log. They must not have credentials in them.
	Details map[string]any
	// Harmless says that it only makes what is read newer. Such a request is taken by a paused
	// connector too, and does not have to be allowed.
	Harmless bool
	// OffReason is what to say when the config does not allow it.
	OffReason string
	// Refusal is why it cannot be done as things are, although it makes sense and may be allowed: a
	// domain.InvalidError or domain.ErrNotRead. Then the credentials are not even opened.
	Refusal error
}

// PluginQueryRequest is something to look up.
type PluginQueryRequest struct {
	Query string
	// Params are what else the query needs, as an object. What is in it is up to the plugin.
	Params json.RawMessage
	// Connector is without its credentials.
	Connector Connector
	Config    json.RawMessage
	Secret    json.RawMessage
}

// PluginQueryResult is what was found.
type PluginQueryResult struct {
	// Data is an object. What is in it is up to the plugin.
	Data json.RawMessage
}

// EmbedPluginView is what strangers may see of a connector. A plugin puts it together field by field
// from what may be public, and never passes on a snapshot.
type EmbedPluginView struct {
	// Status is how it is doing, or empty for that of the last poll.
	Status Status
	// Data is an object, or nil while nothing is known.
	Data json.RawMessage
	// Blocks are for the pages to show, if they do not know the plugin.
	Blocks []UIBlock
}

// AlertMessage is what a channel tells people.
type AlertMessage struct {
	Title string
	Text  string
	// Status is how bad it is.
	Status Status
	// URL leads to where it can be looked at, or is empty.
	URL string
	// Resolved says that it is over.
	Resolved bool
	At       time.Time
}

// Why a command to a connector is not even tried.
var (
	ErrConnectorOff = errors.New("this connector is paused")
	// ErrNotRead means that nobody knows yet what there is.
	ErrNotRead = errors.New("this connector was not read since it was last changed, poll it first")
)

// ActionOffError means that the config of the connector does not allow an action.
type ActionOffError struct{ Reason string }

func (e *ActionOffError) Error() string { return e.Reason }

// AuditPluginAction is what the audit log calls an action of a plugin.
func AuditPluginAction(plugin, action string) string { return "plugin." + plugin + ".action." + action }
