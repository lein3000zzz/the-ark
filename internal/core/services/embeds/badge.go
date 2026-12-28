package embeds

import (
	"cmp"
	"fmt"
	"html"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	// maxBadgeText is how many letters either side of a badge may have.
	maxBadgeText = 60

	badgeHeight  = 24
	badgePadding = 9.0
	badgeDot     = 13.0
	// A badge is written in letters of the same width, as nobody here can measure any others.
	badgeLetter = 6.6
	badgeFont   = "ui-monospace,SFMono-Regular,Menlo,Consolas,'Liberation Mono',monospace"

	styleSoft = "soft"

	themeLight = "light"
	themeAuto  = "auto"
)

// BadgeLook is how the page that shows a badge wants it. Whatever is unknown is the usual look:
// stark and dark.
type BadgeLook struct {
	// Style is stark or soft.
	Style string
	// Theme is dark, light, or auto for that of whoever looks at it.
	Theme string
	// Label is the left side, instead of the usual one.
	Label string
}

// badgeColors are the palettes of the web app as colours that every program knows.
type badgeColors struct {
	background, card, border, text, muted, accent, alarm string
}

var (
	starkDark  = badgeColors{"#000000", "#0a0a0a", "#262626", "#ffffff", "#8a8a8a", "#00e8ea", "#ea6a64"}
	starkLight = badgeColors{"#ffffff", "#ffffff", "#d8d8d8", "#000000", "#6e6e6e", "#007e83", "#b63132"}
	softDark   = badgeColors{"#121212", "#1c1c1c", "#303030", "#ebebeb", "#a4a4a4", "#57d4d4", "#ee8581"}
	softLight  = badgeColors{"#f8f8f8", "#ffffff", "#e1e1e1", "#1f1f1f", "#696969", "#007b7d", "#b63b39"}
)

func (c badgeColors) css() string {
	return fmt.Sprintf(".a{fill:%s}.b{fill:%s}.e{fill:none;stroke:%s}.m{fill:%s}.t{fill:%s}"+
		".ok{fill:%s}.degraded{fill:none;stroke:%s;stroke-width:1.5}.error{fill:%s}.unknown{fill:none;stroke:%s;stroke-width:1.5}",
		c.background, c.card, c.border, c.muted, c.text, c.accent, c.alarm, c.alarm, c.muted)
}

// drawBadge makes the picture. The view has already been through the sanitizer, and every text
// goes through badgeText on its way into the markup.
func drawBadge(view View, look BadgeLook) []byte {
	dark, light, corner := starkDark, starkLight, 0
	if look.Style == styleSoft {
		dark, light, corner = softDark, softLight, 6
	}

	colors := dark.css()

	switch look.Theme {
	case themeLight:
		colors = light.css()
	case themeAuto:
		colors = light.css() + "@media(prefers-color-scheme:dark){" + dark.css() + "}"
	}

	label := badgeText(cmp.Or(strings.TrimSpace(look.Label), badgeLabel(view)))
	message := badgeText(badgeMessage(view))
	left := math.Ceil(badgePadding*2 + badgeDot + textWidth(label))
	right := math.Ceil(badgePadding*2 + textWidth(message))
	status := view.Status

	if !slices.Contains([]string{"ok", "degraded", "error"}, status) {
		status = "unknown"
	}

	var out strings.Builder

	name := html.EscapeString(label + ": " + message)

	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" width="%g" height="%d" viewBox="0 0 %g %d" role="img" aria-label="%s">`,
		left+right, badgeHeight, left+right, badgeHeight, name)
	fmt.Fprintf(&out, `<title>%s</title><style>%s</style>`, name, colors)
	fmt.Fprintf(&out, `<clipPath id="r"><rect width="%g" height="%d" rx="%d"/></clipPath>`, left+right, badgeHeight, corner)
	fmt.Fprintf(&out, `<g clip-path="url(#r)"><rect class="b" width="%g" height="%d"/><rect class="a" x="%g" width="%g" height="%d"/></g>`,
		left, badgeHeight, left, right, badgeHeight)
	fmt.Fprintf(&out, `<rect class="e" x=".5" y=".5" width="%g" height="%d" rx="%d"/><path class="e" d="M%g .5V%g"/>`,
		left+right-1, badgeHeight-1, corner, left+.5, badgeHeight-.5)
	fmt.Fprintf(&out, `<circle class="%s" cx="%g" cy="%d" r="3"/>`, status, badgePadding+3, badgeHeight/2)
	fmt.Fprintf(&out, `<g font-family="%s" font-size="11">`, badgeFont)
	fmt.Fprintf(&out, `<text class="m" x="%g" y="16" textLength="%.4g">%s</text>`,
		badgePadding+badgeDot, textWidth(label), html.EscapeString(label))
	fmt.Fprintf(&out, `<text class="t" x="%g" y="16" textLength="%.4g">%s</text></g></svg>`,
		left+badgePadding, textWidth(message), html.EscapeString(message))

	return []byte(out.String())
}

// badgeText leaves out what XML does not allow even when it is escaped, and shortens the rest.
func badgeText(text string) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return ' '
		case unicode.Is(unicode.Cf, r), r&0xfffe == 0xfffe:
			// Such as what turns the direction of the text around, and what is no letter at all.
			return -1
		default:
			return r
		}
	}, strings.ToValidUTF8(text, ""))
	text = strings.Join(strings.Fields(text), " ")

	if letters := []rune(text); len(letters) > maxBadgeText {
		text = string(letters[:maxBadgeText-1]) + "…"
	}

	return text
}

// textWidth is about right: letters of Asian scripts and pictures are twice as wide.
func textWidth(text string) float64 {
	columns := 0

	for _, r := range text {
		switch {
		case unicode.In(r, unicode.Mn, unicode.Me):
		case r >= 0x1100 && (r <= 0x115f || (r >= 0x2e80 && r <= 0xa4cf) || (r >= 0xac00 && r <= 0xd7a3) ||
			(r >= 0xf900 && r <= 0xfaff) || (r >= 0xff00 && r <= 0xff60) || r >= 0x1f300):
			columns += 2
		default:
			columns++
		}
	}

	return float64(columns) * badgeLetter
}

func badgeLabel(view View) string {
	switch domain.EmbedKind(view.Kind) {
	case domain.EmbedSystemHealth:
		return "Ark"
	case domain.EmbedProxmox:
		return "Proxmox"
	case domain.EmbedTailscale:
		return "Tailscale"
	case domain.EmbedGrafanaAlerts:
		return "Grafana"
	case domain.EmbedCLIProxy:
		return "CLIProxy"
	case domain.EmbedBookmarks, domain.EmbedBookmarkStatus, domain.EmbedGrafanaMetric:
	}

	return view.Title
}

// badgeMessage says the most important thing about an embed in a few words.
func badgeMessage(view View) string {
	const separator = " · "

	switch {
	case view.SystemHealth != nil:
		if view.Status == string(domain.StatusOK) {
			return "operational"
		}

		return "degraded"
	case view.Proxmox != nil:
		message := fmt.Sprintf("%d/%d online", view.Proxmox.NodesOnline, view.Proxmox.NodesTotal)
		if cpu := view.Proxmox.CPUPct; cpu != nil {
			message += separator + wholePercent(*cpu) + " CPU"
		}

		return message
	case view.Tailscale != nil:
		message := fmt.Sprintf("%d/%d online", view.Tailscale.DevicesOnline, view.Tailscale.DevicesTotal)
		if view.Tailscale.KeyHealth != keysOK {
			message += separator + "check keys"
		}

		return message
	case view.Alerts != nil && view.Alerts.Firing != nil:
		message := strconv.Itoa(*view.Alerts.Firing) + " firing"
		if pending := view.Alerts.Pending; pending != nil && *pending > 0 {
			message += separator + strconv.Itoa(*pending) + " pending"
		}

		return message
	case view.Metric != nil && view.Metric.Value != nil:
		return amountIn(*view.Metric.Value, view.Metric.Unit)
	case view.CLIProxy != nil:
		message := "healthy"
		if view.Status != string(domain.StatusOK) {
			message = "degraded"
		}

		if left := view.CLIProxy.QuotaRemainingPct; left != nil {
			message += separator + wholePercent(*left) + " quota"
		}

		return message
	case view.Bookmarks != nil && view.Kind == string(domain.EmbedBookmarks) && view.Bookmarks.Checked > 0:
		return fmt.Sprintf("%d/%d up", view.Bookmarks.Up, view.Bookmarks.Checked)
	case view.Bookmarks != nil && view.Kind == string(domain.EmbedBookmarkStatus):
		message := statusWord(view.Status)
		if latency := view.Bookmarks.Items[0].LatencyMS; latency != nil {
			message += separator + strconv.Itoa(*latency) + " ms"
		}

		return message
	}

	return statusWord(view.Status)
}

func statusWord(status string) string {
	switch domain.Status(status) {
	case domain.StatusOK:
		return "up"
	case domain.StatusDegraded:
		return "degraded"
	case domain.StatusError:
		return "down"
	case domain.StatusUnknown:
	}

	return "no data"
}

func wholePercent(value float64) string { return strconv.Itoa(int(math.Round(value))) + "%" }

// amountIn writes a number of any size in a few letters, with its unit, as the web app does.
func amountIn(value float64, unit string) string {
	scales, step := []string{"", "k", "M", "G", "T"}, 1000.0

	switch strings.ToLower(unit) {
	case "%", "percent":
		return shortNumber(value) + "%"
	case "b", "bytes":
		scales, step, unit = []string{" B", " KiB", " MiB", " GiB", " TiB", " PiB"}, 1024, ""
	}

	scale := 0
	// What would be written as 1000 is 1k already.
	for math.Abs(value) >= step*0.9995 && scale < len(scales)-1 {
		value /= step
		scale++
	}

	return strings.TrimSpace(shortNumber(value) + scales[scale] + " " + unit)
}

func shortNumber(value float64) string {
	digits := 0

	switch size := math.Abs(value); {
	case size < 1:
		digits = 3
	case size < 100:
		digits = 1
	}

	text := strconv.FormatFloat(value, 'f', digits, 64)
	if digits > 0 {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}

	if text == "-0" {
		return "0"
	}

	return text
}
