package domain

import (
	"encoding/json"
	"maps"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Limits on embeds.
const (
	MaxEmbeds        = 100
	MaxEmbedOrigins  = 20
	MaxBadgeLabel    = 60
	EmbedTokenLength = 32
)

// embedToken is what a token looks like: 192 random bits in the letters of an address.
var embedToken = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

// embedQueryID is what a connector accepts as the ID of a query.
var embedQueryID = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

// EmbedKind is what an embed shows.
type EmbedKind string

// What an embed can show without any plugin.
const (
	EmbedSystemHealth   EmbedKind = "system_health"
	EmbedBookmarks      EmbedKind = "bookmarks"
	EmbedBookmarkStatus EmbedKind = "bookmark_status"
)

// The names of the fields of an EmbedConfig that not every kind of embed has. A kind lists those it
// has in its spec.
const (
	EmbedFieldGroupName      = "group_name"
	EmbedFieldQueryID        = "query_id"
	EmbedFieldShowNames      = "show_names"
	EmbedFieldShowLinks      = "show_links"
	EmbedFieldShowAlertNames = "show_alert_names"
)

// CoreEmbedSpecs describes the kinds of embeds that need no plugin.
func CoreEmbedSpecs() []EmbedSpec {
	links := PluginField{
		Key: EmbedFieldShowLinks, Label: "Show links", Type: FieldBoolean, Help: "Strangers learn the addresses of the bookmarks. Without this they see the titles alone.",
	}

	return []EmbedSpec{
		{
			Kind: EmbedSystemHealth, Title: "System health", Description: "Whether The Ark and its database are up.",
			DefaultBadgeLabel: "Ark", ConfigFields: []PluginField{},
		},
		{
			Kind: EmbedBookmarks, Title: "Bookmarks", Description: "All of your services or a group of them, and whether each is up.",
			ConfigFields: []PluginField{
				{Key: EmbedFieldGroupName, Label: "Group", Type: FieldString, Help: "The only group to show."}, links,
			},
		},
		{
			Kind: EmbedBookmarkStatus, Title: "Bookmark status", Description: "Whether one service is up, and how fast it answers.", NeedsSource: true,
			ConfigFields: []PluginField{links},
		},
	}
}

// CoreEmbedSpec describes one of them.
func CoreEmbedSpec(kind EmbedKind) (EmbedSpec, bool) {
	for _, spec := range CoreEmbedSpecs() {
		if spec.Kind == kind {
			return spec, true
		}
	}

	return EmbedSpec{}, false
}

// Core says whether embeds of the kind need no plugin.
func (k EmbedKind) Core() bool {
	_, ok := CoreEmbedSpec(k)

	return ok
}

// EmbedConfig is what an embed shows, and what it may give away. Everything that is off here
// stays hidden, so an empty one says the least.
type EmbedConfig struct {
	// BadgeLabel is the left side of the badge, instead of the usual one.
	BadgeLabel string `json:"badge_label,omitempty"`
	// GroupName limits the bookmarks to a group. Empty is all of them.
	GroupName string `json:"group_name,omitempty"`
	// QueryID is the one metric of a connector to show.
	QueryID string `json:"query_id,omitempty"`
	// ShowNames adds the names of machines.
	ShowNames bool `json:"show_names,omitempty"`
	// ShowLinks makes the bookmarks lead to their addresses.
	ShowLinks bool `json:"show_links,omitempty"`
	// ShowAlertNames adds the names of the alerts that fire.
	ShowAlertNames bool `json:"show_alert_names,omitempty"`
	// Fields are all others that the kind of a plugin has.
	Fields map[string]any `json:"fields,omitempty"`
}

// IsZero says whether nothing is set.
func (c EmbedConfig) IsZero() bool {
	return c.BadgeLabel == "" && c.GroupName == "" && c.QueryID == "" && !c.ShowNames && !c.ShowLinks && !c.ShowAlertNames &&
		len(c.Fields) == 0
}

// Equal says whether two configs are the same.
func (c EmbedConfig) Equal(other EmbedConfig) bool {
	fields := c.SameSource(other)
	c.Fields, other.Fields = nil, nil

	return fields && reflect.DeepEqual(c, other)
}

// SameSource says whether two configs are about the same part of a source.
func (c EmbedConfig) SameSource(other EmbedConfig) bool {
	return c.QueryID == other.QueryID && (len(c.Fields) == 0 && len(other.Fields) == 0 || reflect.DeepEqual(c.Fields, other.Fields))
}

// Embed is a widget for another page, for whoever has its address.
type Embed struct {
	ID uuid.UUID
	// Token is the secret part of the address. It must not get into a log or a file.
	Token string
	Title string
	Kind  EmbedKind
	// SourceID is the bookmark or the connector it is about, or uuid.Nil.
	SourceID uuid.UUID
	Config   EmbedConfig
	// AllowedOrigins are the sites that may frame it. None means any.
	AllowedOrigins []string
	Enabled        bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// ValidEmbedToken says whether something can be a token at all.
func ValidEmbedToken(token string) bool { return embedToken.MatchString(token) }

// Normalize returns the embed ready to be stored, or says what is wrong with it. The spec is that of
// its kind. Whether its source is there is not known here.
func (e Embed) Normalize(spec EmbedSpec) (Embed, error) {
	e, err := e.NormalizeFrame()
	if err != nil {
		return Embed{}, err
	}

	if spec.Kind != e.Kind {
		return Embed{}, Invalid("there is no embed of the kind %q", e.Kind)
	}

	if spec.NeedsSource != (e.SourceID != uuid.Nil) {
		if spec.NeedsSource {
			return Embed{}, Invalid("an embed of the kind %s needs a source", e.Kind)
		}

		return Embed{}, Invalid("an embed of the kind %s has no source", e.Kind)
	}

	if e.Config, err = e.Config.normalize(spec); err != nil {
		return Embed{}, err
	}

	return e, nil
}

// NormalizeFrame is Normalize for what every embed has, whatever it shows.
func (e Embed) NormalizeFrame() (Embed, error) {
	if !ValidSlug(string(e.Kind)) {
		return Embed{}, Invalid("there is no embed of the kind %q", e.Kind)
	}

	var err error

	if e.Title, err = NormalizeName(e.Title); err != nil {
		return Embed{}, Invalid("the title must have 1 to %d characters, on one line", MaxNameLength)
	}

	if e.AllowedOrigins, err = normalizeOrigins(e.AllowedOrigins); err != nil {
		return Embed{}, err
	}

	return e, nil
}

func (c EmbedConfig) normalize(spec EmbedSpec) (EmbedConfig, error) {
	c.BadgeLabel = strings.TrimSpace(c.BadgeLabel)
	if len([]rune(c.BadgeLabel)) > MaxBadgeLabel || !cleanLine(c.BadgeLabel) {
		return EmbedConfig{}, Invalid("the badge's label must be at most %d characters, on one line", MaxBadgeLabel)
	}

	c.GroupName = strings.TrimSpace(c.GroupName)
	if len([]rune(c.GroupName)) > MaxNameLength || !cleanLine(c.GroupName) {
		return EmbedConfig{}, Invalid("the group must have at most %d characters, on one line", MaxNameLength)
	}

	var err error
	if c.Fields, err = cleanFields(c.Fields); err != nil {
		return EmbedConfig{}, err
	}

	fields := map[string]PluginField{}
	for _, field := range spec.ConfigFields {
		fields[field.Key] = field
	}

	// Those that have a place of their own.
	named := map[string]bool{
		EmbedFieldGroupName:      c.GroupName != "",
		EmbedFieldQueryID:        c.QueryID != "",
		EmbedFieldShowNames:      c.ShowNames,
		EmbedFieldShowLinks:      c.ShowLinks,
		EmbedFieldShowAlertNames: c.ShowAlertNames,
	}

	// What does nothing is refused, as whoever set it expects something of it.
	for _, name := range slices.Sorted(maps.Keys(named)) {
		if _, ok := fields[name]; named[name] && !ok {
			return EmbedConfig{}, Invalid("%s is not for an embed of the kind %s", name, spec.Kind)
		}
	}

	if query, ok := fields[EmbedFieldQueryID]; ok && (c.QueryID != "" || query.Required) && !embedQueryID.MatchString(c.QueryID) {
		return EmbedConfig{}, Invalid("query_id must be the id of a metric of the connector")
	}

	for _, name := range slices.Sorted(maps.Keys(c.Fields)) {
		_, ok := fields[name]
		if _, elsewhere := named[name]; !ok || elsewhere {
			return EmbedConfig{}, Invalid("fields has no %q for an embed of the kind %s", CleanReason(name), spec.Kind)
		}
	}

	texts := map[string]string{EmbedFieldGroupName: c.GroupName, EmbedFieldQueryID: c.QueryID}

	for _, field := range spec.ConfigFields {
		value, given := c.Fields[field.Key]

		if text, ok := texts[field.Key]; ok {
			value, given = text, text != ""
		} else if _, elsewhere := named[field.Key]; elsewhere {
			// A switch, which is always one or the other.
			continue
		}

		if field.Required && (!given || value == nil || value == "") {
			return EmbedConfig{}, Invalid("%s is needed", field.Key)
		}

		if given {
			if err := field.Check(value); err != nil {
				return EmbedConfig{}, err
			}
		}
	}

	return c, nil
}

// cleanFields returns the fields as they come out of the database, without what it cannot keep.
func cleanFields(fields map[string]any) (map[string]any, error) {
	if len(fields) == 0 {
		return nil, nil //nolint:nilnil // There are none.
	}

	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, Invalid("fields has something in it that cannot be stored")
	}

	if raw, err = normalizeObject(raw, "fields"); err != nil {
		return nil, err
	}

	var clean map[string]any
	if err := json.Unmarshal(raw, &clean); err != nil {
		return nil, Invalid("fields must be an object")
	}

	return clean, nil
}

// fitsEmbedConfig says whether a field that has a place of its own in the config is of a type that
// fits into it. All others can be of any.
func fitsEmbedConfig(field PluginField) bool {
	switch field.Key {
	case EmbedFieldGroupName, EmbedFieldQueryID:
		return field.Type == FieldString || field.Type == FieldSelect
	case EmbedFieldShowNames, EmbedFieldShowLinks, EmbedFieldShowAlertNames:
		return field.Type == FieldBoolean
	default:
		return true
	}
}

func normalizeOrigins(raw []string) ([]string, error) {
	origins := []string{}

	for _, one := range raw {
		origin, err := NormalizeOrigin(one)
		if err != nil {
			return nil, err
		}

		if !slices.Contains(origins, origin) {
			origins = append(origins, origin)
		}
	}

	if len(origins) > MaxEmbedOrigins {
		return nil, Invalid("there can be at most %d allowed origins", MaxEmbedOrigins)
	}

	return origins, nil
}

// NormalizeOrigin returns a site as it goes into a Content-Security-Policy: a scheme, a host and
// maybe a port. Anything else is refused rather than mended, as a space, a semicolon or a line
// break in it would write another part of that header.
func NormalizeOrigin(raw string) (string, error) {
	refused := Invalid("an allowed origin must look like https://example.com or http://10.0.0.5:8080, " +
		"without a path, a wildcard or anything else")

	if len(raw) > MaxURLLength || !cleanLine(raw) {
		return "", refused
	}

	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != schemeHTTP && parsed.Scheme != schemeHTTPS) {
		return "", refused
	}

	host, port := strings.ToLower(parsed.Hostname()), parsed.Port()

	// An IPv6 address has no place in such a header, and validHost lets one through.
	if !validHost(host) || strings.Contains(host, ":") {
		return "", refused
	}

	origin := host
	if port != "" {
		if !validPort(port) {
			return "", refused
		}

		origin += ":" + port
	}

	// Made of the checked parts alone. If that is not all there was, something else was in it.
	origin = parsed.Scheme + "://" + origin
	if !strings.EqualFold(origin, raw) {
		return "", refused
	}

	return origin, nil
}
