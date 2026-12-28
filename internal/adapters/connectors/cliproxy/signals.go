package cliproxy

import (
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
)

// observation is what a provider last said about its limits, along with some answer. The proxy
// passes on the headers as they came.
type observation struct {
	ObservedAt rest.Time         `json:"observed_at"`
	Signals    map[string]string `json:"signals"`
}

// signals are an observation with names of one kind: small letters, with dashes in between.
type signals struct {
	at     *time.Time
	values map[string]string
}

// The providers name their headers differently, but the ends of the names say what they are.
const (
	endUtilization = "-utilization"
	endUsed        = "-used-percent"
	endRemaining   = "-remaining-percent"
	endPlan        = "plan-type"
)

// signals returns what is known of all of an account or, if that is nothing, of the model that
// was heard of last.
func (f authFile) signals() signals {
	latest := f.Quota

	if len(latest.Signals) == 0 {
		for _, model := range slices.Sorted(maps.Keys(f.ModelQuotas)) {
			one := f.ModelQuotas[model]
			if at := one.ObservedAt.Time; at != nil && (latest.ObservedAt.Time == nil || at.After(*latest.ObservedAt.Time)) {
				latest = one
			}
		}
	}

	found := signals{at: latest.ObservedAt.Time, values: map[string]string{}}
	for name, value := range latest.Signals {
		name = strings.ToLower(strings.TrimSpace(name))
		// In a name with dashes, an underscore is a part of a word, such as 7d_large.
		if !strings.Contains(name, "-") {
			name = strings.ReplaceAll(name, "_", "-")
		}

		found.values[name] = strings.TrimSpace(value)
	}

	return found
}

func (s signals) plan() string {
	for _, name := range slices.Sorted(maps.Keys(s.values)) {
		if name == "plan" || strings.HasSuffix(name, endPlan) {
			return s.values[name]
		}
	}

	return ""
}

// windows reads the limits out of the headers.
func (s signals) windows(now time.Time) []quotaWindow {
	var found []quotaWindow

	for _, name := range slices.Sorted(maps.Keys(s.values)) {
		value, ok := percentOf(s.values[name])
		if !ok {
			continue
		}

		var window quotaWindow

		if prefix, ok := strings.CutSuffix(name, endUtilization); ok {
			// 0.25 is a quarter of what there is. What is paid for beyond that is not a quota.
			if window = s.named(prefix); window.Window == "overage" {
				continue
			}

			window.RemainingPct = 100 - value*100
		} else if prefix, ok := strings.CutSuffix(name, endUsed); ok {
			// Some send a second window that is empty, for a plan that has only one.
			if s.values[prefix+"-window-minutes"] == "0" {
				continue
			}

			window = s.grouped(prefix)
			window.RemainingPct = 100 - value
		} else if prefix, ok := strings.CutSuffix(name, endRemaining); ok {
			window = s.named(strings.TrimSuffix(prefix, "-quota"))
			window.ResetsAt = s.reset(prefix)
			window.RemainingPct = value

			// These do not come with every answer, so nobody knows about the time since the reset.
			if window.ResetsAt != nil && !window.ResetsAt.After(now) {
				continue
			}
		} else {
			continue
		}

		window.ObservedAt = s.at
		found = append(found, window.at(now))
	}

	return found
}

// named is for headers whose last part is the window, such as …-5h.
func (s signals) named(prefix string) quotaWindow {
	return quotaWindow{
		Window: strings.ReplaceAll(prefix[strings.LastIndex(prefix, "-")+1:], "_", " "), ResetsAt: s.reset(prefix),
	}
}

// grouped is for headers that count windows, such as x-acme-review-primary, and say how long each
// is in another header.
func (s signals) grouped(prefix string) quotaWindow {
	window := quotaWindow{ResetsAt: s.reset(prefix)}
	cut := strings.LastIndex(prefix, "-")
	group, which := prefix[:max(cut, 0)], prefix[cut+1:]

	window.Window = which
	if minutes, err := strconv.Atoi(s.values[prefix+"-window-minutes"]); err == nil && minutes > 0 {
		window.Window = lengthOf(minutes)
	}

	window.Group = s.values[group+"-limit-name"]
	if window.Group == "" {
		// Without the x and the name of the provider, nothing is left of the main limit.
		if parts := strings.SplitN(group, "-", 3); len(parts) == 3 {
			window.Group = strings.ReplaceAll(parts[2], "-", " ")
		}
	}

	return window
}

func lengthOf(minutes int) string {
	const (
		hour = 60
		day  = 24 * hour
	)

	switch {
	case minutes%day == 0:
		return fmt.Sprintf("%dd", minutes/day)
	case minutes%hour == 0:
		return fmt.Sprintf("%dh", minutes/hour)
	default:
		return fmt.Sprintf("%dmin", minutes)
	}
}

func (s signals) reset(prefix string) *time.Time {
	if at := momentOf(cmp.Or(s.values[prefix+"-reset-at"], s.values[prefix+"-reset"])); at != nil {
		return at
	}

	seconds, err := strconv.ParseFloat(s.values[prefix+"-reset-after-seconds"], 64)
	if err != nil || s.at == nil || !(seconds >= 0 && seconds < 1e9) {
		return nil
	}

	at := s.at.Add(time.Duration(seconds) * time.Second)

	return &at
}

// at fits a window to the time: once it has ended, everything is left of the next one. That holds
// for what comes along with answers, as any request since then would have brought news, and for
// what the proxy asked for a few minutes ago.
func (w quotaWindow) at(now time.Time) quotaWindow {
	w.RemainingPct = rest.Round(min(max(w.RemainingPct, 0), 100))

	if w.ResetsAt != nil && !w.ResetsAt.After(now.Add(time.Duration(w.ServerTimeOffsetMS)*time.Millisecond)) {
		w.RemainingPct, w.ResetsAt, w.Renewed = 100, nil, true
	}

	return w
}

func percentOf(raw string) (float64, bool) {
	value, err := strconv.ParseFloat(strings.TrimSuffix(raw, "%"), 64)

	return value, err == nil && !math.IsNaN(value) && !math.IsInf(value, 0)
}

// momentOf reads a time, which is written out or in seconds or milliseconds since 1970.
func momentOf(raw string) *time.Time {
	raw = strings.TrimSpace(raw)

	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		number, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || number <= 0 {
			return nil
		}

		if number >= 1e11 {
			number /= 1000
		}

		// JSON has no years of five digits.
		if number >= 1e11 {
			return nil
		}

		at = time.Unix(number, 0)
	}

	// Such as the year 1, which is how some write that there is no time.
	if at.Unix() <= 0 {
		return nil
	}

	at = at.UTC()

	return &at
}
