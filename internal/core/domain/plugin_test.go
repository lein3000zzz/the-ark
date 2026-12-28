package domain_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

func TestSlugs(t *testing.T) {
	t.Parallel()

	for _, good := range []string{"ab", "acme", "acme-2", "acme_two", strings.Repeat("a", 32)} {
		assert.True(t, domain.ValidSlug(good), good)
		assert.True(t, domain.ConnectorKind(good).Valid(), good)
	}

	for _, bad := range []string{"", "a", "Acme", "2acme", "-acme", "ac me", "ac/me", "..", "acme\n", "acmé", strings.Repeat("a", 33)} {
		assert.False(t, domain.ValidSlug(bad), "%q", bad)
	}
}

func TestSignals(t *testing.T) {
	t.Parallel()

	at := time.Now()

	for name, test := range map[string]struct {
		signal domain.Signal
		valid  bool
	}{
		"number":              {domain.Signal{Key: "cpu", Kind: domain.SignalNumeric, Value: 7}, true},
		"state":               {domain.Signal{Key: "up", Kind: domain.SignalState, Value: 1}, true},
		"expiry":              {domain.Signal{Key: "key", Kind: domain.SignalExpiry, Timestamp: &at}, true},
		"no key":              {domain.Signal{Kind: domain.SignalNumeric}, false},
		"no kind":             {domain.Signal{Key: "cpu"}, false},
		"half a state":        {domain.Signal{Key: "up", Kind: domain.SignalState, Value: 0.5}, false},
		"expiry without time": {domain.Signal{Key: "key", Kind: domain.SignalExpiry}, false},
		"no number":           {domain.Signal{Key: "cpu", Kind: domain.SignalNumeric, Value: math.NaN()}, false},
		"two lines":           {domain.Signal{Key: "cpu\n", Kind: domain.SignalNumeric}, false},
	} {
		assert.Equal(t, test.valid, test.signal.Valid(), name)
	}
}

func TestFieldsCheckValues(t *testing.T) {
	t.Parallel()

	options := []domain.FieldOption{{Value: "a", Label: "A"}}

	for name, test := range map[string]struct {
		field domain.PluginField
		value any
		valid bool
	}{
		"text":                  {domain.PluginField{Type: domain.FieldString}, "x", true},
		"text of two lines":     {domain.PluginField{Type: domain.FieldString}, "x\ny", false},
		"textarea of two lines": {domain.PluginField{Type: domain.FieldTextarea}, "x\ny", true},
		"long text":             {domain.PluginField{Type: domain.FieldTextarea}, strings.Repeat("x", 5000), false},
		"number":                {domain.PluginField{Type: domain.FieldNumber}, 1.5, true},
		"number as a text":      {domain.PluginField{Type: domain.FieldNumber}, "1.5", false},
		"boolean":               {domain.PluginField{Type: domain.FieldBoolean}, false, true},
		"boolean as a number":   {domain.PluginField{Type: domain.FieldBoolean}, 1.0, false},
		"url":                   {domain.PluginField{Type: domain.FieldURL}, "https://example.com", true},
		"script as a url":       {domain.PluginField{Type: domain.FieldURL}, "javascript:alert(1)", false},
		"option":                {domain.PluginField{Type: domain.FieldSelect, Options: options}, "a", true},
		"no option":             {domain.PluginField{Type: domain.FieldSelect, Options: options}, "b", false},
		"json":                  {domain.PluginField{Type: domain.FieldJSON}, []any{1.0, "x"}, true},
	} {
		assert.Equal(t, test.valid, test.field.Check(test.value) == nil, name)
	}
}

func number(value float64) *float64 { return &value }

func everyBlock() []domain.UIBlock {
	return []domain.UIBlock{
		{Type: domain.BlockStatCards, Title: "At 10.0.0.5", Stats: []domain.UIStat{{Label: "nas.lan", Value: "ada@example.com", Tone: "loud"}}},
		{Type: domain.BlockMeters, Meters: []domain.UIMeter{{Label: "CPU", Pct: number(140)}, {Label: "None", Pct: number(math.NaN())}}},
		{Type: domain.BlockTable, Table: &domain.UITable{
			Columns: []domain.UIColumn{{Label: "Host", Align: "middle"}, {Label: "Address", Align: "end"}},
			Rows: [][]domain.UICell{
				{{Text: "web", URL: "https://web.example.com", Tone: domain.StatusOK}, {Text: "fd7a:115c:a1e0::7"}, {Text: "too many"}},
				{{Text: "db", URL: "javascript:alert(1)"}},
			},
		}},
		{Type: domain.BlockChart, Chart: &domain.UIChart{
			Times: []int64{60, 120}, Series: []domain.UISeries{{Label: "x", Values: []*float64{number(1)}}},
		}},
		{Type: domain.BlockNotice, Notice: &domain.UINotice{Tone: domain.StatusError, Text: "See https://nas.lan/x\x00"}},
		{Type: domain.BlockFacts, Facts: []domain.UIFact{{Label: "Page", Value: "here", URL: "/plugins/acme"}}},
		{Type: domain.BlockActions, Actions: []domain.UIAction{
			{Action: "restart", Label: "Restart", Params: map[string]any{"host": "10.0.0.5"}}, {Action: "../x", Label: "Odd"},
		}},
		{Type: domain.BlockTabs, Tabs: []domain.UITab{{Label: "One", Blocks: []domain.UIBlock{
			{Type: domain.BlockNotice, Notice: &domain.UINotice{Text: "laptop.tail1234.ts.net"}},
			{Type: domain.BlockTabs, Tabs: []domain.UITab{{Label: "Within"}}},
		}}}},
		{Type: domain.BlockMarkdown, Markdown: "# One\n\n- 10.0.0.5\n  - nas.lan <script>"},
	}
}

func TestCleanBlocks(t *testing.T) {
	t.Parallel()

	blocks := domain.CleanBlocks(append(everyBlock(),
		domain.UIBlock{Type: "iframe", Markdown: "x"}, domain.UIBlock{Type: domain.BlockTable},
		domain.UIBlock{Type: domain.BlockNotice, Markdown: "in the wrong place"},
		domain.UIBlock{Type: domain.BlockChart, Chart: &domain.UIChart{Times: []int64{2, 1}, Series: []domain.UISeries{{}}}},
	))
	require.Len(t, blocks, 9, "one of each, and none of what cannot be shown")

	assert.Empty(t, blocks[0].Stats[0].Tone)
	assert.InDelta(t, 100, *blocks[1].Meters[0].Pct, 0)
	assert.Nil(t, blocks[1].Meters[1].Pct)

	table := blocks[2].Table
	assert.Empty(t, table.Columns[0].Align)
	assert.Equal(t, "end", table.Columns[1].Align)
	assert.Equal(t, "https://web.example.com", table.Rows[0][0].URL)
	assert.Len(t, table.Rows[0], 2)
	assert.Len(t, table.Rows[1], 2)
	assert.Empty(t, table.Rows[1][0].URL)

	assert.Len(t, blocks[3].Chart.Series[0].Values, 2)
	assert.Nil(t, blocks[3].Chart.Series[0].Values[1])
	assert.Equal(t, "/plugins/acme", blocks[5].Facts[0].URL)
	assert.Len(t, blocks[6].Actions, 1)
	assert.Len(t, blocks[7].Tabs[0].Blocks, 1, "no tabs within tabs")
	assert.Equal(t, "# One\n\n- 10.0.0.5\n  - nas.lan <script>", blocks[8].Markdown, "the pages show that as text")

	raw, err := json.Marshal(blocks)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "javascript:")

	many := make([]domain.UIBlock, 200)
	for i := range many {
		many[i] = blocks[4]
	}

	assert.Len(t, domain.CleanBlocks(many), 40)
}

func TestRedaction(t *testing.T) {
	t.Parallel()

	raw, err := json.Marshal(domain.Redaction{LocalNames: true}.Blocks(everyBlock()))
	require.NoError(t, err)

	for _, private := range []string{"10.0.0.5", "nas.lan", "ada@", "ts.net", "fd7a", "https://", "restart", "/plugins/acme"} {
		assert.NotContains(t, string(raw), private)
	}

	assert.Contains(t, string(raw), `# One\n\n- •••\n  - •••`, "it is still a list")

	data := json.RawMessage(`{"10.0.0.5":{"names":["pve1.lan","at 10.0.0.6:8006"],"n":12345678901234567890}}`)
	assert.JSONEq(t, `{"•••":{"names":["pve1.lan","at •••"],"n":12345678901234567890}}`, string(domain.Redaction{}.Object(data)),
		"a plugin that comes along was asked whether to show names")
	assert.JSONEq(t, `{"•••":{"names":["•••","at •••"],"n":12345678901234567890}}`,
		string(domain.Redaction{LocalNames: true}.Object(data)))
	assert.Nil(t, domain.Redaction{}.Object(json.RawMessage(`[1]`)))

	for range 50 {
		assert.JSONEq(t, `{"•••":"up","••• 2":"down"}`,
			string(domain.Redaction{}.Object(json.RawMessage(`{"10.0.0.2":"down","10.0.0.1":"up"}`))), "the same every time")
	}

	// Wherever a long text is cut, nobody sees the beginning of an address.
	for length := 470; length < 505; length++ {
		text := domain.Redaction{LocalNames: true}.Text(strings.Repeat("a", length) + " 203.0.113.77 backup-nas.internal")
		assert.NotContains(t, text, "203")
		assert.NotContains(t, text, "backup")
	}
	assert.Nil(t, domain.Redaction{}.Object(nil))
}

func TestSafeLink(t *testing.T) {
	t.Parallel()

	for raw, want := range map[string]string{
		"/plugins/acme?x=1": "/plugins/acme?x=1", "https://example.com/": "https://example.com/", "//evil.example": "", `/\evil.example`: "",
		"javascript:alert(1)": "", "data:text/html,x": "", "/a\tb": "", "": "",
	} {
		assert.Equal(t, want, domain.SafeLink(raw), raw)
	}
}
