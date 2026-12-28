package embeds

import (
	"encoding/json"
	"math"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

// Everything a stranger gets to see of The Ark itself is made in this file. It copies what is listed
// here, field by field. What there is of a connector is made by its plugin in the same way, and goes
// through pluginView: whatever a plugin overlooks, no address gets past that.

const (
	maxPublicBookmarks = 50

	// recentProbes is how many probes the availability is made of, and drawnProbes how many of
	// them are drawn.
	recentProbes = 60
	drawnProbes  = 30

	maxPublicName = 100
)

// View is an embed as a stranger sees it. What is on it is missing while nothing is known.
type View struct {
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Status string `json:"status"`
	// UpdatedAt is nil while nothing is known.
	UpdatedAt      *time.Time `json:"updated_at"`
	AllowedOrigins []string   `json:"allowed_origins"`

	SystemHealth *SystemHealthView `json:"system_health,omitempty"`
	Bookmarks    *BookmarksView    `json:"bookmarks,omitempty"`

	// PluginData is an object with what a plugin shows, and Section the name it has in the API if the
	// kind is older than plugins.
	PluginData json.RawMessage `json:"plugin_data,omitempty"`
	Section    string          `json:"-"`
	// Blocks are for the pages that do not know the plugin.
	Blocks []domain.UIBlock `json:"blocks,omitempty"`

	badge badge
}

// badge is what a plugin wants to have on the picture. Without a value it has nothing to say.
type badge struct{ label, value, tone string }

// SystemHealthView is The Ark itself.
type SystemHealthView struct {
	Database string `json:"database" enum:"up,down"`
}

// BookmarksView is one or several bookmarks.
type BookmarksView struct {
	Items []BookmarkView `json:"items" nullable:"false"`
	Total int            `json:"total" doc:"How many there are. The items may be fewer"`
	Up    int            `json:"up"`
	// Checked leaves out those that nobody looks after.
	Checked int `json:"checked" doc:"How many of them are checked at all"`
}

// BookmarkView is a bookmark and how its service is doing, without where that is.
type BookmarkView struct {
	Title           string   `json:"title"`
	Status          string   `json:"status" enum:"unknown,ok,degraded,error"`
	LatencyMS       *int     `json:"latency_ms"`
	AvailabilityPct *float64 `json:"availability_pct" doc:"The part of the last checks that were answered"`
	Times           []int64  `json:"times" nullable:"false" doc:"Seconds since 1970"`
	Latencies       []*int   `json:"latencies" nullable:"false" doc:"One for each of the times, null without an answer"`
	URL             string   `json:"url,omitempty" doc:"Only if the embed is set up to show links"`
}

// bookmarkView takes the latest probes of a bookmark, the oldest first.
func bookmarkView(bookmark domain.Bookmark, probes []domain.Snapshot, config domain.EmbedConfig) BookmarkView {
	view := BookmarkView{
		Title:     domain.PublicText(bookmark.Title, maxPublicName),
		Status:    string(domain.StatusUnknown),
		Times:     []int64{},
		Latencies: []*int{},
	}

	if config.ShowLinks {
		// It was checked when it was stored. A link on another site is worth a second look.
		if link, err := domain.NormalizeLink(bookmark.URL); err == nil {
			view.URL = link
		}
	}

	if len(probes) == 0 {
		return view
	}

	last, answered := probes[len(probes)-1], 0
	view.Status, view.LatencyMS = string(last.Status), last.LatencyMS

	for _, probe := range probes {
		if probe.Status != domain.StatusError {
			answered++
		}
	}

	// Not rounded up to 100, which would hide an outage.
	available := math.Floor(float64(answered)/float64(len(probes))*1000) / 10
	view.AvailabilityPct = &available

	for _, probe := range probes[max(0, len(probes)-drawnProbes):] {
		view.Times = append(view.Times, probe.RecordedAt.Unix())
		view.Latencies = append(view.Latencies, probe.LatencyMS)
	}

	return view
}

// bookmarksStatus is that of all of them together.
func bookmarksStatus(view *BookmarksView, statuses []domain.Status) domain.Status {
	down := 0

	for _, status := range statuses {
		if status == domain.StatusError {
			down++
		}
	}

	switch {
	case view.Checked == 0:
		return domain.StatusUnknown
	case down == view.Checked:
		return domain.StatusError
	case view.Up < view.Checked:
		return domain.StatusDegraded
	default:
		return domain.StatusOK
	}
}

// pluginView puts what a plugin says is public on a view. The plugin has left out what is not. This
// takes out what looks like an address in any text, and buttons and links.
func pluginView(view *View, spec domain.EmbedSpec, redaction domain.Redaction, shown domain.EmbedPluginView) {
	view.Section, view.PluginData = spec.Section, redaction.Object(shown.Data)

	if blocks := redaction.Blocks(shown.Blocks); len(blocks) > 0 {
		view.Blocks = blocks
	}

	if known(string(shown.Status)) {
		view.Status = string(shown.Status)
	}
}

func known(status string) bool {
	switch domain.Status(status) {
	case domain.StatusUnknown, domain.StatusOK, domain.StatusDegraded, domain.StatusError:
		return true
	default:
		return false
	}
}
