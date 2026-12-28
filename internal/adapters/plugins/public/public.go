// Package public has what the plugins share to show something to strangers.
//
// A plugin copies what may be public out of a snapshot, field by field. It never passes on a snapshot,
// the reason of a failure or anything else that it does not name: what a connector reads one day is
// not on a public page the next.
package public

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	maxName = 100

	// Separator is between the parts of what a badge says.
	Separator = " · "
)

// Name makes the name of something fit for strangers. It still must be shown only where an embed is
// set up for that, or cannot do without it.
func Name(text string) string { return domain.PublicText(text, maxName) }

// View returns what is on an embed. Without data, nothing is known.
func View[T any](status domain.Status, data *T) (domain.EmbedPluginView, error) {
	view := domain.EmbedPluginView{Status: status}
	if data == nil {
		return view, nil
	}

	raw, err := json.Marshal(data)
	if err != nil {
		return domain.EmbedPluginView{}, fmt.Errorf("encode embed: %w", err)
	}

	view.Data = raw

	return view, nil
}

// Trend takes metrics out of snapshots, one value for each minute. Only those that are asked for
// by name are read, as others have the names of machines in their keys.
func Trend(snapshots []domain.Snapshot, keys ...string) ([]int64, [][]*float64) {
	times, lines := []int64{}, make([][]*float64, len(keys))
	for i := range lines {
		lines[i] = []*float64{}
	}

	counts := make([]float64, len(keys))

	for _, snapshot := range snapshots {
		minute := snapshot.RecordedAt.UTC().Truncate(time.Minute).Unix()

		if len(times) == 0 || times[len(times)-1] != minute {
			times = append(times, minute)

			for i := range keys {
				lines[i], counts[i] = append(lines[i], nil), 0
			}
		}

		for i, key := range keys {
			value, ok := snapshot.Metrics[key]
			if !ok || math.IsNaN(value) || math.IsInf(value, 0) {
				continue
			}

			counts[i]++

			mean := value
			if before := lines[i][len(times)-1]; before != nil {
				mean = *before + (value-*before)/counts[i]
			}

			lines[i][len(times)-1] = &mean
		}
	}

	return times, lines
}

// PercentOf is a metric that is a percentage, or nil if there is none.
func PercentOf(metrics map[string]float64, key string) *float64 {
	value, ok := metrics[key]
	if !ok {
		return nil
	}

	return Percent(value)
}

// Share is a part of a whole in percent, or nil if there is no whole.
func Share(part, whole float64) *float64 {
	if whole <= 0 {
		return nil
	}

	return Percent(part / whole * 100)
}

// Percent keeps a percentage from 0 to 100, with one digit after the point.
func Percent(value float64) *float64 {
	value = math.Round(min(max(value, 0), 100)*10) / 10

	return &value
}

// WholePercent writes a percentage in as few letters as there can be.
func WholePercent(value float64) string { return strconv.Itoa(int(math.Round(value))) + "%" }
