package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/lein3000zzz/the-ark/pkg/pluginsdk"
)

const (
	pluginID   = "http-json"
	widgetKind = "http_json_values"
	embedKind  = "http_json_status"
)

// plugin has an HTTP client for addresses whose certificate is checked, and one for the others.
type plugin struct{ strict, lenient *http.Client }

var (
	_ pluginsdk.ConnectorPlugin  = (*plugin)(nil)
	_ pluginsdk.EndpointProvider = (*plugin)(nil)
	_ pluginsdk.SignalExtractor  = (*plugin)(nil)
	_ pluginsdk.Searcher         = (*plugin)(nil)
	_ pluginsdk.EmbedSanitizer   = (*plugin)(nil)
	_ pluginsdk.BadgeRenderer    = (*plugin)(nil)
	_ pluginsdk.UIProvider       = (*plugin)(nil)
)

func newPlugin() *plugin { return &plugin{strict: newClient(false), lenient: newClient(true)} }

func (*plugin) Manifest() pluginsdk.Manifest {
	return pluginsdk.Manifest{
		ID: pluginID, Name: "HTTP / JSON", Version: "1.0.0",
		Description: "Reads values out of the JSON that any HTTP address answers with.",
		Category:    pluginsdk.CategoryConnector,
		Capabilities: []pluginsdk.Capability{
			pluginsdk.CapabilityPoll, pluginsdk.CapabilitySignals, pluginsdk.CapabilitySearch, pluginsdk.CapabilityEmbeds,
			pluginsdk.CapabilityBadges, pluginsdk.CapabilityUIBlocks,
		},
		NavItem: &pluginsdk.NavItem{Slug: pluginID, Label: "HTTP / JSON", Icon: "globe", Order: 60},
		ConfigSchema: []pluginsdk.Field{
			{Key: "url", Label: "Address", Type: pluginsdk.FieldURL, Required: true, Placeholder: "https://api.example.com/v1/status"},
			{
				Key: "method", Label: "Method", Type: pluginsdk.FieldSelect, Default: http.MethodGet,
				Options: []pluginsdk.FieldOption{{Value: http.MethodGet, Label: "GET"}, {Value: http.MethodPost, Label: "POST"}},
			},
			{
				Key: "headers", Label: "Headers", Type: pluginsdk.FieldJSON, Placeholder: `{"Accept-Language": "en"}`,
				Help: "Sent along, as an object. They are shown and exported, so a credential goes into the secret.",
			},
			{Key: "timeout_sec", Label: "Timeout in seconds", Type: pluginsdk.FieldNumber, Default: defaultTimeoutSec, Help: "From 1 to 15."},
			{Key: "allow_insecure_tls", Label: "Accept any certificate", Type: pluginsdk.FieldBoolean, Default: false},
			{
				Key: "fields", Label: "Values", Type: pluginsdk.FieldJSON, Required: true,
				Placeholder: `[{"key": "load", "label": "Load", "json_path": "system.load[0]", "unit": "%"}]`,
				Help:        "A list of what to read. The path has the names on the way to a value with dots in between, and the numbers of list items.",
			},
		},
		SecretSchema: []pluginsdk.Field{
			{Key: "bearer_token", Label: "Bearer token", Type: pluginsdk.FieldSecret, Help: "Sent as Authorization: Bearer. Leave all of these empty for an address that needs none."},
			{Key: "header_name", Label: "Name of another header", Type: pluginsdk.FieldString, Placeholder: "X-API-Key"},
			{Key: "header_value", Label: "Its value", Type: pluginsdk.FieldSecret},
		},
		WidgetSpecs: []pluginsdk.WidgetSpec{{
			Kind: widgetKind, Title: "HTTP / JSON", Description: "The values that were read from an address.",
			DefaultColSpan: 2, DefaultW: 6, DefaultH: 4, RequiresConnector: true,
		}},
		EmbedSpecs: []pluginsdk.EmbedSpec{{
			Kind: embedKind, Title: "HTTP / JSON", Description: "Whether an address answers, and the numbers that were read from it.", NeedsSource: true,
			DefaultBadgeLabel: "API",
			ConfigFields: []pluginsdk.Field{{
				Key: "only", Label: "Only this value", Type: pluginsdk.FieldString, Help: "The key of one of the values. Empty shows all that are numbers.",
			}},
		}},
	}
}

func (*plugin) ValidateConfig(raw json.RawMessage) error {
	_, err := readConfig(raw)

	return err
}

func (*plugin) ValidateSecret(raw json.RawMessage) error {
	_, err := readSecret(raw)

	return err
}

// Endpoint is the server, and whether its certificate counts: that is who gets the credentials.
func (*plugin) Endpoint(raw json.RawMessage) string {
	config, err := readConfig(raw)
	if err != nil {
		return ""
	}

	return fmt.Sprintf("%s://%s insecure=%t", config.address.Scheme, strings.ToLower(config.address.Host), config.AllowInsecureTLS)
}

func (p *plugin) Test(ctx context.Context, rawConfig, rawSecret json.RawMessage) (pluginsdk.TestResult, error) {
	found, latency, err := p.read(ctx, rawConfig, rawSecret)
	if err != nil {
		return pluginsdk.TestResult{}, err
	}

	message := fmt.Sprintf("It answered %d, with %d of %d values", found.HTTPStatus, len(found.Values)-len(found.missing()), len(found.Values))
	if missing := found.missing(); len(missing) > 0 {
		message += ". Nothing was found for " + strings.Join(missing, ", ")
	}

	return pluginsdk.TestResult{Message: message, LatencyMS: &latency}, nil
}

func (p *plugin) Poll(ctx context.Context, rawConfig, rawSecret json.RawMessage) (pluginsdk.PollResult, error) {
	found, latency, err := p.read(ctx, rawConfig, rawSecret)
	if err != nil {
		return pluginsdk.PollResult{}, err
	}

	payload, err := json.Marshal(found)
	if err != nil {
		return pluginsdk.PollResult{}, fmt.Errorf("encode the values: %w", err)
	}

	result := pluginsdk.PollResult{Status: pluginsdk.StatusOK, LatencyMS: &latency, Payload: payload}

	if missing := found.missing(); len(missing) > 0 {
		result.Status, result.Reason = pluginsdk.StatusDegraded, "nothing was found for "+strings.Join(missing, ", ")
	}

	for _, value := range found.Values {
		if value.Number != nil {
			result.Samples = append(result.Samples, pluginsdk.Sample{Key: value.Key, Value: *value.Number})
		}
	}

	return result, nil
}

// payload is what was read. The address is not in it, so that it cannot get anywhere from here.
type payload struct {
	HTTPStatus int     `json:"http_status"`
	Values     []value `json:"values"`
}

// value is one of the fields of the config, with what was found for it.
type value struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Unit  string `json:"unit,omitempty"`
	// Number is there if it is one, or a text that is one, and State if it is true or false.
	Number *float64 `json:"number,omitempty"`
	State  *bool    `json:"state,omitempty"`
	// Text is what is shown.
	Text string `json:"text"`
	// Missing says that there is nothing at the path, or an object or a list.
	Missing bool `json:"missing,omitempty"`
}

func (v value) shown() string {
	switch {
	case v.Text == "":
		return "–"
	case v.Unit == "" || v.Number == nil:
		return v.Text
	case v.Unit == "%":
		return v.Text + v.Unit
	default:
		return v.Text + " " + v.Unit
	}
}

func (p payload) missing() []string {
	var missing []string

	for _, value := range p.Values {
		if value.Missing {
			missing = append(missing, value.Key)
		}
	}

	return missing
}

func (p payload) tone() pluginsdk.Status {
	if len(p.missing()) > 0 {
		return pluginsdk.StatusDegraded
	}

	return pluginsdk.StatusOK
}

func decode(raw json.RawMessage) payload {
	var found payload

	// It was written by Poll. If it was not, there is nothing in it.
	_ = json.Unmarshal(raw, &found)

	return found
}

// ExtractSignals has one for every value that is a number or a state, for alert rules to look at.
func (*plugin) ExtractSignals(raw json.RawMessage, _ pluginsdk.Connector) []pluginsdk.Signal {
	var signals []pluginsdk.Signal

	for _, value := range decode(raw).Values {
		signal := pluginsdk.Signal{Key: "value." + value.Key, Label: value.Label, Unit: value.Unit}

		switch {
		case value.Number != nil:
			signal.Kind, signal.Value = pluginsdk.SignalNumeric, *value.Number
		case value.State != nil:
			signal.Kind = pluginsdk.SignalState
			if *value.State {
				signal.Value = 1
			}
		default:
			continue
		}

		signals = append(signals, signal)
	}

	return signals
}

func (*plugin) SearchItems(raw json.RawMessage, connector pluginsdk.Connector) []pluginsdk.SearchItem {
	var items []pluginsdk.SearchItem

	for _, value := range decode(raw).Values {
		items = append(items, pluginsdk.SearchItem{
			Kind: "value", Title: value.Label, Subtitle: connector.Name + " · " + value.shown(),
			URL: "/plugins/" + pluginID + "?connector=" + connector.ID, Keywords: []string{value.Key},
		})
	}

	return items
}

func cards(values []value) pluginsdk.Block {
	block := pluginsdk.Block{Type: pluginsdk.BlockStatCards}

	for _, value := range values {
		stat := pluginsdk.Stat{Label: value.Label, Value: value.shown()}
		if value.Missing {
			stat.Tone, stat.Hint = pluginsdk.StatusDegraded, "not in the answer"
		}

		block.Stats = append(block.Stats, stat)
	}

	return block
}

func (*plugin) RenderPage(raw json.RawMessage, connector pluginsdk.Connector) []pluginsdk.Block {
	found := decode(raw)
	table := &pluginsdk.Table{
		Columns: []pluginsdk.Column{{Label: "Value"}, {Label: "Path"}, {Label: "Now", Align: "end"}}, Empty: "No values are configured.",
	}

	paths := map[string]string{}
	facts := []pluginsdk.Fact{{Label: "Answer", Value: strconv.Itoa(found.HTTPStatus) + " " + http.StatusText(found.HTTPStatus)}}

	// The config may have been changed since, in which case there is no path for some of them.
	if config, err := readConfig(connector.Config); err == nil {
		facts = append([]pluginsdk.Fact{{Label: "Address", Value: config.Method + " " + config.URL}}, facts...)

		for _, field := range config.Fields {
			paths[field.Key] = field.JSONPath
		}
	}

	for _, value := range found.Values {
		cell := pluginsdk.Cell{Text: value.shown()}
		if value.Missing {
			cell.Tone = pluginsdk.StatusDegraded
		}

		table.Rows = append(table.Rows, []pluginsdk.Cell{{Text: value.Label}, {Text: paths[value.Key]}, cell})
	}

	return []pluginsdk.Block{
		cards(found.Values),
		{Type: pluginsdk.BlockTable, Title: "Values", Table: table},
		{Type: pluginsdk.BlockFacts, Title: "Request", Facts: facts},
	}
}

func (*plugin) RenderWidget(_ string, raw json.RawMessage, _ pluginsdk.Connector, _ json.RawMessage) []pluginsdk.Block {
	return []pluginsdk.Block{cards(decode(raw).Values)}
}

// only is the key of the value that an embed is about, or empty for all of them.
func only(config pluginsdk.EmbedConfig) string {
	key, _ := config.Fields["only"].(string)

	return key
}

func (*plugin) ValidateEmbedConfig(_ string, connector json.RawMessage, embed pluginsdk.EmbedConfig) error {
	config, err := readConfig(connector)
	if err != nil {
		return err
	}

	if key := only(embed); key != "" && !slices.ContainsFunc(config.Fields, func(field field) bool { return field.Key == key }) {
		return pluginsdk.Invalid("there is no value with the key %q", key)
	}

	return nil
}

// public are the values that strangers may see: numbers and states, and never a text, which may say
// anything.
func public(raw json.RawMessage, config pluginsdk.EmbedConfig) []value {
	return slices.DeleteFunc(decode(raw).Values, func(value value) bool {
		return value.Number == nil && value.State == nil || only(config) != "" && only(config) != value.Key
	})
}

func (*plugin) SanitizeEmbed(
	_ string, latest pluginsdk.Snapshot, _ []pluginsdk.Snapshot, _ json.RawMessage, config pluginsdk.EmbedConfig,
) (pluginsdk.EmbedView, error) {
	type number struct {
		Label string   `json:"label"`
		Unit  string   `json:"unit,omitempty"`
		Value *float64 `json:"value,omitempty"`
		State *bool    `json:"state,omitempty"`
	}

	values := public(latest.Payload, config)
	shown := make([]number, len(values))

	for i, value := range values {
		shown[i] = number{Label: value.Label, Unit: value.Unit, Value: value.Number, State: value.State}
	}

	data, err := json.Marshal(map[string]any{"values": shown})
	if err != nil {
		return pluginsdk.EmbedView{}, fmt.Errorf("encode the values: %w", err)
	}

	view := pluginsdk.EmbedView{Status: decode(latest.Payload).tone(), Data: data}
	if len(values) > 0 {
		view.Blocks = []pluginsdk.Block{cards(values)}
	}

	return view, nil
}

// RenderBadge has the first value, and whether it answers if there is none.
func (*plugin) RenderBadge(_ string, latest pluginsdk.Snapshot, _ json.RawMessage, config pluginsdk.EmbedConfig) (pluginsdk.Badge, bool) {
	tone := decode(latest.Payload).tone()

	if values := public(latest.Payload, config); len(values) > 0 {
		return pluginsdk.Badge{Label: values[0].Label, Value: values[0].shown(), Tone: tone}, true
	}

	return pluginsdk.Badge{Value: "up", Tone: tone}, latest.Status != pluginsdk.StatusError
}
