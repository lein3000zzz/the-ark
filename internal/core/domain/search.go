package domain

// What a search can find.
const (
	SearchBookmark  = "bookmark"
	SearchWidget    = "widget"
	SearchConnector = "connector"
	// SearchResource is something a connector knows of, such as a virtual machine.
	SearchResource = "resource"
)

// SearchItem is one thing a search can find.
type SearchItem struct {
	Kind     string
	Title    string
	Subtitle string
	// URL is where it leads: a path of the dashboard, or an http or https address.
	URL string
	// Keywords are found too, but not shown.
	Keywords []string
}
