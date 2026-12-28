package rest

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Time is a time that may be missing. APIs write that as an empty text, as the year 1, or not
// at all.
type Time struct{ *time.Time }

// UnmarshalJSON takes what is no time for none.
func (t *Time) UnmarshalJSON(raw []byte) error {
	parsed, err := time.Parse(time.RFC3339, strings.Trim(string(raw), `"`))
	if err != nil || parsed.Unix() <= 0 {
		t.Time = nil

		return nil //nolint:nilerr // One odd time must not cost everything else.
	}

	parsed = parsed.UTC()
	t.Time = &parsed

	return nil
}

// MetricPart makes a name one part of a metric's key, whose parts are separated by dots. The web
// app does the same to find the metrics of something by its name.
func MetricPart(name string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		default:
			return '_'
		}
	}, name)
}

// Count writes a number of things, such as 1 device or 2 devices.
func Count(number int, what string) string {
	if number == 1 {
		return "1 " + what
	}

	return fmt.Sprintf("%d %ss", number, what)
}

// maxNamed is how many things List names.
const maxNamed = 3

// List names the first few of some things, and says how many more there are.
func List(names []string) string {
	if len(names) <= maxNamed {
		return strings.Join(names, ", ")
	}

	return fmt.Sprintf("%s and %d more", strings.Join(names[:maxNamed], ", "), len(names)-maxNamed)
}

// Percent is a part of a whole, or 0 when there is no whole.
func Percent(part, whole float64) float64 {
	if whole <= 0 {
		return 0
	}

	return Round(part / whole * 100)
}

// Round leaves two digits after the point.
func Round(value float64) float64 { return math.Round(value*100) / 100 }
