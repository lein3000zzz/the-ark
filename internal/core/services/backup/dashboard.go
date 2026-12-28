package backup

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"

	"github.com/google/uuid"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

type bookmarkEntry struct {
	// ID lets a bookmark keep its probes when its file is read again.
	ID          string        `yaml:"id,omitempty"`
	Group       string        `yaml:"group,omitempty"`
	Title       string        `yaml:"title"`
	URL         string        `yaml:"url"`
	Description string        `yaml:"description,omitempty"`
	Icon        string        `yaml:"icon,omitempty"`
	Probe       *probeSection `yaml:"probe,omitempty"`
	// Assertions is what the probe expects of an answer. It is left out if that is nothing.
	Assertions *assertionSection `yaml:"assertions,omitempty"`
}

type probeSection struct {
	Type          string `yaml:"type"`
	Target        string `yaml:"target,omitempty"`
	IntervalSec   int    `yaml:"interval_sec,omitempty"`
	TLSSkipVerify bool   `yaml:"tls_skip_verify,omitempty"`
}

type assertionSection struct {
	ExpectedStatuses []int  `yaml:"expected_statuses,omitempty,flow"`
	BodyContains     string `yaml:"body_contains,omitempty"`
	BodyNotContains  string `yaml:"body_not_contains,omitempty"`
	JSONPath         string `yaml:"json_path,omitempty"`
	JSONOp           string `yaml:"json_op,omitempty"`
	JSONValue        string `yaml:"json_value,omitempty"`
	HeaderName       string `yaml:"header_name,omitempty"`
	HeaderContains   string `yaml:"header_contains,omitempty"`
	MaxLatencyMS     *int   `yaml:"max_latency_ms,omitempty"`
}

type widgetEntry struct {
	Kind  string `yaml:"kind"`
	Title string `yaml:"title"`
	// Position and ColSpan are the layout in a file that is older than the grid. Without a position,
	// the order of the file counts.
	Position *int           `yaml:"position,omitempty"`
	ColSpan  int            `yaml:"col_span,omitempty"`
	BoardID  string         `yaml:"board_id,omitempty"`
	GridX    *int           `yaml:"grid_x,omitempty"`
	GridY    *int           `yaml:"grid_y,omitempty"`
	GridW    *int           `yaml:"grid_w,omitempty"`
	GridH    *int           `yaml:"grid_h,omitempty"`
	Config   map[string]any `yaml:"config,omitempty"`
}

// connectorEntry has no field for credentials, not even for whether there are any.
type connectorEntry struct {
	ID              string         `yaml:"id,omitempty"`
	Kind            string         `yaml:"kind"`
	Name            string         `yaml:"name"`
	Enabled         *bool          `yaml:"enabled,omitempty"`
	PollIntervalSec int            `yaml:"poll_interval_sec,omitempty"`
	Config          map[string]any `yaml:"config,omitempty"`
}

// embedEntry has no field for the token, so a file never says at which address an embed is. One
// that has it anyway is refused, as any other field that is not here.
type embedEntry struct {
	ID    string `yaml:"id,omitempty"`
	Kind  string `yaml:"kind"`
	Title string `yaml:"title"`
	// SourceID is a bookmark or a connector.
	SourceID       string        `yaml:"source_id,omitempty"`
	Enabled        *bool         `yaml:"enabled,omitempty"`
	AllowedOrigins []string      `yaml:"allowed_origins,omitempty"`
	Config         *embedSection `yaml:"config,omitempty"`
}

type embedSection struct {
	BadgeLabel     string `yaml:"badge_label,omitempty"`
	GroupName      string `yaml:"group_name,omitempty"`
	QueryID        string `yaml:"query_id,omitempty"`
	ShowNames      bool   `yaml:"show_names,omitempty"`
	ShowLinks      bool   `yaml:"show_links,omitempty"`
	ShowAlertNames bool   `yaml:"show_alert_names,omitempty"`
	// Fields are those that the kind of a plugin has besides.
	Fields map[string]any `yaml:"fields,omitempty"`
}

// addDashboard puts the bookmarks, widgets, connectors, embeds and alerts into the file. A section with
// nothing in it is left out, so that the file does not empty that part of another installation.
func (s *Service) addDashboard(ctx context.Context, doc *document) error {
	bookmarks, err := s.store.Bookmarks(ctx)
	if err != nil {
		return fmt.Errorf("list bookmarks: %w", err)
	}

	for _, bookmark := range bookmarks {
		doc.Bookmarks = append(doc.Bookmarks, bookmarkEntry{
			ID:          bookmark.ID.String(),
			Group:       bookmark.Group,
			Title:       bookmark.Title,
			URL:         bookmark.URL,
			Description: bookmark.Description,
			Icon:        bookmark.Icon,
			Probe: &probeSection{
				Type:          string(bookmark.Probe.Type),
				Target:        bookmark.Probe.Target,
				IntervalSec:   bookmark.Probe.IntervalSec,
				TLSSkipVerify: bookmark.Probe.TLSSkipVerify,
			},
			Assertions: fromAssertions(bookmark.ProbeAssertions),
		})
	}

	widgets, err := s.store.Widgets(ctx)
	if err != nil {
		return fmt.Errorf("list widgets: %w", err)
	}

	for _, widget := range domain.RestoreGrid(widgets) {
		config, err := toYAML(widget.Config)
		if err != nil {
			return fmt.Errorf("read widget: %w", err)
		}

		doc.Widgets = append(doc.Widgets, widgetEntry{
			Kind:    string(widget.Kind),
			Title:   widget.Title,
			ColSpan: widget.ColSpan,
			BoardID: widget.BoardID,
			GridX:   &widget.GridX,
			GridY:   &widget.GridY,
			GridW:   &widget.GridW,
			GridH:   &widget.GridH,
			Config:  config,
		})
	}

	connectors, err := s.store.Connectors(ctx)
	if err != nil {
		return fmt.Errorf("list connectors: %w", err)
	}

	for _, connector := range connectors {
		config, err := toYAML(connector.Config)
		if err != nil {
			return fmt.Errorf("read connector: %w", err)
		}

		doc.Connectors = append(doc.Connectors, connectorEntry{
			ID:              connector.ID.String(),
			Kind:            string(connector.Kind),
			Name:            connector.Name,
			Enabled:         &connector.Enabled,
			PollIntervalSec: connector.PollIntervalSec,
			Config:          config,
		})
	}

	if err := s.addEmbeds(ctx, doc); err != nil {
		return err
	}

	return s.addAlerts(ctx, doc)
}

func (s *Service) addEmbeds(ctx context.Context, doc *document) error {
	embeds, err := s.store.Embeds(ctx)
	if err != nil {
		return fmt.Errorf("list embeds: %w", err)
	}

	for _, embed := range embeds {
		entry := embedEntry{
			ID:             embed.ID.String(),
			Kind:           string(embed.Kind),
			Title:          embed.Title,
			Enabled:        &embed.Enabled,
			AllowedOrigins: embed.AllowedOrigins,
		}

		if embed.SourceID != uuid.Nil {
			entry.SourceID = embed.SourceID.String()
		}

		if !embed.Config.IsZero() {
			section := embedSection(embed.Config)
			section.Fields, _ = wholeNumbers(maps.Clone(section.Fields)).(map[string]any)
			entry.Config = &section
		}

		doc.Embeds = append(doc.Embeds, entry)
	}

	return nil
}

func fromAssertions(assertions domain.ProbeAssertions) *assertionSection {
	if assertions.IsZero() {
		return nil
	}

	return &assertionSection{
		ExpectedStatuses: assertions.ExpectedStatuses,
		BodyContains:     assertions.BodyContains,
		BodyNotContains:  assertions.BodyNotContains,
		JSONPath:         assertions.JSONPath,
		JSONOp:           string(assertions.JSONOp),
		JSONValue:        assertions.JSONValue,
		HeaderName:       assertions.HeaderName,
		HeaderContains:   assertions.HeaderContains,
		MaxLatencyMS:     assertions.MaxLatencyMS,
	}
}

func toBookmarks(entries []bookmarkEntry) ([]domain.Bookmark, error) {
	bookmarks := make([]domain.Bookmark, len(entries))

	for i, entry := range entries {
		id, err := parseID(entry.ID)
		if err != nil {
			return nil, domain.InvalidIn(fmt.Sprintf("bookmark %q", entry.Title), err)
		}

		bookmarks[i] = domain.Bookmark{
			ID:          id,
			Group:       entry.Group,
			Title:       entry.Title,
			URL:         entry.URL,
			Description: entry.Description,
			Icon:        entry.Icon,
		}

		if entry.Probe != nil {
			bookmarks[i].Probe = domain.Probe{
				Type:          domain.ProbeType(entry.Probe.Type),
				Target:        entry.Probe.Target,
				IntervalSec:   entry.Probe.IntervalSec,
				TLSSkipVerify: entry.Probe.TLSSkipVerify,
			}
		}

		if entry.Assertions != nil {
			bookmarks[i].ProbeAssertions = domain.ProbeAssertions{
				ExpectedStatuses: entry.Assertions.ExpectedStatuses,
				BodyContains:     entry.Assertions.BodyContains,
				BodyNotContains:  entry.Assertions.BodyNotContains,
				JSONPath:         entry.Assertions.JSONPath,
				JSONOp:           domain.JSONOp(entry.Assertions.JSONOp),
				JSONValue:        entry.Assertions.JSONValue,
				HeaderName:       entry.Assertions.HeaderName,
				HeaderContains:   entry.Assertions.HeaderContains,
				MaxLatencyMS:     entry.Assertions.MaxLatencyMS,
			}
		}
	}

	return bookmarks, nil
}

// toWidgets puts the ID that a connector has here in place of the one it has in the file.
func toWidgets(entries []widgetEntry, connectors map[uuid.UUID]uuid.UUID) ([]domain.WidgetDraft, error) {
	drafts := make([]domain.WidgetDraft, len(entries))

	for i, entry := range domain.ByPosition(entries, func(entry widgetEntry) *int { return entry.Position }) {
		// What else is in a config is up to the widget, so an odd one is not refused here.
		if raw, ok := entry.Config[domain.WidgetConnectorKey].(string); ok {
			if id, err := uuid.Parse(raw); err == nil {
				if here, ok := connectors[id]; ok {
					entry.Config[domain.WidgetConnectorKey] = here.String()
				}
			}
		}

		config, err := toJSON(entry.Config)
		if err != nil {
			return nil, domain.InvalidIn(fmt.Sprintf("widget %q", entry.Title), err)
		}

		drafts[i] = domain.WidgetDraft{
			Widget: domain.Widget{
				Kind: domain.WidgetKind(entry.Kind), Title: entry.Title, BoardID: entry.BoardID, ColSpan: entry.ColSpan, Config: config,
			},
			Grid: domain.GridWish{X: entry.GridX, Y: entry.GridY, W: entry.GridW, H: entry.GridH},
		}
	}

	return drafts, nil
}

func toConnectors(entries []connectorEntry) ([]domain.Connector, error) {
	connectors := make([]domain.Connector, len(entries))

	for i, entry := range entries {
		what := fmt.Sprintf("connector %q", entry.Name)

		id, err := parseID(entry.ID)
		if err != nil {
			return nil, domain.InvalidIn(what, err)
		}

		config, err := toJSON(entry.Config)
		if err != nil {
			return nil, domain.InvalidIn(what, err)
		}

		connectors[i] = domain.Connector{
			ID:              id,
			Kind:            domain.ConnectorKind(entry.Kind),
			Name:            entry.Name,
			Enabled:         entry.Enabled == nil || *entry.Enabled,
			PollIntervalSec: entry.PollIntervalSec,
			Config:          config,
		}
	}

	return connectors, nil
}

// toEmbeds puts the ID that a connector has here in place of the one it has in the file.
func toEmbeds(entries []embedEntry, connectors map[uuid.UUID]uuid.UUID) ([]domain.Embed, error) {
	embeds := make([]domain.Embed, len(entries))

	for i, entry := range entries {
		what := fmt.Sprintf("embed %q", entry.Title)

		id, err := parseID(entry.ID)
		if err != nil {
			return nil, domain.InvalidIn(what, err)
		}

		source, err := parseID(entry.SourceID)
		if err != nil {
			return nil, domain.InvalidIn(what, err)
		}

		if here, ok := connectors[source]; ok && source != uuid.Nil {
			source = here
		}

		embeds[i] = domain.Embed{
			ID:             id,
			Kind:           domain.EmbedKind(entry.Kind),
			Title:          entry.Title,
			SourceID:       source,
			Enabled:        entry.Enabled == nil || *entry.Enabled,
			AllowedOrigins: entry.AllowedOrigins,
		}

		if entry.Config != nil {
			embeds[i].Config = domain.EmbedConfig(*entry.Config)
		}
	}

	return embeds, nil
}

func parseID(raw string) (uuid.UUID, error) {
	if raw == "" {
		return uuid.Nil, nil
	}

	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, domain.Invalid("the ID is not a UUID")
	}

	return id, nil
}

// toYAML reads an object so that whole numbers are written as such.
func toYAML(raw json.RawMessage) (map[string]any, error) {
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, fmt.Errorf("decode config: %w", err)
	}

	whole, _ := wholeNumbers(object).(map[string]any)

	return whole, nil
}

func wholeNumbers(value any) any {
	// Beyond this a float64 no longer has every whole number.
	const exact = 1 << 53

	switch value := value.(type) {
	case float64:
		if value == math.Trunc(value) && math.Abs(value) < exact {
			return int64(value)
		}

		return value
	case []any:
		for i := range value {
			value[i] = wholeNumbers(value[i])
		}

		return value
	case map[string]any:
		for key := range value {
			value[key] = wholeNumbers(value[key])
		}

		return value
	default:
		return value
	}
}

func toJSON(config map[string]any) (json.RawMessage, error) {
	raw, err := json.Marshal(config)
	if err != nil {
		return nil, domain.Invalid("the config has something in it that cannot be stored")
	}

	return raw, nil
}
