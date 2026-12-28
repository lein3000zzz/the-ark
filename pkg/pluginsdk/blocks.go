package pluginsdk

// BlockType is what a block shows.
type BlockType string

// What a block can show.
const (
	BlockStatCards BlockType = "stat_cards"
	BlockMeters    BlockType = "meters"
	BlockTable     BlockType = "table"
	BlockChart     BlockType = "chart"
	BlockNotice    BlockType = "notice"
	BlockFacts     BlockType = "facts"
	BlockActions   BlockType = "actions"
	BlockTabs      BlockType = "tabs"
	BlockMarkdown  BlockType = "markdown"
)

// Block is one part of a page or a widget. It is data alone, and The Ark decides what it looks like. Only
// the field for its type is read.
type Block struct {
	Type  BlockType `json:"type"`
	Title string    `json:"title,omitempty"`

	Stats   []Stat   `json:"stats,omitempty"`
	Meters  []Meter  `json:"meters,omitempty"`
	Table   *Table   `json:"table,omitempty"`
	Chart   *Chart   `json:"chart,omitempty"`
	Notice  *Notice  `json:"notice,omitempty"`
	Facts   []Fact   `json:"facts,omitempty"`
	Actions []Action `json:"actions,omitempty"`
	Tabs    []Tab    `json:"tabs,omitempty"`
	// Markdown is simple Markdown. HTML in it is shown as text.
	Markdown string `json:"markdown,omitempty"`
}

// Stat is a number or a word that matters, with what it is about.
type Stat struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Hint  string `json:"hint,omitempty"`
	Tone  Status `json:"tone,omitempty"`
}

// Meter is how much of something is used.
type Meter struct {
	Label string `json:"label"`
	// Pct is from 0 to 100, or nil when nobody knows.
	Pct *float64 `json:"pct"`
	// Text is shown instead of the percentage.
	Text string `json:"text,omitempty"`
	Tone Status `json:"tone,omitempty"`
}

// Table is a table. Each row has a cell for every column.
type Table struct {
	Columns []Column `json:"columns"`
	Rows    [][]Cell `json:"rows"`
	// Empty is what to say without any rows.
	Empty string `json:"empty,omitempty"`
}

// Column is a column of a table.
type Column struct {
	Label string `json:"label"`
	// Align is start or end.
	Align string `json:"align,omitempty"`
}

// Cell is a cell of a table.
type Cell struct {
	Text string `json:"text"`
	Tone Status `json:"tone,omitempty"`
	URL  string `json:"url,omitempty"`
}

// Chart is some numbers over time.
type Chart struct {
	Unit string `json:"unit,omitempty"`
	// Times are seconds since 1970, the oldest first.
	Times  []int64  `json:"times"`
	Series []Series `json:"series"`
}

// Series is a line of a chart. It has one value for each of the times, nil for none.
type Series struct {
	Label  string     `json:"label"`
	Values []*float64 `json:"values"`
}

// Notice is something to be told.
type Notice struct {
	Tone Status `json:"tone,omitempty"`
	Text string `json:"text"`
}

// Fact is a detail by its name.
type Fact struct {
	Label string `json:"label"`
	Value string `json:"value"`
	URL   string `json:"url,omitempty"`
}

// Action is a button for one of the actions of the plugin.
type Action struct {
	Action string         `json:"action"`
	Label  string         `json:"label"`
	Params map[string]any `json:"params,omitempty"`
	// Confirm is what to ask first.
	Confirm string `json:"confirm,omitempty"`
}

// Tab is one of several groups of blocks, of which one is shown.
type Tab struct {
	Label  string  `json:"label"`
	Blocks []Block `json:"blocks"`
}
