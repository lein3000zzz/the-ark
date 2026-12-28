package grafana

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/lein3000zzz/the-ark/internal/adapters/plugins/public"
	"github.com/lein3000zzz/the-ark/internal/core/domain"
)

const (
	maxPublicAlerts = 20
	maxPublicPoints = 120
	maxPublicUnit   = 32
)

// alertsEmbed is the alert rules by their state. A nil is what is not known.
type alertsEmbed struct {
	Firing  *int     `json:"firing"`
	Pending *int     `json:"pending"`
	OK      *int     `json:"ok"`
	Names   []string `json:"names,omitempty"`
}

// metricEmbed is one number, without the question it is the answer to.
type metricEmbed struct {
	Title      string     `json:"title"`
	Unit       string     `json:"unit"`
	Value      *float64   `json:"value"`
	Timestamps []int64    `json:"timestamps"`
	Values     []*float64 `json:"values"`
}

// rawAlerts and rawMetrics are the parts of a snapshot that are read at all for an embed.
type rawAlerts struct {
	Summary *struct {
		Firing  *int `json:"alerts_firing"`
		Pending *int `json:"alerts_pending"`
		Normal  *int `json:"alerts_normal"`
	} `json:"summary"`
	Alerts []struct {
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"alerts"`
}

func alertsView(latest domain.Snapshot, config domain.EmbedConfig) *alertsEmbed {
	var raw rawAlerts
	if err := json.Unmarshal(latest.Payload, &raw); err != nil || raw.Summary == nil {
		return nil
	}

	view := &alertsEmbed{Firing: raw.Summary.Firing, Pending: raw.Summary.Pending, OK: raw.Summary.Normal}

	if !config.ShowAlertNames {
		return view
	}

	for _, alert := range raw.Alerts {
		name := public.Name(alert.Name)

		// A rule that fires for ten machines is still one name.
		if alert.State == stateFiring && !slices.Contains(view.Names, name) && len(view.Names) < maxPublicAlerts {
			view.Names = append(view.Names, name)
		}
	}

	return view
}

// alertsStatus is about the alerts alone. Grafana as a whole is also degraded when a metric fails.
func alertsStatus(view *alertsEmbed) domain.Status {
	switch {
	case view == nil || view.Firing == nil:
		return domain.StatusUnknown
	case *view.Firing > 0:
		return domain.StatusDegraded
	default:
		return domain.StatusOK
	}
}

type rawMetrics struct {
	Queries []struct {
		ID     string     `json:"id"`
		Title  string     `json:"title"`
		Unit   string     `json:"unit"`
		Error  string     `json:"error"`
		Value  *float64   `json:"value"`
		Times  []int64    `json:"times"`
		Values []*float64 `json:"values"`
	} `json:"queries"`
}

// metricView also says how the metric is doing. That it failed is all there is to know about why.
func metricView(latest domain.Snapshot, config domain.EmbedConfig) (*metricEmbed, domain.Status) {
	var raw rawMetrics
	if err := json.Unmarshal(latest.Payload, &raw); err != nil {
		return nil, domain.StatusUnknown
	}

	for _, query := range raw.Queries {
		if query.ID != config.QueryID {
			continue
		}

		points := min(len(query.Times), len(query.Values))
		first := max(0, points-maxPublicPoints)
		view := &metricEmbed{
			Title:      public.Name(query.Title),
			Unit:       domain.PublicText(query.Unit, maxPublicUnit),
			Value:      query.Value,
			Timestamps: append([]int64{}, query.Times[first:points]...),
			Values:     append([]*float64{}, query.Values[first:points]...),
		}

		switch {
		case query.Error != "":
			return view, domain.StatusError
		case query.Value == nil:
			return view, domain.StatusUnknown
		default:
			return view, domain.StatusOK
		}
	}

	return nil, domain.StatusUnknown
}

// ValidateEmbedConfig wants the metric to be one of the connector's.
func (d *Driver) ValidateEmbedConfig(kind domain.EmbedKind, connector json.RawMessage, config domain.EmbedConfig) error {
	if kind != embedMetric {
		return nil
	}

	var known struct {
		Queries []struct {
			ID string `json:"id"`
		} `json:"queries"`
	}

	if err := json.Unmarshal(connector, &known); err == nil {
		for _, query := range known.Queries {
			if query.ID == config.QueryID {
				return nil
			}
		}
	}

	return domain.Invalid("the connector has no metric with the id %q", config.QueryID)
}

// SanitizeEmbed shows how many alerts fire, or one metric without the question it is the answer to.
func (d *Driver) SanitizeEmbed(
	kind domain.EmbedKind, latest domain.Snapshot, _ []domain.Snapshot, _ json.RawMessage, config domain.EmbedConfig,
) (domain.EmbedPluginView, error) {
	if kind == embedMetric {
		view, status := metricView(latest, config)

		return public.View(status, view)
	}

	view := alertsView(latest, config)

	return public.View(alertsStatus(view), view)
}

// RenderBadge says what fires, or the value of the metric.
func (d *Driver) RenderBadge(
	kind domain.EmbedKind, latest domain.Snapshot, _ json.RawMessage, config domain.EmbedConfig,
) (label, value, tone string, ok bool) {
	if kind == embedMetric {
		view, _ := metricView(latest, config)
		if view == nil || view.Value == nil {
			return "", "", "", false
		}

		return "", amountIn(*view.Value, view.Unit), "", true
	}

	view := alertsView(latest, domain.EmbedConfig{})
	if view == nil || view.Firing == nil {
		return "", "", "", false
	}

	value = strconv.Itoa(*view.Firing) + " firing"
	if view.Pending != nil && *view.Pending > 0 {
		value += public.Separator + strconv.Itoa(*view.Pending) + " pending"
	}

	return "", value, "", true
}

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
