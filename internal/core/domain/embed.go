package domain

import (
	"net/url"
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

// What an embed can show.
const (
	EmbedSystemHealth   EmbedKind = "system_health"
	EmbedBookmarks      EmbedKind = "bookmarks"
	EmbedBookmarkStatus EmbedKind = "bookmark_status"
	EmbedProxmox        EmbedKind = "proxmox_overview"
	EmbedTailscale      EmbedKind = "tailscale_overview"
	EmbedGrafanaAlerts  EmbedKind = "grafana_alerts"
	EmbedGrafanaMetric  EmbedKind = "grafana_metric"
	EmbedCLIProxy       EmbedKind = "cliproxy_overview"
)

// EmbedKinds lists them.
func EmbedKinds() []EmbedKind {
	return []EmbedKind{
		EmbedSystemHealth, EmbedBookmarks, EmbedBookmarkStatus, EmbedProxmox, EmbedTailscale,
		EmbedGrafanaAlerts, EmbedGrafanaMetric, EmbedCLIProxy,
	}
}

// Connector is the kind of connector that an embed of this kind reads from, or empty when it is
// not about one.
func (k EmbedKind) Connector() ConnectorKind {
	switch k {
	case EmbedProxmox:
		return ConnectorProxmox
	case EmbedTailscale:
		return ConnectorTailscale
	case EmbedGrafanaAlerts, EmbedGrafanaMetric:
		return ConnectorGrafana
	case EmbedCLIProxy:
		return ConnectorCLIProxy
	case EmbedSystemHealth, EmbedBookmarks, EmbedBookmarkStatus:
	}

	return ""
}

// NeedsSource says whether an embed of this kind is about one bookmark or connector.
func (k EmbedKind) NeedsSource() bool { return k == EmbedBookmarkStatus || k.Connector() != "" }

// EmbedConfig is what an embed shows, and what it may give away. Everything that is off here
// stays hidden, so an empty one says the least.
type EmbedConfig struct {
	// BadgeLabel is the left side of the badge, instead of the usual one.
	BadgeLabel string `json:"badge_label,omitempty"`
	// GroupName limits the bookmarks to a group. Empty is all of them.
	GroupName string `json:"group_name,omitempty"`
	// QueryID is the metric of a Grafana connector.
	QueryID string `json:"query_id,omitempty"`
	// ShowNames adds the names of the Proxmox nodes.
	ShowNames bool `json:"show_names,omitempty"`
	// ShowLinks makes the bookmarks lead to their addresses.
	ShowLinks bool `json:"show_links,omitempty"`
	// ShowAlertNames adds the names of the alerts that fire.
	ShowAlertNames bool `json:"show_alert_names,omitempty"`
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

// Normalize returns the embed ready to be stored, or says what is wrong with it. Whether its
// source is there is not known here.
func (e Embed) Normalize() (Embed, error) {
	if !slices.Contains(EmbedKinds(), e.Kind) {
		return Embed{}, Invalid("there is no embed of the kind %q", e.Kind)
	}

	var err error

	if e.Title, err = NormalizeName(e.Title); err != nil {
		return Embed{}, Invalid("the title must have 1 to %d characters, on one line", MaxNameLength)
	}

	if e.Kind.NeedsSource() != (e.SourceID != uuid.Nil) {
		if e.Kind.NeedsSource() {
			return Embed{}, Invalid("an embed of the kind %s needs a source", e.Kind)
		}

		return Embed{}, Invalid("an embed of the kind %s has no source", e.Kind)
	}

	if e.Config, err = e.Config.normalize(e.Kind); err != nil {
		return Embed{}, err
	}

	if e.AllowedOrigins, err = normalizeOrigins(e.AllowedOrigins); err != nil {
		return Embed{}, err
	}

	return e, nil
}

func (c EmbedConfig) normalize(kind EmbedKind) (EmbedConfig, error) {
	c.BadgeLabel = strings.TrimSpace(c.BadgeLabel)
	if len([]rune(c.BadgeLabel)) > MaxBadgeLabel || !cleanLine(c.BadgeLabel) {
		return EmbedConfig{}, Invalid("the badge's label must be at most %d characters, on one line", MaxBadgeLabel)
	}

	c.GroupName = strings.TrimSpace(c.GroupName)
	if len([]rune(c.GroupName)) > MaxNameLength || !cleanLine(c.GroupName) {
		return EmbedConfig{}, Invalid("the group must have at most %d characters, on one line", MaxNameLength)
	}

	// What does nothing is refused, as whoever set it expects something of it.
	for _, field := range []struct {
		name  string
		set   bool
		kinds []EmbedKind
	}{
		{"group_name", c.GroupName != "", []EmbedKind{EmbedBookmarks}},
		{"query_id", c.QueryID != "", []EmbedKind{EmbedGrafanaMetric}},
		{"show_names", c.ShowNames, []EmbedKind{EmbedProxmox}},
		{"show_links", c.ShowLinks, []EmbedKind{EmbedBookmarks, EmbedBookmarkStatus}},
		{"show_alert_names", c.ShowAlertNames, []EmbedKind{EmbedGrafanaAlerts}},
	} {
		if field.set && !slices.Contains(field.kinds, kind) {
			return EmbedConfig{}, Invalid("%s is not for an embed of the kind %s", field.name, kind)
		}
	}

	if kind == EmbedGrafanaMetric && !embedQueryID.MatchString(c.QueryID) {
		return EmbedConfig{}, Invalid("query_id must be the id of a metric of the connector")
	}

	return c, nil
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
