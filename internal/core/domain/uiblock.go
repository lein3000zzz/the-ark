package domain

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Limits on what a plugin can put on a page.
const (
	maxBlocks        = 40
	maxBlockItems    = 100
	maxTableColumns  = 12
	maxTableRows     = 500
	maxChartSeries   = 8
	maxChartPoints   = 2000
	maxBlockText     = 500
	maxBlockMarkdown = 20_000
	maxActionParams  = 8 * 1024
)

// UIBlockType is what a block shows.
type UIBlockType string

// What a block can show.
const (
	BlockStatCards UIBlockType = "stat_cards"
	BlockMeters    UIBlockType = "meters"
	BlockTable     UIBlockType = "table"
	BlockChart     UIBlockType = "chart"
	BlockNotice    UIBlockType = "notice"
	BlockFacts     UIBlockType = "facts"
	BlockActions   UIBlockType = "actions"
	BlockTabs      UIBlockType = "tabs"
	BlockMarkdown  UIBlockType = "markdown"
)

// UIBlock is one part of a page or a widget, as a plugin describes it. It is data alone: there is no
// markup or script in it, and the pages decide what it looks like. Only the field for its type is
// there.
type UIBlock struct {
	Type  UIBlockType `json:"type" enum:"stat_cards,meters,table,chart,notice,facts,actions,tabs,markdown"`
	Title string      `json:"title,omitempty"`

	Stats    []UIStat   `json:"stats,omitempty" nullable:"false"`
	Meters   []UIMeter  `json:"meters,omitempty" nullable:"false"`
	Table    *UITable   `json:"table,omitempty"`
	Chart    *UIChart   `json:"chart,omitempty"`
	Notice   *UINotice  `json:"notice,omitempty"`
	Facts    []UIFact   `json:"facts,omitempty" nullable:"false"`
	Actions  []UIAction `json:"actions,omitempty" nullable:"false"`
	Tabs     []UITab    `json:"tabs,omitempty" nullable:"false"`
	Markdown string     `json:"markdown,omitempty" doc:"Simple Markdown. HTML in it is shown as text"`
}

// UIStat is a number or a word that matters, with what it is about.
type UIStat struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Hint  string `json:"hint,omitempty"`
	Tone  Status `json:"tone,omitempty" enum:"unknown,ok,degraded,error"`
}

// UIMeter is how much of something is used.
type UIMeter struct {
	Label string   `json:"label"`
	Pct   *float64 `json:"pct" doc:"From 0 to 100. Null when nobody knows"`
	Text  string   `json:"text,omitempty" doc:"What to show instead of the percentage"`
	Tone  Status   `json:"tone,omitempty" enum:"unknown,ok,degraded,error"`
}

// UITable is a table.
type UITable struct {
	Columns []UIColumn `json:"columns" nullable:"false"`
	Rows    [][]UICell `json:"rows" nullable:"false" doc:"Each has a cell for every column"`
	Empty   string     `json:"empty,omitempty" doc:"What to say without any rows"`
}

// UIColumn is a column of a table.
type UIColumn struct {
	Label string `json:"label"`
	Align string `json:"align,omitempty" enum:"start,end"`
}

// UICell is a cell of a table.
type UICell struct {
	Text string `json:"text"`
	Tone Status `json:"tone,omitempty" enum:"unknown,ok,degraded,error"`
	URL  string `json:"url,omitempty"`
}

// UIChart is some numbers over time.
type UIChart struct {
	Unit   string     `json:"unit,omitempty"`
	Times  []int64    `json:"times" nullable:"false" doc:"Seconds since 1970, the oldest first"`
	Series []UISeries `json:"series" nullable:"false"`
}

// UISeries is a line of a chart.
type UISeries struct {
	Label  string     `json:"label"`
	Values []*float64 `json:"values" nullable:"false" doc:"One for each of the times, null for none"`
}

// UINotice is something to be told.
type UINotice struct {
	Tone Status `json:"tone,omitempty" enum:"unknown,ok,degraded,error"`
	Text string `json:"text"`
}

// UIFact is a detail by its name.
type UIFact struct {
	Label string `json:"label"`
	Value string `json:"value"`
	URL   string `json:"url,omitempty"`
}

// UIAction is a button for one of the actions of the plugin.
type UIAction struct {
	Action string         `json:"action" pattern:"^[a-z][a-z0-9_-]{1,31}$"`
	Label  string         `json:"label"`
	Params map[string]any `json:"params,omitempty" doc:"What to send along"`
	// Confirm is what to ask first. An action that needs it is asked about in any case.
	Confirm string `json:"confirm,omitempty" doc:"What to ask before it is done"`
}

// UITab is one of several groups of blocks, of which one is shown.
type UITab struct {
	Label  string    `json:"label"`
	Blocks []UIBlock `json:"blocks" nullable:"false"`
}

// CleanBlocks returns what of the blocks can be shown: those of a known type, with something in them,
// and not too much of it. Nothing in them leads anywhere but to the dashboard or the web.
func CleanBlocks(blocks []UIBlock) []UIBlock { return blockCleaner{text: blockText}.all(blocks, true) }

func blockText(text string) string { return shorten(CleanReason(text), maxBlockText) }

type blockCleaner struct {
	text func(string) string
	// public is set for strangers.
	public *Redaction
}

func (c blockCleaner) all(blocks []UIBlock, tabs bool) []UIBlock {
	clean := []UIBlock{}

	for _, block := range blocks {
		if block, ok := c.block(block, tabs); ok && len(clean) < maxBlocks {
			clean = append(clean, block)
		}
	}

	return clean
}

// block copies the field for the type and nothing else. Tabs within tabs are left out.
func (c blockCleaner) block(from UIBlock, tabs bool) (UIBlock, bool) {
	block := UIBlock{Type: from.Type, Title: c.text(from.Title)}

	switch from.Type {
	case BlockStatCards:
		block.Stats = firstOf(from.Stats, maxBlockItems, func(stat UIStat) UIStat {
			return UIStat{Label: c.text(stat.Label), Value: c.text(stat.Value), Hint: c.text(stat.Hint), Tone: toneOf(stat.Tone)}
		})

		return block, len(block.Stats) > 0
	case BlockMeters:
		block.Meters = firstOf(from.Meters, maxBlockItems, func(meter UIMeter) UIMeter {
			return UIMeter{Label: c.text(meter.Label), Pct: percentage(meter.Pct), Text: c.text(meter.Text), Tone: toneOf(meter.Tone)}
		})

		return block, len(block.Meters) > 0
	case BlockTable:
		block.Table = c.table(from.Table)

		return block, block.Table != nil
	case BlockChart:
		block.Chart = c.chart(from.Chart)

		return block, block.Chart != nil
	case BlockNotice:
		if from.Notice != nil {
			block.Notice = &UINotice{Tone: toneOf(from.Notice.Tone), Text: c.text(from.Notice.Text)}
		}

		return block, block.Notice != nil && block.Notice.Text != ""
	case BlockFacts:
		block.Facts = firstOf(from.Facts, maxBlockItems, func(fact UIFact) UIFact {
			return UIFact{Label: c.text(fact.Label), Value: c.text(fact.Value), URL: c.link(fact.URL)}
		})

		return block, len(block.Facts) > 0
	case BlockActions:
		block.Actions = c.actions(from.Actions)

		return block, len(block.Actions) > 0
	case BlockTabs:
		if tabs {
			block.Tabs = firstOf(from.Tabs, maxTableColumns, func(tab UITab) UITab {
				return UITab{Label: c.text(tab.Label), Blocks: c.all(tab.Blocks, false)}
			})
		}

		return block, len(block.Tabs) > 0
	case BlockMarkdown:
		block.Markdown = c.markdown(from.Markdown)

		return block, block.Markdown != ""
	default:
		return UIBlock{}, false
	}
}

func (c blockCleaner) table(from *UITable) *UITable {
	if from == nil || len(from.Columns) == 0 {
		return nil
	}

	table := &UITable{
		Columns: firstOf(from.Columns, maxTableColumns, func(column UIColumn) UIColumn {
			align := ""
			if column.Align == "end" || column.Align == "start" {
				align = column.Align
			}

			return UIColumn{Label: c.text(column.Label), Align: align}
		}),
		Empty: c.text(from.Empty),
	}
	table.Rows = firstOf(from.Rows, maxTableRows, func(row []UICell) []UICell {
		cells := make([]UICell, len(table.Columns))
		for i := range cells {
			if i < len(row) {
				cells[i] = UICell{Text: c.text(row[i].Text), Tone: toneOf(row[i].Tone), URL: c.link(row[i].URL)}
			}
		}

		return cells
	})

	return table
}

func (c blockCleaner) chart(from *UIChart) *UIChart {
	if from == nil || len(from.Series) == 0 {
		return nil
	}

	skipped := max(0, len(from.Times)-maxChartPoints)
	times := append([]int64{}, from.Times[skipped:]...)

	if !slices.IsSorted(times) {
		return nil
	}

	return &UIChart{
		Unit: c.text(from.Unit), Times: times,
		Series: firstOf(from.Series, maxChartSeries, func(series UISeries) UISeries {
			values := make([]*float64, len(times))

			for i := range values {
				if at := i + skipped; at < len(series.Values) && series.Values[at] != nil && finite(*series.Values[at]) {
					value := *series.Values[at]
					values[i] = &value
				}
			}

			return UISeries{Label: c.text(series.Label), Values: values}
		}),
	}
}

func (c blockCleaner) actions(from []UIAction) []UIAction {
	if c.public != nil {
		return nil
	}

	var actions []UIAction

	for _, action := range from[:min(len(from), maxBlockItems)] {
		params, err := json.Marshal(action.Params)
		if err != nil || len(params) > maxActionParams || !ValidSlug(action.Action) {
			continue
		}

		actions = append(actions, UIAction{
			Action: action.Action, Label: c.text(action.Label), Params: action.Params, Confirm: c.text(action.Confirm),
		})
	}

	return actions
}

func (c blockCleaner) markdown(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}

		return r
	}, strings.ToValidUTF8(text, ""))

	if c.public != nil {
		text = c.public.markdown(text)
	}

	return strings.TrimSpace(shorten(text, maxBlockMarkdown))
}

func (c blockCleaner) link(raw string) string {
	if c.public != nil {
		return ""
	}

	return SafeLink(raw)
}

func firstOf[T any](all []T, most int, clean func(T) T) []T {
	found := make([]T, 0, min(len(all), most))
	for _, one := range all[:min(len(all), most)] {
		found = append(found, clean(one))
	}

	return found
}

func toneOf(tone Status) Status {
	switch tone {
	case StatusUnknown, StatusOK, StatusDegraded, StatusError:
		return tone
	default:
		return ""
	}
}

func percentage(value *float64) *float64 {
	if value == nil || !finite(*value) {
		return nil
	}

	within := min(max(*value, 0), 100)

	return &within
}

// SafeLink drops an address that is neither a page of the dashboard nor on the web: what a connector
// says comes from another machine.
func SafeLink(raw string) string {
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") && !strings.ContainsAny(raw, "\\\t\r\n") {
		return raw
	}

	link, err := NormalizeLink(raw)
	if err != nil {
		return ""
	}

	return link
}

// PluginPageView is what a plugin makes of the last poll of a connector.
type PluginPageView struct {
	// Plugin is the ID of the one that made it.
	Plugin string
	// Supported is false for a plugin that describes no pages, which then has one of its own or none.
	Supported bool
	Blocks    []UIBlock
	// UpdatedAt is when the connector was read, or nil before that.
	UpdatedAt *time.Time
}
