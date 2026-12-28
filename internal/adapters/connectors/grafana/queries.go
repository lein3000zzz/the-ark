package grafana

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lein3000zzz/the-ark/internal/adapters/connectors/rest"
)

const (
	// maxQueryRequests is how many queries run at the same time.
	maxQueryRequests = 6
	// queryTimeout keeps one slow query from taking the time of the others.
	queryTimeout = 5 * time.Second

	maxPoints = 60
	maxSeries = 8
	// maxAge is how old the latest number may be to count as the one of now.
	maxAge = 10 * time.Minute

	refID = "A"
)

// frame is a table as Grafana sends it, column by column.
type frame struct {
	Schema struct {
		Fields []struct {
			Name   string            `json:"name"`
			Type   string            `json:"type"`
			Labels map[string]string `json:"labels"`
			Config struct {
				DisplayName       string `json:"displayName"`
				DisplayNameFromDS string `json:"displayNameFromDS"`
			} `json:"config"`
		} `json:"fields"`
	} `json:"schema"`
	Data struct {
		Values [][]any `json:"values"`
	} `json:"data"`
}

type queryAnswer struct {
	Results map[string]struct {
		Error  string  `json:"error"`
		Frames []frame `json:"frames"`
	} `json:"results"`
}

type point struct {
	at    int64
	value *float64
}

// line is one series over time. Without times, as from a table, it has a latest value alone.
type line struct {
	name   string
	points []point
	latest *float64
	at     *time.Time
}

// readings runs the queries, each for itself: one that fails says so in its own place. The error
// is one that concerns all of them.
func (s *session) readings(ctx context.Context) ([]reading, error) {
	var (
		group   sync.WaitGroup
		free    = make(chan struct{}, maxQueryRequests)
		found   = make([]reading, len(s.config.queries))
		refusal = make([]error, len(s.config.queries))
	)

	for i, wanted := range s.config.queries {
		group.Go(func() {
			free <- struct{}{}
			defer func() { <-free }()

			lines, err := s.run(ctx, wanted)
			if rest.IsStatus(err, http.StatusUnauthorized) {
				refusal[i] = err
			}

			found[i] = s.read(wanted, lines, err)
		})
	}

	group.Wait()

	return found, errors.Join(refusal...)
}

// run asks for the last hour. A data source is asked in the way of Prometheus, which Loki and
// others that take an expression understand too.
func (s *session) run(ctx context.Context, wanted query) ([]line, error) {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()

	var answer queryAnswer

	err := s.client.Do(ctx, s.request(http.MethodPost, "/api/ds/query", map[string]any{
		"from": "now-1h",
		"to":   "now",
		"queries": []map[string]any{{
			"refId":         refID,
			"datasource":    map[string]string{"uid": wanted.DatasourceUID},
			"expr":          wanted.Expr,
			"legendFormat":  wanted.Legend,
			"range":         true,
			"instant":       false,
			"format":        "time_series",
			"intervalMs":    time.Minute.Milliseconds(),
			"maxDataPoints": maxPoints,
		}},
	}), &answer)

	var refusal *rest.StatusError
	if errors.As(err, &refusal) && refusal.Code != http.StatusUnauthorized {
		// What is wrong with the query is in the results, also when the whole answer is an error.
		if json.Unmarshal(refusal.Body, &answer) == nil && answer.Results[refID].Error != "" {
			err = errors.New(answer.Results[refID].Error)
		}
	}

	if err != nil {
		return nil, err
	}

	result, ok := answer.Results[refID]

	switch {
	case result.Error != "":
		return nil, errors.New(result.Error)
	case !ok:
		return nil, errNoData
	}

	return linesOf(result.Frames), nil
}

func linesOf(frames []frame) []line {
	var lines []line

	for _, frame := range frames {
		fields, columns := frame.Schema.Fields, frame.Data.Values

		var times []any

		for i, field := range fields {
			if field.Type == "time" && i < len(columns) {
				times = columns[i]

				break
			}
		}

		for i, field := range fields {
			if field.Type != "number" || i >= len(columns) {
				continue
			}

			name := cmp.Or(field.Config.DisplayNameFromDS, field.Config.DisplayName, labelText(field.Labels), field.Name)
			lines = append(lines, lineOf(name, times, columns[i]))
		}
	}

	// The first one is drawn, so it has to be the same one each time.
	slices.SortStableFunc(lines, func(a, b line) int { return cmp.Compare(a.name, b.name) })

	return lines
}

func labelText(labels map[string]string) string {
	parts := make([]string, 0, len(labels))
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		parts = append(parts, key+"="+labels[key])
	}

	return strings.Join(parts, ", ")
}

func lineOf(name string, times, values []any) line {
	found := line{name: name}

	for i, raw := range values {
		value := numberOf(raw)

		if times == nil {
			found.latest = cmp.Or(value, found.latest)

			continue
		}

		if i >= len(times) {
			break
		}

		// In milliseconds.
		if at := numberOf(times[i]); at != nil {
			found.points = append(found.points, point{at: int64(*at / 1000), value: value})
		}
	}

	slices.SortStableFunc(found.points, func(a, b point) int { return cmp.Compare(a.at, b.at) })
	found.points = found.points[max(0, len(found.points)-maxPoints):]

	for _, point := range slices.Backward(found.points) {
		if point.value != nil {
			at := time.Unix(point.at, 0).UTC()
			found.latest, found.at = point.value, &at

			break
		}
	}

	return found
}

// numberOf returns a number that can be stored, or nil. What is not a number, Grafana sends as
// null.
func numberOf(raw any) *float64 {
	value, ok := raw.(float64)
	if !ok || math.IsNaN(value) || math.IsInf(value, 0) {
		return nil
	}

	return &value
}

// read makes a card of what a query brought.
func (s *session) read(wanted query, lines []line, err error) reading {
	card := reading{
		ID: wanted.ID, Title: wanted.Title, Unit: wanted.Unit, DatasourceUID: wanted.DatasourceUID,
		Series: []seriesValue{}, SeriesTotal: len(lines), Times: []int64{}, Values: []*float64{},
	}

	if err != nil {
		card.Error = cmp.Or(s.clean(describeFailure(err)), "it failed without a reason")

		return card
	}

	for i, line := range lines {
		latest := line.latest
		// Something that stopped an hour ago is not how it is now.
		if line.at != nil && s.now.Sub(*line.at) > maxAge {
			latest = nil
		}

		if i == 0 {
			card.Value, card.At = latest, line.at

			for _, point := range line.points {
				card.Times = append(card.Times, point.at)
				card.Values = append(card.Values, point.value)
			}
		}

		if i < maxSeries {
			card.Series = append(card.Series, seriesValue{Name: s.nameOf(wanted, line, len(lines)), Value: latest})
		}
	}

	return card
}

func (s *session) nameOf(wanted query, line line, of int) string {
	// A legend with fields to fill in was filled in by the data source, unless it knows of none.
	if of == 1 && wanted.Legend != "" && !strings.Contains(wanted.Legend, "{{") {
		return wanted.Legend
	}

	return s.clean(line.name)
}

func describeFailure(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "no answer in time"
	case rest.IsStatus(err, http.StatusForbidden):
		return fmt.Sprintf("the service account may not query this data source: %s", err)
	default:
		return err.Error()
	}
}
